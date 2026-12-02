package controller

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestShtabiumWalletAssertionDelegatesTheCurrentNewAPISession(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Setenv("SHTABIUM_CORE_WALLET_KEY", key)
	identity := service.AuthIdentity{UserID: 41, SessionID: "active-session", SessionVersion: 2, UserAuthVersion: 7}
	first, err := service.IssueShtabiumWalletAssertion(identity, "https://auth.example.test/realms/shtabium", "kc-subject")
	require.NoError(t, err)
	second, err := service.IssueShtabiumWalletAssertion(identity, "https://auth.example.test/realms/shtabium", "kc-subject")
	require.NoError(t, err)
	assert.NotEqual(t, first, second, "each proxied request gets an independent short-lived assertion")

	parsed, err := jwt.Parse(first, func(token *jwt.Token) (any, error) {
		assert.Equal(t, jwt.SigningMethodHS256.Alg(), token.Method.Alg())
		return hex.DecodeString(key)
	}, jwt.WithIssuer("shtabium-newapi-wallet"), jwt.WithAudience("shtabium-wallet"))
	require.NoError(t, err)
	claims, ok := parsed.Claims.(jwt.MapClaims)
	require.True(t, ok)
	assert.Equal(t, "kc-subject", claims["sub"])
	assert.Equal(t, "https://auth.example.test/realms/shtabium", claims["identity_issuer"])
	assert.Equal(t, float64(identity.UserID), claims["uid"])
	assert.Equal(t, identity.SessionID, claims["sid"])
	assert.Equal(t, float64(identity.SessionVersion), claims["sv"])
	assert.Equal(t, float64(identity.UserAuthVersion), claims["uv"])
	expiresAt, ok := claims["exp"].(float64)
	require.True(t, ok)
	assert.InDelta(t, time.Now().Add(30*time.Second).Unix(), int64(expiresAt), 2)
}

func TestShtabiumWalletAssertionRequiresDedicatedKey(t *testing.T) {
	t.Setenv("SHTABIUM_CORE_WALLET_KEY", "")
	_, err := service.IssueShtabiumWalletAssertion(service.AuthIdentity{
		UserID: 1, SessionID: "active-session", SessionVersion: 1, UserAuthVersion: 1,
	}, "https://auth.example.test/realms/shtabium", "kc-subject")
	assert.ErrorIs(t, err, service.ErrShtabiumWalletAssertion)
}

func TestShtabiumWalletStartupClearsObsoleteKCGrants(t *testing.T) {
	oldDB, oldSecret, oldRedis := model.DB, common.SessionSecret, common.RedisEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		model.DB, common.SessionSecret, common.RedisEnabled = oldDB, oldSecret, oldRedis
		require.NoError(t, sqlDB.Close())
	})
	model.DB = db
	common.SessionSecret, common.RedisEnabled = "wallet-cleanup-secret", false
	require.NoError(t, db.AutoMigrate(&model.UserSession{}))
	require.NoError(t, db.Exec("ALTER TABLE user_sessions ADD COLUMN shtabium_grant TEXT").Error)
	require.NoError(t, db.Exec("ALTER TABLE user_sessions ADD COLUMN shtabium_refresh_at INTEGER").Error)
	now := time.Now().Unix()
	session := &model.UserSession{
		SID: "obsolete-wallet-session", UserID: 9, Version: 1, UserAuthVersion: 1,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-hash", LoginMethod: "oauth:shtabium",
		LastActiveAt: now, ExpiresAt: now + 3600,
	}
	require.NoError(t, model.CreateUserSession(session))
	require.NoError(t, db.Model(&model.UserSession{}).Where("sid = ?", session.SID).Updates(map[string]any{
		"shtabium_grant": "encrypted-old-kc-token", "shtabium_refresh_at": now + 25,
	}).Error)
	require.NoError(t, model.ClearShtabiumWalletGrants())
	var stored struct {
		Grant   string `gorm:"column:grant"`
		Refresh *int64 `gorm:"column:refresh"`
	}
	require.NoError(t, db.Table("user_sessions").Select("shtabium_grant AS grant, shtabium_refresh_at AS refresh").Where("sid = ?", session.SID).Take(&stored).Error)
	assert.Empty(t, stored.Grant)
	assert.Nil(t, stored.Refresh)
}
