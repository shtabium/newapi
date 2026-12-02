package model

import (
	"errors"
	"os"
	"regexp"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrInferenceBillingConflict = errors.New("inference billing intent conflict")
var ErrInferenceWalletInsufficient = errors.New("inference wallet quota insufficient")
var ErrInferenceTokenInsufficient = errors.New("inference token quota insufficient")
var inferenceDecision = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
var inferenceRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// This is NewAPI's financial receipt, not a Core expense mirror. No prompts,
// token secrets or upstream response content belong in it. Pending decisions
// are durable before financial effects and reconcile by this original ID.
type InferenceBillingReceipt struct {
	QuotaPerUSD        string `json:"quotaPerUsd" gorm:"size:32;not null"`
	ConversionRevision string `json:"conversionRevision" gorm:"size:64;not null"`
	RequestID          string `json:"requestId" gorm:"primaryKey;size:128"`
	UserID             int    `json:"-" gorm:"not null;index"`
	TokenID            int    `json:"-" gorm:"not null"`
	Playground         bool   `json:"-" gorm:"not null"`
	InputHash          string `json:"-" gorm:"size:64;not null"`
	Model              string `json:"model" gorm:"size:256;not null"`
	State              string `json:"state" gorm:"size:32;not null;index:idx_inference_pending,priority:1"`
	ReservedQuota      int    `json:"reservedQuota" gorm:"not null"`
	ActualQuota        int    `json:"actualQuota" gorm:"not null"`
	Decision           string `json:"decision" gorm:"size:64;not null"`
	ChannelID          int    `json:"-" gorm:"not null"`
	Revision           int    `json:"revision" gorm:"not null"`
	CreatedAt          int64  `json:"createdAt" gorm:"not null"`
	UpdatedAt          int64  `json:"updatedAt" gorm:"not null;index:idx_inference_pending,priority:2"`
	AppliedAt          int64  `json:"appliedAt" gorm:"not null"`
}

func InferenceBillingEnabled() bool { return os.Getenv("SHTABIUM_CORE_ENABLED") == "true" }
func inferenceBillingMode() error {
	if common.RedisEnabled || common.BatchUpdateEnabled {
		return ErrCoreMode
	}
	return nil
}
func GetInferenceBillingReceipt(requestID string, userID int) (*InferenceBillingReceipt, error) {
	if !inferenceRequestID.MatchString(requestID) || userID <= 0 {
		return nil, ErrCoreInput
	}
	var receipt InferenceBillingReceipt
	err := DB.Where("request_id = ? AND user_id = ?", requestID, userID).First(&receipt).Error
	return &receipt, err
}

// The original synchronous request owns delivery, not a later retrieval or the
// provider poller. Its immutable observation and the task's generated result
// are separate facts. An unobserved delivery stays unknown after a process crash.
func RecordInferenceTaskDelivery(requestID string, userID int, completed bool) (*Task, error) {
	if !inferenceRequestID.MatchString(requestID) || userID <= 0 {
		return nil, ErrCoreInput
	}
	state := "failed"
	if completed {
		state = "completed"
	}
	var task Task
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("inference_request_id = ? AND user_id = ?", requestID, userID).First(&task).Error; err != nil {
			return err
		}
		if !task.InferenceDeliveryRequired {
			return nil
		}
		if task.InferenceDeliveryState != "pending" {
			if task.InferenceDeliveryState != state {
				return ErrInferenceBillingConflict
			}
			return nil
		}
		changed := tx.Model(&Task{}).Where("id = ? AND inference_delivery_state = ?", task.ID, "pending").Update("inference_delivery_state", state)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrInferenceBillingConflict
		}
		task.InferenceDeliveryState = state
		return nil
	})
	return &task, err
}

