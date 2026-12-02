package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var shtabiumAccessEnforcement atomic.Bool

// Enforcement follows durable schema presence, so disabling the service API does
// not reauthorize managed keys from stale ordinary token caches.
func InitializeShtabiumAccessEnforcement() {
	if DB == nil {
		if os.Getenv("SHTABIUM_CORE_ENABLED") == "true" {
			panic("NewAPI database must be initialized before access enforcement")
		}
		return
	}
	if err := DB.Exec("SELECT 1").Error; err != nil {
		panic("NewAPI access enforcement database unavailable")
	}
	present := DB.Migrator().HasTable(&ShtabiumApplicationAccess{})
	if os.Getenv("SHTABIUM_CORE_ENABLED") == "true" && !present {
		panic("Shtabium access schema is missing")
	}
	if present && !DB.Migrator().HasTable(&ShtabiumRestrictionReceipt{}) {
		panic("Shtabium restriction schema is missing; upgrade before serving traffic")
	}
	shtabiumAccessEnforcement.Store(present)
}

var ErrCoreAccessRevoked = errors.New("Core access is revoked or expired")
var ErrCoreAccessNotConfigured = errors.New("Core access ownership records are not configured")

// A durable generation and operation identity, never an editable token label.
// Revocation can insert a token-less tombstone before an in-flight create arrives.
type ShtabiumApplicationAccess struct {
	ID             string `gorm:"type:char(36);primaryKey"`
	Deployment     string `gorm:"type:varchar(64);not null;uniqueIndex:ux_core_access_generation,priority:1;uniqueIndex:ux_core_access_operation,priority:1"`
	Environment    string `gorm:"type:varchar(16);not null;uniqueIndex:ux_core_access_generation,priority:2;uniqueIndex:ux_core_access_operation,priority:2"`
	CustomerID     string `gorm:"type:char(36);not null;uniqueIndex:ux_core_access_generation,priority:3"`
	ApplicationID  string `gorm:"type:varchar(64);not null;uniqueIndex:ux_core_access_generation,priority:4"`
	InstallationID string `gorm:"type:char(36);not null;uniqueIndex:ux_core_access_generation,priority:5"`
	Generation     int    `gorm:"not null;uniqueIndex:ux_core_access_generation,priority:6"`
	OperationID    string `gorm:"type:char(36);not null;uniqueIndex:ux_core_access_operation,priority:3"`
	InputHash      string `gorm:"type:char(64);not null"`
	TokenID        *int   `gorm:"uniqueIndex"`
	State          string `gorm:"type:varchar(16);not null"`
	CreatedAt      time.Time
	RevokedAt      *time.Time
}

type ShtabiumAccessIntent struct {
	AccessID       string `json:"accessId"`
	CustomerID     string `json:"customerId"`
	ApplicationID  string `json:"applicationId"`
	InstallationID string `json:"installationId"`
	Generation     int    `json:"generation"`
	OperationID    string `json:"operationId"`
}

// WithShtabiumCustomer serializes key creation/revocation against the same user.
// The callback performs database work only; no remote call runs under this lock.
func WithShtabiumCustomer(customerID string, requireActive bool, action func(*gorm.DB, *User) error) error {
	if parsed, err := uuid.Parse(customerID); err != nil || parsed.String() != customerID {
		return ErrCoreInput
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var binding ShtabiumCustomerBinding
		if err := tx.Where("deployment = ? AND environment = ? AND customer_id = ?", os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT"), customerID).First(&binding).Error; err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).First(&user, binding.UserID).Error; err != nil {
			return err
		}
		// Read the current restriction after waiting on the shared user lock.
		if err := lockForUpdate(tx).First(&binding, binding.ID).Error; err != nil {
			return err
		}
		if (requireActive && user.Status != common.UserStatusEnabled) || user.Role != common.RoleCommonUser {
			return ErrCoreUser
		}
		if requireActive && binding.Suspended {
			return ErrCoreUser
		}
		return action(tx, &user)
	})
}

func ShtabiumAccessRecord(input ShtabiumAccessIntent) (*ShtabiumApplicationAccess, error) {
	for _, value := range []string{input.AccessID, input.CustomerID, input.InstallationID, input.OperationID} {
		parsed, err := uuid.Parse(value)
		if err != nil || parsed.String() != value {
			return nil, ErrCoreInput
		}
	}
	if input.ApplicationID != "bridge" || input.Generation < 1 || input.Generation > 1_000_000 {
		return nil, ErrCoreInput
	}
	raw, err := common.Marshal(input)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	return &ShtabiumApplicationAccess{ID: input.AccessID, Deployment: os.Getenv("SHTABIUM_DEPLOYMENT_ID"), Environment: os.Getenv("SHTABIUM_ENVIRONMENT"), CustomerID: input.CustomerID, ApplicationID: input.ApplicationID, InstallationID: input.InstallationID, Generation: input.Generation, OperationID: input.OperationID, InputHash: hex.EncodeToString(hash[:]), State: "active", CreatedAt: time.Now().UTC()}, nil
}

