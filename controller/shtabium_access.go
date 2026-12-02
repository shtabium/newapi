package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var shtabiumAccessFields = []string{"accessId", "customerId", "applicationId", "installationId", "generation", "operationId"}

func ShtabiumEnsureAccess(c *gin.Context) {
	var input model.ShtabiumAccessIntent
	if err := decodeShtabiumRequest(c, &input, shtabiumAccessFields); err != nil {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	requested, err := model.ShtabiumAccessRecord(input)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	err = model.WithShtabiumCustomer(input.CustomerID, true, func(tx *gorm.DB, user *model.User) error {
		var existing model.ShtabiumApplicationAccess
		err := tx.Where("id = ?", input.AccessID).First(&existing).Error
		if err == nil {
			if existing.InputHash != requested.InputHash || existing.Deployment != requested.Deployment || existing.Environment != requested.Environment {
				return model.ErrCoreConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var previous []model.ShtabiumApplicationAccess
		if err := tx.Where("deployment = ? AND environment = ? AND customer_id = ? AND application_id = ? AND installation_id = ?", requested.Deployment, requested.Environment, input.CustomerID, input.ApplicationID, input.InstallationID).Order("generation DESC").Limit(1).Find(&previous).Error; err != nil {
			return err
		}
		if len(previous) > 0 {
			old := previous[0]
			if input.Generation != old.Generation+1 {
				return model.ErrCoreConflict
			}
			var token *model.Token
			if old.TokenID != nil {
				var prior model.Token
				err := tx.First(&prior, *old.TokenID).Error
				if err == nil {
					token = &prior
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}
			if model.ShtabiumAccessState(&old, token) == "active" {
				return model.ErrCoreConflict
			}
			now := time.Now().UTC()
			if err := tx.Model(&old).Updates(map[string]any{"state": "revoked", "revoked_at": now}).Error; err != nil {
				return err
			}
			if token != nil {
				if err := tx.Model(&model.Token{}).Where("id = ? AND user_id = ?", token.Id, user.Id).Update("status", common.TokenStatusDisabled).Error; err != nil {
					return err
				}
			}

		} else if input.Generation != 1 {
			return model.ErrCoreConflict
		}
		var count int64
		if err := tx.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(operation_setting.GetMaxUserTokens()) {
			return model.ErrCoreConflict
		}
		key, err := common.GenerateKey()
		if err != nil {
			return err
		}
		group := ""
		if _, ok := service.GetUserUsableGroups(user.Group)["auto"]; ok {
			group = "auto"
		}
		token := model.Token{UserId: user.Id, Key: key, Name: "Shtabium Bridge " + input.AccessID[:8], Status: common.TokenStatusEnabled, CreatedTime: common.GetTimestamp(), AccessedTime: common.GetTimestamp(), ExpiredTime: -1, UnlimitedQuota: true, AllowUserQuotaQuery: true, Group: group, CrossGroupRetry: false}
		if err := tx.Create(&token).Error; err != nil {
			return err
		}
		requested.TokenID = &token.Id
		return tx.Create(requested).Error
	})
	if err != nil {
		shtabiumError(c, err)
		return
	}
	shtabiumAccessResponse(c, input.AccessID, input.CustomerID, true)
}

func ShtabiumAccessStatus(c *gin.Context) {
	shtabiumAccessResponse(c, c.Param("id"), c.Query("customerId"), false)
}

func shtabiumAccessResponse(c *gin.Context, id, customer string, secret bool) {
	access, token, user, err := model.GetShtabiumAccess(id, customer)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	writeShtabiumAccessResponse(c, access, token, user, secret)
}

func writeShtabiumAccessResponse(c *gin.Context, access *model.ShtabiumApplicationAccess, token *model.Token, user *model.User, secret bool) {
	revision, err := model.ShtabiumAccessRevision(access, token, user)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	state := model.ShtabiumAccessState(access, token)
	usable, restriction := model.ShtabiumAccessUsability(access, token)
	result := gin.H{"accessId": access.ID, "customerId": access.CustomerID, "operationId": access.OperationID, "installationId": access.InstallationID, "applicationId": access.ApplicationID, "generation": access.Generation, "revision": revision, "state": state, "keyExpiresAt": nil, "usable": usable, "restriction": restriction}
	if token != nil && token.ExpiredTime != -1 {
		result["keyExpiresAt"] = time.Unix(token.ExpiredTime, 0).UTC()
	}
	if secret && state == "active" {
		result["key"] = "sk-" + token.Key
	}
	c.JSON(http.StatusOK, result)
}

func ShtabiumRevokeAccess(c *gin.Context) {
	var input model.ShtabiumAccessIntent
	if err := decodeShtabiumRequest(c, &input, shtabiumAccessFields); err != nil {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	requested, err := model.ShtabiumAccessRecord(input)
	if err != nil || input.AccessID != c.Param("id") {
		shtabiumError(c, model.ErrCoreInput)
		return
	}
	var ownerUser model.User
	err = model.WithShtabiumCustomer(input.CustomerID, false, func(tx *gorm.DB, user *model.User) error {
		ownerUser = *user
		var current model.ShtabiumApplicationAccess
		err := tx.Where("id = ?", input.AccessID).First(&current).Error
		now := time.Now().UTC()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			requested.State = "revoked"
			requested.RevokedAt = &now
			return tx.Create(requested).Error
		}
		if err != nil {
			return err
		}
		if current.InputHash != requested.InputHash || current.Deployment != requested.Deployment || current.Environment != requested.Environment {
			return model.ErrCoreConflict
		}
		if current.TokenID != nil {
			if err := tx.Model(&model.Token{}).Where("id = ? AND user_id = ?", *current.TokenID, user.Id).Update("status", common.TokenStatusDisabled).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&current).Updates(map[string]any{"state": "revoked", "revoked_at": now}).Error; err != nil {
			return err
		}
		current.State = "revoked"
		current.RevokedAt = &now
		requested = &current
		return nil
	})
	if err != nil {
		shtabiumError(c, err)
		return
	}
	writeShtabiumAccessResponse(c, requested, nil, &ownerUser, false)
}

func ShtabiumWallet(c *gin.Context) {
	access, token, user, err := model.GetShtabiumAccess(c.Param("id"), c.Query("customerId"))
	if err != nil {
		shtabiumError(c, err)
		return
	}
	if model.ShtabiumAccessState(access, token) != "active" || !token.AllowUserQuotaQuery {
		shtabiumError(c, model.ErrCoreAccessRevoked)
		return
	}
	units, revision, err := model.ShtabiumQuotaConversion()
	if err != nil {
		shtabiumError(c, err)
		return
	}
	perUSD, err := decimal.NewFromString(units)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	quota := decimal.NewFromInt(int64(user.Quota))
	usd := quota.DivRound(perUSD, 18)
	c.JSON(http.StatusOK, gin.H{"accessId": access.ID, "customerId": access.CustomerID, "source": "newapi_user_wallet", "quotaUnits": strconv.Itoa(user.Quota), "quotaPerUsd": units, "conversionRevision": revision, "balanceUsd": usd.String(), "usdRounded": !usd.Mul(perUSD).Equal(quota), "observedAt": time.Now().UTC(), "stale": false})
}

// ShtabiumSpendSummary exposes the existing NewAPI wallet and durable consume
// log through the scoped Core adapter. It does not create a second balance.
func ShtabiumSpendSummary(c *gin.Context) {
	var totalQuota int64
	var userID int
	var balanceQuota int64
	err := model.WithShtabiumCustomer(c.Param("customerId"), false, func(_ *gorm.DB, user *model.User) error {
		userID = user.Id
		balanceQuota = int64(user.Quota)
		return nil
	})
	if err != nil {
		shtabiumError(c, err)
		return
	}
	if totalQuota, err = model.SumUserConsumedQuota(userID); err != nil {
		shtabiumError(c, err)
		return
	}
	units, revision, err := model.ShtabiumQuotaConversion()
	if err != nil {
		shtabiumError(c, err)
		return
	}
	perUSD, err := decimal.NewFromString(units)
	if err != nil || !perUSD.IsPositive() {
		shtabiumError(c, model.ErrCoreMode)
		return
	}
	spent := decimal.NewFromInt(totalQuota).DivRound(perUSD, 18)
	balance := decimal.NewFromInt(balanceQuota).DivRound(perUSD, 18)
	c.JSON(http.StatusOK, gin.H{
		"customerId":    c.Param("customerId"),
		"totalSpentUsd": spent.String(),
		"balanceUsd":    balance.String(),
		"observedAt":    time.Now().UTC(),
		"stale":         false,
		"conversionRevision": revision,
	})
}

func ShtabiumAccessCredentials(c *gin.Context) {
	shtabiumAccessResponse(c, c.Param("id"), c.Query("customerId"), true)
}