// Reservation and token/wallet delta are one transaction. The same target is
// idempotent, a larger target reserves only its difference. Never use unkeyed
// Increase/Decrease functions (including their async cache/batch paths) here.
func ReserveInferenceBilling(intent InferenceBillingReceipt, target int) (*InferenceBillingReceipt, error) {
	if err := inferenceBillingMode(); err != nil {
		return nil, err
	}
	if !inferenceRequestID.MatchString(intent.RequestID) || intent.UserID <= 0 || (!intent.Playground && intent.TokenID <= 0) || !coreHash.MatchString(intent.InputHash) || len(intent.Model) == 0 || len(intent.Model) > 256 || target < 0 || target > common.MaxQuota {
		return nil, ErrCoreInput
	}
	var units, conversionRevision string
	var err error
	if intent.QuotaPerUSD != "" {
		value, parseErr := decimal.NewFromString(intent.QuotaPerUSD)
		if parseErr != nil {
			return nil, ErrCoreInput
		}
		frozenUnits, frozenRevision, conversionErr := ShtabiumQuotaConversionFor(value.InexactFloat64())
		if conversionErr != nil || frozenUnits != intent.QuotaPerUSD || frozenRevision != intent.ConversionRevision {
			return nil, ErrCoreInput
		}
		units, conversionRevision = frozenUnits, frozenRevision
	} else {
		units, conversionRevision, err = ShtabiumQuotaConversion()
		if err != nil {
			return nil, err
		}
	}
	var result InferenceBillingReceipt
	err = DB.Transaction(func(tx *gorm.DB) error {
		now := time.Now().Unix()
		inserted := InferenceBillingReceipt{QuotaPerUSD: units, ConversionRevision: conversionRevision, RequestID: intent.RequestID, UserID: intent.UserID, TokenID: intent.TokenID, Playground: intent.Playground, InputHash: intent.InputHash, Model: intent.Model, State: "reserved", Revision: 1, CreatedAt: now, UpdatedAt: now}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&inserted).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("request_id = ?", intent.RequestID).First(&result).Error; err != nil {
			return err
		}
		if result.UserID != intent.UserID || result.TokenID != intent.TokenID || result.Playground != intent.Playground || result.InputHash != intent.InputHash || result.Model != intent.Model || result.State != "reserved" {
			return ErrInferenceBillingConflict
		}
		if intent.QuotaPerUSD != "" && (result.QuotaPerUSD != units || result.ConversionRevision != conversionRevision) {
			return ErrInferenceBillingConflict
		}
		if target <= result.ReservedQuota {
			return nil
		}
		delta := target - result.ReservedQuota
		changed := tx.Model(&User{}).Where("id = ? AND status = ? AND quota >= ?", intent.UserID, common.UserStatusEnabled, delta).Update("quota", gorm.Expr("quota - ?", delta))
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrInferenceWalletInsufficient
		}
		if !intent.Playground {
			changed = tx.Model(&Token{}).Where("id = ? AND user_id = ? AND (unlimited_quota = ? OR remain_quota >= ?)", intent.TokenID, intent.UserID, true, delta).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota - ?", delta), "used_quota": gorm.Expr("used_quota + ?", delta), "accessed_time": now})
			if changed.Error != nil {
				return changed.Error
			}
			if changed.RowsAffected != 1 {
				return ErrInferenceTokenInsufficient
			}
		}
		changed = tx.Model(&InferenceBillingReceipt{}).Where("request_id = ? AND revision = ? AND state = ?", result.RequestID, result.Revision, "reserved").Updates(map[string]any{"reserved_quota": target, "revision": result.Revision + 1, "updated_at": now})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrInferenceBillingConflict
		}
		result.ReservedQuota = target
		result.Revision++
		result.UpdatedAt = now
		return nil
	})
	return &result, err
}

// Recording an immutable decision precedes any final charge/refund. A lost
// response queries/reapplies that decision, never manufactures a new operation.
func PrepareInferenceBilling(requestID string, userID, actualQuota, channelID int, decision string) (*InferenceBillingReceipt, error) {
	if err := inferenceBillingMode(); err != nil {
		return nil, err
	}
	if !inferenceRequestID.MatchString(requestID) || userID <= 0 || actualQuota < 0 || actualQuota > common.MaxQuota || channelID < 0 || !inferenceDecision.MatchString(decision) || (decision != "response_completed" && actualQuota != 0) {
		return nil, ErrCoreInput
	}
	var receipt InferenceBillingReceipt
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("request_id = ? AND user_id = ?", requestID, userID).First(&receipt).Error; err != nil {
			return err
		}
		if receipt.State != "reserved" {
			if receipt.ActualQuota != actualQuota || receipt.Decision != decision || receipt.ChannelID != channelID {
				return ErrInferenceBillingConflict
			}
			return nil
		}
		now := time.Now().Unix()
		changed := tx.Model(&InferenceBillingReceipt{}).Where("request_id = ? AND revision = ? AND state = ?", requestID, receipt.Revision, "reserved").Updates(map[string]any{"state": "decision_pending", "actual_quota": actualQuota, "decision": decision, "channel_id": channelID, "revision": receipt.Revision + 1, "updated_at": now})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrInferenceBillingConflict
		}
		receipt.State = "decision_pending"
		receipt.ActualQuota = actualQuota
		receipt.Decision = decision
		receipt.ChannelID = channelID
		receipt.Revision++
		receipt.UpdatedAt = now
		return nil
	})
	return &receipt, err
}