func GetShtabiumAccess(accessID, customerID string) (*ShtabiumApplicationAccess, *Token, *User, error) {
	return getShtabiumAccess(accessID, customerID, os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT"))
}

func getShtabiumAccess(accessID, customerID, deployment, environment string) (*ShtabiumApplicationAccess, *Token, *User, error) {
	for _, value := range []string{accessID, customerID} {
		parsed, err := uuid.Parse(value)
		if err != nil || parsed.String() != value {
			return nil, nil, nil, ErrCoreInput
		}
	}
	var access ShtabiumApplicationAccess
	if err := DB.Where("id = ? AND customer_id = ? AND deployment = ? AND environment = ?", accessID, customerID, deployment, environment).First(&access).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, ErrCoreAccessNotConfigured
		}
		return nil, nil, nil, err
	}
	var binding ShtabiumCustomerBinding
	if err := DB.Where("deployment = ? AND environment = ? AND customer_id = ?", access.Deployment, access.Environment, customerID).First(&binding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, ErrCoreAccessNotConfigured
		}
		return nil, nil, nil, err
	}
	var user User
	if err := DB.First(&user, binding.UserID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, ErrCoreAccessNotConfigured
		}
		return nil, nil, nil, err
	}
	if binding.Suspended || user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
		return nil, nil, nil, ErrCoreUser
	}
	if access.TokenID == nil || access.State == "revoked" {
		return &access, nil, &user, nil
	}
	token, err := GetTokenByIds(*access.TokenID, user.Id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &access, nil, &user, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	return &access, token, &user, nil
}

func ShtabiumAccessState(access *ShtabiumApplicationAccess, token *Token) string {
	if access.State == "revoked" || token == nil || (token.Status != common.TokenStatusEnabled && token.Status != common.TokenStatusExhausted && token.Status != common.TokenStatusExpired) || token.Status == common.TokenStatusDisabled {
		return "revoked"
	}
	if token.Status == common.TokenStatusExpired || (token.ExpiredTime != -1 && token.ExpiredTime <= common.GetTimestamp()) {
		return "expired"
	}
	return "active"
}

// Policy revisions exclude mutable spend counters; changes to actual permissions
// invalidate catalogs, while a concurrent wallet debit does not reprice a route.
func ShtabiumAccessRevision(access *ShtabiumApplicationAccess, token *Token, user *User) (string, error) {
	values := map[string]string{"accessId": access.ID, "state": ShtabiumAccessState(access, token), "userGroup": user.Group, "userStatus": strconv.Itoa(user.Status)}
	if token != nil {
		values["tokenId"] = strconv.Itoa(token.Id)
		values["tokenStatus"] = strconv.Itoa(token.Status)
		keyHash := sha256.Sum256([]byte(token.Key))
		values["credentialRevision"] = hex.EncodeToString(keyHash[:])
		values["group"] = token.Group
		values["autoGroups"] = token.AutoGroups
		values["modelLimits"] = token.ModelLimits
		values["modelLimitsEnabled"] = strconv.FormatBool(token.ModelLimitsEnabled)
		values["allowIps"] = ""
		if token.AllowIps != nil {
			values["allowIps"] = *token.AllowIps
		}
		values["expiresAt"] = strconv.FormatInt(token.ExpiredTime, 10)
		values["unlimitedQuota"] = strconv.FormatBool(token.UnlimitedQuota)
		values["allowUserQuotaQuery"] = strconv.FormatBool(token.AllowUserQuotaQuery)
		values["crossGroupRetry"] = strconv.FormatBool(token.CrossGroupRetry)
	}
	raw, err := common.Marshal(values)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), nil
}

// Fresh database policy is authoritative for Core-managed keys even when the
// ordinary token cache is stale. The opt-in extension leaves other keys alone.
func RefreshShtabiumToken(token *Token) (*Token, error) {
	if token == nil || (!shtabiumAccessEnforcement.Load() && os.Getenv("SHTABIUM_CORE_ENABLED") != "true") {
		return token, nil
	}
	var access ShtabiumApplicationAccess
	err := DB.Where("token_id = ?", token.Id).First(&access).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return token, nil
	}
	if err != nil {
		return nil, errors.Join(ErrDatabase, err)
	}
	_, fresh, user, err := getShtabiumAccess(access.ID, access.CustomerID, access.Deployment, access.Environment)
	if errors.Is(err, ErrCoreUser) || errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, errors.Join(ErrDatabase, err)
	}
	if ShtabiumAccessState(&access, fresh) != "active" || fresh == nil || fresh.Status != common.TokenStatusEnabled || (!fresh.UnlimitedQuota && fresh.RemainQuota <= 0) {
		return nil, ErrTokenInvalid
	}
	if fresh.Key != token.Key {
		return nil, ErrTokenInvalid
	}
	fresh.CoreUser = user.ToBaseUser()
	return fresh, nil
}

func ShtabiumAccessUsability(access *ShtabiumApplicationAccess, token *Token) (bool, *string) {
	state := ShtabiumAccessState(access, token)
	if state != "active" {
		return false, &state
	}
	if token.Status == common.TokenStatusExhausted || (!token.UnlimitedQuota && token.RemainQuota <= 0) {
		reason := "key_quota_exhausted"
		return false, &reason
	}
	return true, nil
}

// Inference authorization follows the token's durable owner scope even while
// management service endpoints are disabled; no caller supplies a customer ID.
func ShtabiumTokenAccess(tokenID int) (*ShtabiumApplicationAccess, *Token, *User, error) {
	var access ShtabiumApplicationAccess
	if err := DB.Where("token_id = ?", tokenID).First(&access).Error; err != nil {
		return nil, nil, nil, err
	}
	return getShtabiumAccess(access.ID, access.CustomerID, access.Deployment, access.Environment)
}
