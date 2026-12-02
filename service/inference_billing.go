package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Call after the original handler's response write. A completed body/terminal
// event wins over cancellation arriving later; partial output never does.
func FinishTaskResponseDelivery(c *gin.Context, info *relaycommon.RelayInfo) {
	if info == nil || !HasDurableInferenceBilling(info) {
		return
	}
	completed := c.GetBool("task_response_completed") && !c.GetBool("response_body_write_failed") && c.Writer.Status() < 400
	task, err := model.RecordInferenceTaskDelivery(info.RequestId, info.UserId, completed)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return // Submission failed before the durable task barrier.
	}
	if err != nil {
		common.SysError("task response delivery observation remains unknown; inspect original receipt")
		return
	}
	if !task.InferenceDeliveryRequired {
		return
	}
	quota, decision := 0, "response_delivery_failed"
	if completed {
		if task.Status != model.TaskStatusSuccess || task.InferenceActualQuota == nil {
			return // Final cost is independently reconciled when observed.
		}
		quota, decision = *task.InferenceActualQuota, task.InferenceOutcome
	}
	if err := settleDurableTask(task, quota, decision); err != nil {
		common.SysError("task response settlement remains pending; reconcile original receipt")
	}
}

func HasDurableInferenceBilling(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	session, ok := info.Billing.(*BillingSession)
	return ok && session.durable != nil
}

// Submission holds funds until the asynchronous deliverable has a terminal
// outcome. A queued acknowledgement is not a completed inference response.
func SettleTaskSubmission(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) error {
	if !HasDurableInferenceBilling(info) {
		return SettleBilling(c, info, task.Quota)
	}
	if task.Status == model.TaskStatusSuccess && info.TaskCostUnknown {
		return nil
	}
	// A synchronous task response is the deliverable itself. Keep its reservation
	// until the handler confirms that the complete response reached the writer.
	if task.InferenceDeliveryRequired && task.Status == model.TaskStatusSuccess {
		return nil
	}
	if task.Status == model.TaskStatusFailure {
		return settleDurableTask(task, 0, "request_failed")
	}
	if task.Status == model.TaskStatusSuccess {
		return settleDurableTask(task, task.Quota, "response_completed")
	}
	return nil
}

