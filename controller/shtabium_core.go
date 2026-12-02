package controller

import (
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func ShtabiumCapabilities(c *gin.Context) {
	units, revision, err := model.ShtabiumQuotaConversion()
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"version": 1, "deployment": os.Getenv("SHTABIUM_DEPLOYMENT_ID"), "environment": os.Getenv("SHTABIUM_ENVIRONMENT"), "quotaPerUsd": units, "conversionRevision": revision, "atomicQueryableCredit": !common.RedisEnabled && !common.BatchUpdateEnabled, "redis": common.RedisEnabled, "batch": common.BatchUpdateEnabled})
}

func ShtabiumApplyRestriction(c *gin.Context) {
	var input struct {
		CustomerID  string `json:"customerId"`
		OperationID string `json:"operationId"`
		Revision    int    `json:"revision"`
		Suspended   *bool  `json:"suspended"`
	}
	if err := decodeShtabiumRequest(c, &input, []string{"customerId", "operationId", "revision", "suspended"}); err != nil {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	if input.Suspended == nil {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	receipt, err := model.ApplyShtabiumRestriction(model.ShtabiumRestrictionIntent{CustomerID: input.CustomerID, OperationID: input.OperationID, Revision: input.Revision, Suspended: *input.Suspended})
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, receipt)
}

func ShtabiumGetRestriction(c *gin.Context) {
	receipt, err := model.GetShtabiumRestriction(c.Param("id"), c.Query("customerId"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusOK, gin.H{"state": "not_applied"})
		return
	}
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"state": "applied", "receipt": receipt})
}

func ShtabiumEnsureCustomer(c *gin.Context) {
	var input struct {
		CustomerID string `json:"customerId" binding:"required"`
		Issuer     string `json:"issuer" binding:"required"`
		Subject    string `json:"subject" binding:"required"`
	}
	if err := decodeShtabiumRequest(c, &input, []string{"customerId", "issuer", "subject"}); err != nil {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	binding, err := model.EnsureShtabiumCustomer(input.CustomerID, input.Issuer, input.Subject)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"customerId": binding.CustomerID, "newApiUserId": strconv.Itoa(binding.UserID), "providerType": "custom_oauth", "providerId": strconv.Itoa(binding.ProviderID), "issuer": binding.Issuer, "subject": binding.Subject})
}

func ShtabiumApplyCredit(c *gin.Context) {
	var input model.ShtabiumCreditIntent
	if err := decodeShtabiumRequest(c, &input, []string{"externalCreditId", "customerId", "newApiUserId", "amountUsd", "quotaUnits", "conversionRevision", "environment", "inputHash"}); err != nil {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	receipt, err := model.ApplyShtabiumCredit(input)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, receipt)
}

func ShtabiumGetCredit(c *gin.Context) {
	receipt, err := model.GetShtabiumCredit(c.Param("id"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusOK, gin.H{"state": "not_applied"})
		return
	}
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"state": "applied", "receipt": receipt})
}

func shtabiumError(c *gin.Context, err error) {
	status, code := http.StatusServiceUnavailable, "dependency_unavailable"
	switch {
	case errors.Is(err, model.ErrCoreAccessNotConfigured):
		status, code = http.StatusNotFound, "access_not_configured"
	case errors.Is(err, model.ErrCoreAccessRevoked):
		status, code = http.StatusForbidden, "access_revoked"
	case errors.Is(err, model.ErrCoreInput):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, model.ErrCoreConflict):
		status, code = http.StatusConflict, "idempotency_conflict"
	case errors.Is(err, model.ErrCoreUser):
		status, code = http.StatusConflict, "customer_unavailable"
	case errors.Is(err, model.ErrWalletQuotaLimitExceeded):
		status, code = http.StatusConflict, "wallet_limit"
	}
	// Database/provider errors never reach responses or disclose credentials.
	c.JSON(status, gin.H{"error": gin.H{"code": code, "retryable": status >= 500}})
}

// Shared strict boundary for the versioned service protocol; no decoder details escape.
func decodeShtabiumRequest(c *gin.Context, target any, allowed []string) error {
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return model.ErrCoreInput
	}
	var fields map[string]any
	if err := common.Unmarshal(raw, &fields); err != nil || fields == nil {
		return model.ErrCoreInput
	}
	for key := range fields {
		if !slices.Contains(allowed, key) {
			return model.ErrCoreInput
		}
	}
	return common.Unmarshal(raw, target)
}
