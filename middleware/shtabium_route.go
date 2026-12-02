package middleware

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

// A request-scoped selection; neither the account nor the shared token changes.
// Fresh server-owned policy authorizes admission. The client's catalog revision
// is an observation, never an authorization grant or a global optimistic lock.
func BindShtabiumRequestRoute(c *gin.Context, token *model.Token) bool {
	routeID := c.GetHeader("X-Shtabium-Route")
	if routeID == "" {
		return true
	}
	if len(routeID) > 128 || len(c.GetHeader("X-Shtabium-Catalog-Revision")) != 64 {
		return rejectShtabiumRoute(c, http.StatusBadRequest, i18n.MsgShtabiumRouteInvalid, "invalid_route_selection")
	}
	access, fresh, user, err := model.ShtabiumTokenAccess(token.Id)
	if err != nil {
		return rejectShtabiumRoute(c, http.StatusForbidden, i18n.MsgShtabiumRouteUnavailable, "route_model_unavailable")
	}
	catalog, err := service.ExportShtabiumCatalog(access, fresh, user)
	if err != nil {
		return rejectShtabiumRoute(c, http.StatusForbidden, i18n.MsgTokenInvalid, "access_revoked")
	}
	allowed := false
	for _, route := range catalog.Routes {
		if route.ID == routeID && len(route.Models) > 0 {
			allowed = true
			break
		}
	}
	group, err := service.ShtabiumRouteGroup(routeID)
	if err != nil || !allowed {
		return rejectShtabiumRoute(c, http.StatusForbidden, i18n.MsgShtabiumRouteUnavailable, "route_model_unavailable")
	}
	c.Set(service.ShtabiumAdmissionCatalogKey, catalog)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
	common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, false)
	return true
}

func rejectShtabiumRoute(c *gin.Context, status int, key, code string) bool {
	abortWithOpenAiMessage(c, status, i18n.T(c, key), types.ErrorCode(code))
	return false
}
