package controller

import (
	"errors"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"net/http"
	"strconv"
)

// Receipt is a read-only NewAPI observation. Its cost belongs to the shared
// owner wallet, never an amount inferred by subtracting wallet observations.
func ShtabiumInferenceReceipt(c *gin.Context) {
	access, token, user, err := model.GetShtabiumAccess(c.Param("id"), c.Query("customerId"))
	if err != nil {
		shtabiumError(c, err)
		return
	}
	if model.ShtabiumAccessState(access, token) != "active" {
		shtabiumError(c, model.ErrCoreAccessRevoked)
		return
	}
	receipt, err := model.GetInferenceBillingReceipt(c.Param("requestId"), user.Id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusOK, gin.H{"state": "not_observed", "requestId": c.Param("requestId"), "accessId": access.ID, "customerId": access.CustomerID})
		return
	}
	if err != nil {
		shtabiumError(c, err)
		return
	}
	// An installation can only read requests made with its own key; playground
	// receipts remain cabinet-owned. No prompts or cross-installation model data.
	if receipt.Playground || receipt.TokenID != token.Id {
		shtabiumError(c, model.ErrCoreUser)
		return
	}
	units, err := decimal.NewFromString(receipt.QuotaPerUSD)
	if err != nil || !units.IsPositive() {
		shtabiumError(c, model.ErrCoreMode)
		return
	}
	settled := receipt.State == "settled" || receipt.State == "refunded"
	var cost any
	rounded := false
	if settled {
		quota := decimal.NewFromInt(int64(receipt.ActualQuota))
		usd := quota.DivRound(units, 18)
		cost = usd.String()
		rounded = !usd.Mul(units).Equal(quota)
	}
	c.JSON(http.StatusOK, gin.H{"quotaPerUsd": receipt.QuotaPerUSD, "conversionRevision": receipt.ConversionRevision, "actualCostUsd": cost, "usdRounded": rounded, "state": "observed", "requestId": receipt.RequestID, "accessId": access.ID, "customerId": access.CustomerID,
		"billingState": receipt.State, "reservedQuota": strconv.Itoa(receipt.ReservedQuota), "actualQuota": strconv.Itoa(receipt.ActualQuota), "outcome": receipt.Decision, "revision": receipt.Revision, "appliedAt": receipt.AppliedAt,
		"settled": receipt.State == "settled" || receipt.State == "refunded"})
}
