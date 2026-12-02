package model

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestShtabiumMissingOwnershipRecords(t *testing.T) {
	previous := DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { DB = previous; _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&ShtabiumApplicationAccess{}, &ShtabiumCustomerBinding{}, &User{}, &Token{}))
	accessID := "7e30eb44-6782-4a27-af07-ee6e171e816a"
	customerID := "d2752566-1f19-45e0-a8a4-a7fe5689af01"
	lookup := func() error {
		_, _, _, err := getShtabiumAccess(accessID, customerID, "test", "test")
		return err
	}
	require.ErrorIs(t, lookup(), ErrCoreAccessNotConfigured)
	access := ShtabiumApplicationAccess{ID: accessID, CustomerID: customerID, Deployment: "test", Environment: "test", ApplicationID: "bridge", InstallationID: accessID, Generation: 1, OperationID: accessID, InputHash: "hash", State: "active"}
	require.NoError(t, db.Create(&access).Error)
	require.ErrorIs(t, lookup(), ErrCoreAccessNotConfigured)
	binding := ShtabiumCustomerBinding{Deployment: "test", Environment: "test", CustomerID: customerID, UserID: 123, Issuer: "https://identity.invalid", Subject: "test", ProviderID: 1}
	require.NoError(t, db.Create(&binding).Error)
	require.ErrorIs(t, lookup(), ErrCoreAccessNotConfigured)
	user := User{Id: 123, Username: "owned-test-user", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, lookup())
	_, _, _, err = getShtabiumAccess(accessID, customerID, "other-deployment", "test")
	require.ErrorIs(t, err, ErrCoreAccessNotConfigured)
	require.NoError(t, sqlDB.Close())
	require.Error(t, lookup())
	require.False(t, errors.Is(lookup(), ErrCoreAccessNotConfigured), "database outage must stay retryable")
}
