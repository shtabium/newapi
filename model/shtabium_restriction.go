package model

import (
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ShtabiumRestrictionIntent struct {
	CustomerID  string `json:"customerId"`
	OperationID string `json:"operationId"`
	Revision    int    `json:"revision"`
	Suspended   bool   `json:"suspended"`
}

// Immutable operation receipt and separately projected current restriction.
// A resume clears only this restriction, never cabinet bans or revoked keys.
type ShtabiumRestrictionReceipt struct {
	OperationID  string    `json:"operationId" gorm:"type:char(36);primaryKey"`
	Deployment   string    `json:"-" gorm:"type:varchar(64);not null"`
	Environment  string    `json:"-" gorm:"type:varchar(16);not null"`
	CustomerID   string    `json:"customerId" gorm:"type:char(36);not null;index"`
	Revision     int       `json:"revision" gorm:"not null"`
	Suspended    bool      `json:"suspended" gorm:"not null"`
	NewAPIUserID string    `json:"newApiUserId" gorm:"type:varchar(20);not null"`
	AppliedAt    time.Time `json:"appliedAt"`
}

func GetShtabiumRestriction(operationID, customerID string) (*ShtabiumRestrictionReceipt, error) {
	for _, v := range []string{operationID, customerID} {
		if u, e := uuid.Parse(v); e != nil || u.String() != v {
			return nil, ErrCoreInput
		}
	}
	var receipt ShtabiumRestrictionReceipt
	err := DB.Where("operation_id = ? AND customer_id = ? AND deployment = ? AND environment = ?", operationID, customerID, os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT")).First(&receipt).Error
	return &receipt, err
}

func ApplyShtabiumRestriction(input ShtabiumRestrictionIntent) (*ShtabiumRestrictionReceipt, error) {
	for _, v := range []string{input.CustomerID, input.OperationID} {
		if u, e := uuid.Parse(v); e != nil || u.String() != v {
			return nil, ErrCoreInput
		}
	}
	if input.Revision < 1 || int64(input.Revision) > 2147483647 {
		return nil, ErrCoreInput
	}
	deployment, environment := os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT")
	var result ShtabiumRestrictionReceipt
	err := WithShtabiumCustomer(input.CustomerID, false, func(tx *gorm.DB, user *User) error {
		err := lockForUpdate(tx).Where("operation_id = ?", input.OperationID).First(&result).Error
		if err == nil {
			if result.CustomerID != input.CustomerID || result.Deployment != deployment || result.Environment != environment || result.Revision != input.Revision || result.Suspended != input.Suspended || result.NewAPIUserID != strconv.Itoa(user.Id) {
				return ErrCoreConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var binding ShtabiumCustomerBinding
		if err := lockForUpdate(tx).Where("customer_id = ? AND deployment = ? AND environment = ?", input.CustomerID, deployment, environment).First(&binding).Error; err != nil {
			return err
		}
		if input.Revision <= binding.RestrictionRevision {
			return ErrCoreConflict
		}
		update := tx.Model(&ShtabiumCustomerBinding{}).Where("id = ? AND restriction_revision = ?", binding.ID, binding.RestrictionRevision).Updates(map[string]any{"suspended": input.Suspended, "restriction_revision": input.Revision})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return ErrCoreConflict
		}
		result = ShtabiumRestrictionReceipt{OperationID: input.OperationID, CustomerID: input.CustomerID, Revision: input.Revision, Suspended: input.Suspended, Deployment: deployment, Environment: environment, NewAPIUserID: strconv.Itoa(user.Id), AppliedAt: time.Now().UTC()}
		return tx.Create(&result).Error
	})
	return &result, err
}

// Durable DB lookup deliberately bypasses Redis and process-local user caches.
func ShtabiumUserSuspended(userID int) (bool, error) {
	if !shtabiumAccessEnforcement.Load() && os.Getenv("SHTABIUM_CORE_ENABLED") != "true" {
		return false, nil
	}
	var count int64
	err := DB.Model(&ShtabiumCustomerBinding{}).Where("user_id = ? AND suspended = ?", userID, true).Count(&count).Error
	return count > 0, err
}
