package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrCoreInput    = errors.New("invalid Core input")
	ErrCoreConflict = errors.New("Core operation conflicts with durable evidence")
	ErrCoreMode     = errors.New("Core credit requires database-authoritative quota mode")
	ErrCoreUser     = errors.New("Core customer is unavailable")
	coreUSD         = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})(\.[0-9]{1,18})?$`)
	coreExternalID  = regexp.MustCompile(`^[a-z0-9_:-]{1,256}$`)
	coreHash        = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Pin a NewAPI database to one Core deployment/environment. Pointing a test
// process at an initialized production database must fail before serving traffic.
type ShtabiumDeploymentScope struct {
	ID          int    `gorm:"primaryKey;autoIncrement:false"`
	Deployment  string `gorm:"type:varchar(64);not null"`
	Environment string `gorm:"type:varchar(16);not null"`
	CreatedAt   time.Time
}

func InitializeShtabiumDeploymentScope() {
	scope := ShtabiumDeploymentScope{ID: 1, Deployment: os.Getenv("SHTABIUM_DEPLOYMENT_ID"), Environment: os.Getenv("SHTABIUM_ENVIRONMENT"), CreatedAt: time.Now().UTC()}
	if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&scope).Error; err != nil {
		panic("Shtabium database scope initialization failed")
	}
	var stored ShtabiumDeploymentScope
	if err := DB.First(&stored, 1).Error; err != nil {
		panic("Shtabium database scope is unavailable")
	}
	if stored.Deployment != scope.Deployment || stored.Environment != scope.Environment {
		panic("NewAPI database belongs to a different Shtabium scope")
	}
}

// Core owns customer IDs; NewAPI alone owns these bindings and wallet receipts.
// Neither table is accessible through ordinary customer/admin mutation endpoints.
type ShtabiumCustomerBinding struct {
	ID                  int64  `gorm:"primaryKey"`
	Deployment          string `gorm:"type:varchar(64);not null;uniqueIndex:ux_core_customer,priority:1;uniqueIndex:ux_core_user,priority:1"`
	Environment         string `gorm:"type:varchar(16);not null;uniqueIndex:ux_core_customer,priority:2;uniqueIndex:ux_core_user,priority:2"`
	CustomerID          string `gorm:"type:char(36);not null;uniqueIndex:ux_core_customer,priority:3"`
	UserID              int    `gorm:"not null;uniqueIndex:ux_core_user,priority:3;index:ix_core_binding_user"`
	Issuer              string `gorm:"type:varchar(512);not null"`
	Subject             string `gorm:"type:varchar(256);not null"`
	ProviderID          int    `gorm:"not null"`
	Suspended           bool   `gorm:"not null;default:false"`
	RestrictionRevision int    `gorm:"not null;default:0"`
	CreatedAt           time.Time
}

type ShtabiumCreditReceipt struct {
	ID                 int64     `json:"-" gorm:"primaryKey"`
	Deployment         string    `json:"-" gorm:"type:varchar(64);not null;uniqueIndex:ux_core_credit,priority:1"`
	Environment        string    `json:"environment" gorm:"type:varchar(16);not null;uniqueIndex:ux_core_credit,priority:2"`
	ExternalCreditID   string    `json:"externalCreditId" gorm:"type:varchar(256);not null;uniqueIndex:ux_core_credit,priority:3"`
	CustomerID         string    `json:"customerId" gorm:"type:char(36);not null;index"`
	NewAPIUserID       string    `json:"newApiUserId" gorm:"type:varchar(20);not null"`
	AmountUSD          string    `json:"amountUsd" gorm:"type:varchar(40);not null"`
	QuotaUnits         string    `json:"quotaUnits" gorm:"type:varchar(20);not null"`
	ConversionRevision string    `json:"conversionRevision" gorm:"type:char(64);not null"`
	InputHash          string    `json:"inputHash" gorm:"type:char(64);not null"`
	ReceiptID          string    `json:"receiptId" gorm:"type:char(36);not null;uniqueIndex"`
	AppliedAt          time.Time `json:"appliedAt"`
}

type ShtabiumCreditIntent struct {
	ExternalCreditID   string `json:"externalCreditId"`
	CustomerID         string `json:"customerId"`
	NewAPIUserID       string `json:"newApiUserId"`
	AmountUSD          string `json:"amountUsd"`
	QuotaUnits         string `json:"quotaUnits"`
	ConversionRevision string `json:"conversionRevision"`
	Environment        string `json:"environment"`
	InputHash          string `json:"inputHash"`
}

func ShtabiumQuotaConversion() (string, string, error) {
	return ShtabiumQuotaConversionFor(common.QuotaPerUnit)
}

// ShtabiumQuotaConversionFor preserves the admitted conversion when a request
// reaches durable reservation after a deployment setting has changed.
func ShtabiumQuotaConversionFor(quotaPerUnit float64) (string, string, error) {
	if math.IsNaN(quotaPerUnit) || math.IsInf(quotaPerUnit, 0) {
		return "", "", ErrCoreMode
	}
	unit := decimal.NewFromFloat(quotaPerUnit)
	if !unit.IsPositive() || !unit.Equal(unit.Truncate(0)) {
		return "", "", ErrCoreMode
	}
	value := unit.String()
	hash := sha256.Sum256([]byte("shtabium-quota-v1\n" + os.Getenv("SHTABIUM_DEPLOYMENT_ID") + "\n" + value))
	return value, hex.EncodeToString(hash[:]), nil
}

// EnsureShtabiumCustomer converges with an existing Custom OAuth binding. An
// insertion race rolls back its losing user; retry resolves the winning binding.
// Email/username/contact are never identity evidence and administrators are excluded.
func EnsureShtabiumCustomer(customerID, issuer, subject string) (*ShtabiumCustomerBinding, error) {
	if _, err := uuid.Parse(customerID); err != nil || issuer != os.Getenv("SHTABIUM_KEYCLOAK_ISSUER") || subject == "" || len(subject) > 256 {
		return nil, ErrCoreInput
	}
	providerID, err := strconv.Atoi(os.Getenv("SHTABIUM_OAUTH_PROVIDER_ID"))
	if err != nil || providerID <= 0 {
		return nil, ErrCoreInput
	}
	deployment, environment := os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT")
	var result ShtabiumCustomerBinding
	err = DB.Transaction(func(tx *gorm.DB) error {
		if common.QuotaForNewUser != 0 || common.QuotaForInvitee != 0 || common.QuotaForInviter != 0 {
			return ErrCoreMode
		}
		var provider CustomOAuthProvider
		if err := tx.First(&provider, providerID).Error; err != nil {
			return err
		}
		if !provider.Enabled || provider.UserIdField != "sub" || provider.TokenEndpoint != issuer+"/protocol/openid-connect/token" || provider.UserInfoEndpoint != issuer+"/protocol/openid-connect/userinfo" {
			return ErrCoreInput
		}
		err := tx.Where("deployment = ? AND environment = ? AND customer_id = ?", deployment, environment, customerID).First(&result).Error
		if err == nil {
			if result.Issuer != issuer || result.Subject != subject || result.ProviderID != providerID {
				return ErrCoreConflict
			}
			var binding UserOAuthBinding
			if err := tx.Where("provider_id = ? AND provider_user_id = ? AND user_id = ?", providerID, subject, result.UserID).First(&binding).Error; err != nil {
				return ErrCoreConflict
			}
			if binding.ProviderUserId != subject {
				return ErrCoreConflict
			}
			var user User
			if err := tx.First(&user, result.UserID).Error; err != nil {
				return ErrCoreUser
			}
			if user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
				return ErrCoreUser
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var oauthBinding UserOAuthBinding
		err = tx.Where("provider_id = ? AND provider_user_id = ?", providerID, subject).First(&oauthBinding).Error
		var user User
		if err == nil {
			if oauthBinding.ProviderUserId != subject {
				return ErrCoreConflict
			}
			if err := lockForUpdate(tx).First(&user, oauthBinding.UserId).Error; err != nil {
				return ErrCoreUser
			}
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			user = User{Username: "sh_" + uuid.NewString()[:16], DisplayName: "Shtabium", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: 0, AffCode: uuid.NewString()}
			user.AffCode = user.AffCode[:32]
			user.SetSetting(dto.UserSetting{})
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
			if err := CreateUserOAuthBindingWithTx(tx, &UserOAuthBinding{UserId: user.Id, ProviderId: providerID, ProviderUserId: subject}); err != nil {
				return err
			}
		} else {
			return err
		}
		if user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
			return ErrCoreUser
		}
		result = ShtabiumCustomerBinding{Deployment: deployment, Environment: environment, CustomerID: customerID, UserID: user.Id, Issuer: issuer, Subject: subject, ProviderID: providerID, CreatedAt: time.Now().UTC()}
		return tx.Create(&result).Error
	})
	return &result, err
}

func GetShtabiumCredit(externalID string) (*ShtabiumCreditReceipt, error) {
	if !coreExternalID.MatchString(externalID) {
		return nil, ErrCoreInput
	}
	var receipt ShtabiumCreditReceipt
	err := DB.Where("deployment = ? AND environment = ? AND external_credit_id = ?", os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT"), externalID).First(&receipt).Error
	return &receipt, err
}

// ApplyShtabiumCredit commits a unique receipt and wallet delta in ONE NewAPI
// transaction. It rejects cache/batch modes until their crash-safe protocol is
// separately implemented and qualified; it never calls an unkeyed quota API.
func ApplyShtabiumCredit(intent ShtabiumCreditIntent) (*ShtabiumCreditReceipt, error) {
	if !coreExternalID.MatchString(intent.ExternalCreditID) || !coreUSD.MatchString(intent.AmountUSD) || !coreHash.MatchString(intent.InputHash) || intent.Environment != os.Getenv("SHTABIUM_ENVIRONMENT") {
		return nil, ErrCoreInput
	}
	if _, err := uuid.Parse(intent.CustomerID); err != nil {
		return nil, ErrCoreInput
	}
	canonical, err := common.Marshal(map[string]string{"externalCreditId": intent.ExternalCreditID, "customerId": intent.CustomerID, "newApiUserId": intent.NewAPIUserID, "amountUsd": intent.AmountUSD, "quotaUnits": intent.QuotaUnits, "conversionRevision": intent.ConversionRevision, "environment": intent.Environment})
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(canonical)
	if hex.EncodeToString(hash[:]) != intent.InputHash {
		return nil, ErrCoreInput
	}
	existing, err := GetShtabiumCredit(intent.ExternalCreditID)
	if err == nil {
		if existing.InputHash != intent.InputHash {
			return nil, ErrCoreConflict
		}
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if common.RedisEnabled || common.BatchUpdateEnabled {
		return nil, ErrCoreMode
	}
	perUSD, revision, err := ShtabiumQuotaConversion()
	if err != nil || revision != intent.ConversionRevision {
		return nil, ErrCoreConflict
	}
	amount, err := decimal.NewFromString(intent.AmountUSD)
	if err != nil || !amount.IsPositive() {
		return nil, ErrCoreInput
	}
	units, err := decimal.NewFromString(perUSD)
	if err != nil {
		return nil, err
	}
	units = amount.Mul(units)
	if !units.Equal(units.Truncate(0)) || units.String() != intent.QuotaUnits {
		return nil, ErrCoreInput
	}
	quota, err := common.WalletQuotaFromDecimalStrict(units)
	if err != nil || quota <= 0 {
		return nil, ErrCoreInput
	}
	var receipt ShtabiumCreditReceipt
	err = DB.Transaction(func(tx *gorm.DB) error {
		var binding ShtabiumCustomerBinding
		if err := tx.Where("deployment = ? AND environment = ? AND customer_id = ?", os.Getenv("SHTABIUM_DEPLOYMENT_ID"), intent.Environment, intent.CustomerID).First(&binding).Error; err != nil {
			return ErrCoreUser
		}
		if strconv.Itoa(binding.UserID) != intent.NewAPIUserID {
			return ErrCoreConflict
		}
		var user User
		if err := lockForUpdate(tx).First(&user, binding.UserID).Error; err != nil {
			return ErrCoreUser
		}
		if user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
			return ErrCoreUser
		}
		receipt = ShtabiumCreditReceipt{Deployment: binding.Deployment, Environment: intent.Environment, ExternalCreditID: intent.ExternalCreditID, CustomerID: intent.CustomerID, NewAPIUserID: intent.NewAPIUserID, AmountUSD: intent.AmountUSD, QuotaUnits: intent.QuotaUnits, ConversionRevision: intent.ConversionRevision, InputHash: intent.InputHash, ReceiptID: uuid.NewString(), AppliedAt: time.Now().UTC()}
		inserted := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt)
		if inserted.Error != nil {
			return inserted.Error
		}
		var stored ShtabiumCreditReceipt
		if err := tx.Where("deployment = ? AND environment = ? AND external_credit_id = ?", binding.Deployment, intent.Environment, intent.ExternalCreditID).First(&stored).Error; err != nil {
			return err
		}
		if stored.InputHash != intent.InputHash {
			return ErrCoreConflict
		}
		if stored.ReceiptID != receipt.ReceiptID {
			receipt = stored
			return nil
		}
		changed := tx.Model(&User{}).Where("id = ? AND quota <= ?", user.Id, common.MaxWalletQuota-quota).Update("quota", gorm.Expr("quota + ?", quota))
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrWalletQuotaLimitExceeded
		}
		return nil
	})
	return &receipt, err
}
