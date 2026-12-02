package service

import (
	"net/http"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

// DeliveredRequestBillingDecision classifies a completed logical request, not
// provider usage or agent-task success. Unknown/truncated streams never become
// a completed response just because token usage or partial output was observed.
func DeliveredRequestBillingDecision(c *gin.Context, info *relaycommon.RelayInfo) (bool, string) {
	if info == nil {
		return false, "missing_request"
	}
	if c != nil && (c.GetBool("response_body_write_failed") || c.Writer != nil && c.Writer.Status() >= http.StatusBadRequest) {
		return false, "response_delivery_failed"
	}
	if info.StreamStatus != nil {
		outcome := info.StreamStatus.OutcomeSnapshot()
		switch outcome.Response {
		case relaycommon.ResponseOutcomeFailed:
			return false, "response_failed"
		case relaycommon.ResponseOutcomeIncomplete:
			return false, "response_incomplete"
		case relaycommon.ResponseOutcomeCancelled:
			return false, "response_cancelled"
		}
		if info.IsStream {
			if outcome.HasErrors {
				return false, "stream_error"
			}
			switch outcome.EndReason {
			case relaycommon.StreamEndReasonDone, relaycommon.StreamEndReasonEOF, relaycommon.StreamEndReasonHandlerStop:
			default:
				return false, "stream_not_finished"
			}
			if outcome.Response != relaycommon.ResponseOutcomeCompleted && (outcome.ExpectsTerminal || outcome.EndReason != relaycommon.StreamEndReasonDone) {
				return false, "completion_not_observed"
			}
			return true, "response_completed"
		}
	}
	if info.IsStream {
		return false, "stream_outcome_unknown"
	}
	// A completed body write stays completed if cancellation arrives afterwards.
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil && !c.GetBool("response_body_delivered") {
		return false, "request_cancelled"
	}
	return true, "response_completed"
}

// Applied before both customer statistics/logging and final wallet settlement.
// The pre-policy calculation remains administrator-only diagnostic evidence;
// it is not claimed to be the upstream provider's actual charge.
func DeliveredRequestQuota(c *gin.Context, info *relaycommon.RelayInfo, calculatedQuota int) int {
	if info == nil {
		return 0
	}
	if !info.DeliveryBillingEvaluated {
		info.DeliveryBillingChargeable, info.DeliveryBillingReason = DeliveredRequestBillingDecision(c, info)
		info.DeliveryBillingEvaluated = true
		info.QuotaBeforeDeliveryPolicy = calculatedQuota
	}
	if !info.DeliveryBillingChargeable {
		return 0
	}
	return calculatedQuota
}

// ObserveCompletionReason retains protocol truncation/refusal independently of
// token usage. Multi-choice responses are incomplete if any choice is cut short.
// Claude's message_stop owns its successful terminal, not the preceding delta.
func ObserveCompletionReason(info *relaycommon.RelayInfo, protocol, reason string) {
	if info == nil || reason == "" {
		return
	}
	if info.StreamStatus == nil {
		info.StreamStatus = relaycommon.NewStreamStatus()
	}
	complete := false
	switch protocol {
	case "openai":
		complete = reason == "stop" || reason == "tool_calls" || reason == "function_call"
	case "anthropic":
		complete = reason == "end_turn" || reason == "tool_use" || reason == "stop_sequence"
	case "gemini":
		complete = reason == "STOP"
	}
	if !complete {
		info.StreamStatus.MarkIncomplete(reason)
		return
	}
	if protocol != "anthropic" || !info.IsStream {
		info.StreamStatus.MarkCompleted()
	}
}