func ApplyInferenceBilling(requestID string, userID int) (*InferenceBillingReceipt, error) {
	if err := inferenceBillingMode(); err != nil {
		return nil, err
	}
	var receipt InferenceBillingReceipt
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("request_id = ? AND user_id = ?", requestID, userID).First(&receipt).Error; err != nil {
			return err
		}
		if receipt.State == "settled" || receipt.State == "refunded" {
			return nil
		}
		if receipt.State != "decision_pending" {
			return ErrInferenceBillingConflict
		}
		delta := receipt.ReservedQuota - receipt.ActualQuota
		// Lock retained owner rows even after soft deletion. Refunds must never
		// resurrect their keys/account; they only reconcile original held money.
		var user User
		if err := lockForUpdate(tx.Unscoped()).Where("id = ?", userID).First(&user).Error; err != nil {
			return err
		}
		if delta > 0 && user.Quota > common.MaxWalletQuota-delta || delta < 0 && user.Quota < -common.MaxWalletQuota-delta {
			return ErrWalletQuotaLimitExceeded
		}
		changed := tx.Unscoped().Model(&User{}).Where("id = ?", userID).Updates(map[string]any{"quota": gorm.Expr("quota + ?", delta), "used_quota": gorm.Expr("used_quota + ?", receipt.ActualQuota), "request_count": gorm.Expr("request_count + ?", 1)})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if !receipt.Playground {
			var token Token
			if err := lockForUpdate(tx.Unscoped()).Where("id = ? AND user_id = ?", receipt.TokenID, userID).First(&token).Error; err != nil {
				return err
			}
			changed = tx.Unscoped().Model(&Token{}).Where("id = ? AND user_id = ?", receipt.TokenID, userID).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota + ?", delta), "used_quota": gorm.Expr("used_quota - ?", delta), "accessed_time": time.Now().Unix()})
			if changed.Error != nil {
				return changed.Error
			}
			// MySQL reports zero changed rows for a zero-cost same-second update.
			// The locked owner row above proves existence independently of that.
		}
		if receipt.ChannelID > 0 && receipt.ActualQuota > 0 {
			if err := tx.Model(&Channel{}).Where("id = ?", receipt.ChannelID).Update("used_quota", gorm.Expr("used_quota + ?", receipt.ActualQuota)).Error; err != nil {
				return err
			}
		}
		state := "settled"
		if receipt.Decision != "response_completed" && receipt.ActualQuota == 0 {
			state = "refunded"
		}
		now := time.Now().Unix()
		changed = tx.Model(&InferenceBillingReceipt{}).Where("request_id = ? AND revision = ? AND state = ?", requestID, receipt.Revision, "decision_pending").Updates(map[string]any{"state": state, "revision": receipt.Revision + 1, "updated_at": now, "applied_at": now})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrInferenceBillingConflict
		}
		receipt.State = state
		receipt.Revision++
		receipt.UpdatedAt = now
		receipt.AppliedAt = now
		return nil
	})
	return &receipt, err
}

// Recovery scans only recorded decisions. An orphan reservation without proof
// stays held for operator review: expiration alone cannot prove a free failure.
func ReconcileInferenceBilling(limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, ErrCoreInput
	}
	if err := inferenceBillingMode(); err != nil {
		return 0, err
	}
	var receipts []InferenceBillingReceipt
	if err := DB.Where("state = ?", "decision_pending").Order("updated_at, request_id").Limit(limit).Find(&receipts).Error; err != nil {
		return 0, err
	}
	applied := 0
	for _, receipt := range receipts {
		if _, err := ApplyInferenceBilling(receipt.RequestID, receipt.UserID); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}
