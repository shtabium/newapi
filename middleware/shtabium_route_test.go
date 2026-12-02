package middleware

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShtabiumCatalogObservationDoesNotGateFreshAdmission(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousPrices := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrices)) })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-4o":1,"gpt-4o-mini":0.5}`))
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
	})
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("SHTABIUM_MODEL_METADATA_FILE", "")
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = false, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "admission.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.ShtabiumApplicationAccess{}, &model.ShtabiumCustomerBinding{}, &model.Channel{}, &model.Ability{}))
	user := model.User{Id: 123, Username: "catalog-observation-test", Group: "default", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000000}
	require.NoError(t, db.Create(&user).Error)
	token := model.Token{Id: 321, UserId: user.Id, Key: "local-synthetic-test-key", Status: common.TokenStatusEnabled, Group: "default", ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, db.Create(&token).Error)
	access := model.ShtabiumApplicationAccess{ID: "e41aab0a-4418-4916-a23f-a9163e367c18", CustomerID: "18f4b40c-ec9e-452e-8bc8-39664eccb856", Deployment: "test", Environment: "test", ApplicationID: "bridge", InstallationID: "58cf497c-383c-49d4-9dc3-d84f88ae24d0", Generation: 1, OperationID: "test-operation", State: "active", TokenID: &token.Id}
	require.NoError(t, db.Create(&access).Error)
	require.NoError(t, db.Create(&model.ShtabiumCustomerBinding{CustomerID: access.CustomerID, Deployment: access.Deployment, Environment: access.Environment, UserID: user.Id, Issuer: "https://identity.invalid", Subject: "test"}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "synthetic", Group: "default", Models: "gpt-4o"}).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "gpt-4o", ChannelId: 1, Enabled: true}).Error)
	initial, err := service.ExportShtabiumCatalog(&access, &token, &user)
	require.NoError(t, err)
	repeated, err := service.ExportShtabiumCatalog(&access, &token, &user)
	require.NoError(t, err)
	require.Equal(t, initial.CatalogRevision, repeated.CatalogRevision, "observation timestamps cannot change policy identity")
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "gpt-4o-mini", ChannelId: 1, Enabled: true}).Error)
	route := service.ShtabiumRouteID("default")
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	context.Request.Header.Set("X-Shtabium-Route", route)
	context.Request.Header.Set("X-Shtabium-Catalog-Revision", initial.CatalogRevision)
	require.True(t, BindShtabiumRequestRoute(context, &token), "unrelated catalog additions cannot reject an unchanged route")
	raw, exists := context.Get(service.ShtabiumAdmissionCatalogKey)
	require.True(t, exists)
	catalog := raw.(*service.ShtabiumCatalog)
	require.NotEqual(t, initial.CatalogRevision, catalog.CatalogRevision)
	info := &relaycommon.RelayInfo{OriginModelName: "gpt-4o", UserGroup: "default", UsingGroup: "default"}
	require.NoError(t, service.BindShtabiumRequestPricing(context, info))
	require.NotNil(t, info.AdmittedPricing)
	ratio := info.AdmittedPricing.PriceData.ModelRatio
	catalog.Routes[0].Models[0].AdmittedPricing.PriceData.ModelRatio = ratio + 1
	require.NoError(t, service.BindShtabiumRequestPricing(context, info))
	require.Equal(t, ratio, info.AdmittedPricing.PriceData.ModelRatio, "admitted request keeps its frozen pricing")
	for _, test := range []struct {
		name, route, revision string
		disabled              bool
	}{
		{name: "malformed revision", route: route, revision: "invalid"},
		{name: "unowned route", route: service.ShtabiumRouteID("unowned"), revision: strings.Repeat("a", 64)},
		{name: "revoked token", route: route, revision: initial.CatalogRevision, disabled: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.disabled {
				require.NoError(t, db.Model(&model.Token{}).Where("id = ?", token.Id).Update("status", common.TokenStatusDisabled).Error)
			}
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			context.Request.Header.Set("X-Shtabium-Route", test.route)
			context.Request.Header.Set("X-Shtabium-Catalog-Revision", test.revision)
			require.False(t, BindShtabiumRequestRoute(context, &token))
			require.GreaterOrEqual(t, recorder.Code, http.StatusBadRequest)
			_, exists := context.Get(service.ShtabiumAdmissionCatalogKey)
			require.False(t, exists)
		})
	}
}