func settleDurableTask(task *model.Task, quota int, decision string) error {
	if task.InferenceRequestID == "" {
		return model.ErrCoreInput
	}
	if task.InferenceDeliveryRequired {
		var observed model.Task
		if err := model.DB.Where("inference_request_id = ? AND user_id = ?", task.InferenceRequestID, task.UserId).First(&observed).Error; err != nil {
			return err
		}
		if observed.InferenceDeliveryState == "failed" {
			quota = 0
			decision = "response_delivery_failed"
		} else if decision == "response_completed" && observed.InferenceDeliveryState != "completed" {
			return nil
		}
	}
	// Two observed free-failure reasons can arrive in either order. Preserve
	// the original durable zero decision instead of replacing its audit reason.
	if quota == 0 {
		original, err := model.GetInferenceBillingReceipt(task.InferenceRequestID, task.UserId)
		if err != nil {
			return err
		}
		if original.Decision != "" && original.Decision != "response_completed" && original.ActualQuota == 0 {
			_, err = model.ApplyInferenceBilling(original.RequestID, original.UserID)
			return err
		}
	}
	if _, err := model.PrepareInferenceBilling(task.InferenceRequestID, task.UserId, quota, task.ChannelId, decision); err != nil {
		return err
	}
	_, err := model.ApplyInferenceBilling(task.InferenceRequestID, task.UserId)
	return err
}
func (s *BillingSession) startDurable(c *gin.Context, quota int) *types.NewAPIError {
	raw, err := common.Marshal(s.relayInfo.Request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	hash := sha256.Sum256(raw)
	intent := model.InferenceBillingReceipt{RequestID: s.relayInfo.RequestId, UserID: s.relayInfo.UserId, TokenID: s.relayInfo.TokenId, Playground: s.relayInfo.IsPlayground, InputHash: hex.EncodeToString(hash[:]), Model: s.relayInfo.OriginModelName}
	if s.relayInfo.AdmittedPricing != nil {
		intent.QuotaPerUSD, intent.ConversionRevision, err = model.ShtabiumQuotaConversionFor(s.relayInfo.BillingQuotaPerUnit())
		if err != nil {
			return durableBillingError(err)
		}
	}
	receipt, err := model.ReserveInferenceBilling(intent, quota)
	if err != nil {
		return durableBillingError(err)
	}
	s.durable = receipt
	s.preConsumedQuota = receipt.ReservedQuota
	if !s.relayInfo.IsPlayground {
		s.tokenConsumed = receipt.ReservedQuota
	}
	s.syncRelayInfo()
	return nil
}
func durableBillingError(err error) *types.NewAPIError {
	if errors.Is(err, model.ErrInferenceWalletInsufficient) || errors.Is(err, model.ErrInferenceTokenInsufficient) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewErrorWithStatusCode(err, types.ErrorCodeUpdateDataError, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}
func (s *BillingSession) reserveDurable(target int) error {
	receipt, err := model.ReserveInferenceBilling(*s.durable, target)
	if err != nil {
		return durableBillingError(err)
	}
	s.durable = receipt
	s.preConsumedQuota = receipt.ReservedQuota
	if !s.relayInfo.IsPlayground {
		s.tokenConsumed = receipt.ReservedQuota
	}
	s.syncRelayInfo()
	return nil
}
func (s *BillingSession) settleDurable(actualQuota int) error {
	reason := s.relayInfo.DeliveryBillingReason
	if reason == "" {
		reason = "response_completed"
	}
	receipt, err := model.PrepareInferenceBilling(s.durable.RequestID, s.durable.UserID, actualQuota, s.relayInfo.GetChannelID(), reason)
	if err != nil {
		return err
	}
	s.durable = receipt
	receipt, err = model.ApplyInferenceBilling(receipt.RequestID, receipt.UserID)
	if err != nil {
		return err
	}
	s.durable = receipt
	s.settled = true
	s.fundingSettled = true
	return nil
}
func (s *BillingSession) refundDurable() error {
	receipt, err := model.GetInferenceBillingReceipt(s.durable.RequestID, s.durable.UserID)
	if err != nil {
		return err
	}
	if receipt.State == "reserved" {
		receipt, err = model.PrepareInferenceBilling(receipt.RequestID, receipt.UserID, 0, s.relayInfo.GetChannelID(), "request_failed")
		if err != nil {
			return err
		}
	}
	// An existing recorded completion wins over a later callback or panic. Never
	// replace an already durable decision with an inferred zero-charge outcome.
	receipt, err = model.ApplyInferenceBilling(receipt.RequestID, receipt.UserID)
	if err != nil {
		return err
	}
	s.durable = receipt
	s.refunded = receipt.State == "refunded"
	s.settled = true
	s.fundingSettled = true
	return nil
}

var inferenceReconcilerOnce sync.Once

func StartInferenceBillingReconciler() {
	if !model.InferenceBillingEnabled() {
		return
	}
	inferenceReconcilerOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				if err := ReconcileInferenceTasks(); err != nil {
					common.SysError("terminal task billing reconciliation pending; inspect original receipts")
				}
				if _, err := model.ReconcileInferenceBilling(100); err != nil {
					common.SysError("inference billing reconciliation pending; inspect original receipts and database readiness")
				}
				<-ticker.C
			}
		}()
	})
}

// The terminal task CAS persists its selected cost and outcome together. A
// crash before receipt preparation replays that exact durable decision, without
// re-querying provider usage or re-evaluating changed pricing.
func ReconcileInferenceTasks() error {
	var tasks []model.Task
	err := model.DB.Table("tasks").Select("tasks.*").Joins("JOIN inference_billing_receipts r ON r.request_id = tasks.inference_request_id AND r.user_id = tasks.user_id").Where("r.state = ?", "reserved").Where("(tasks.inference_delivery_required = ? AND tasks.inference_delivery_state = ?) OR (tasks.status = ?) OR (tasks.status = ? AND tasks.inference_actual_quota IS NOT NULL AND tasks.inference_outcome <> '' AND (tasks.inference_delivery_required = ? OR tasks.inference_delivery_state = ?))", true, "failed", model.TaskStatusFailure, model.TaskStatusSuccess, false, "completed").Order("tasks.id").Limit(100).Find(&tasks).Error
	if err != nil {
		return err
	}
	for i := range tasks {
		task := &tasks[i]
		quota, decision := 0, "request_failed"
		if task.Status == model.TaskStatusSuccess && task.InferenceActualQuota != nil {
			quota = *task.InferenceActualQuota
			decision = task.InferenceOutcome
		}
		if err := settleDurableTask(task, quota, decision); err != nil {
			return err
		}
	}
	return nil
}
