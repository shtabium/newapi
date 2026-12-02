package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublicPageAvailability(t *testing.T) {
	engine := gin.New()
	engine.Use(PublicPageAvailability())
	engine.NoRoute(func(c *gin.Context) { c.String(http.StatusOK, "available") })
	for _, path := range []string{"/about", "/about/", "/docs", "/docs/guide", "/rankings?period=week", "/api/about", "/api/home_page_content", "/api/rankings/"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			// Disabling these pages applies even to requests carrying credentials.
			request.Header.Set("Authorization", "Bearer unused")
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, request)
			assert.Equal(t, http.StatusNotFound, response.Code)
			assert.Empty(t, response.Body.String())
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		})
	}
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/?aff=test", nil))
	assert.Equal(t, http.StatusTemporaryRedirect, response.Code)
	assert.Equal(t, "/pricing?aff=test", response.Header().Get("Location"))
	for _, path := range []string{"/dashboard", "/pricing", "/playground", "/api/pricing", "/api/status", "/api/user-agreement", "/api/privacy-policy"} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, response.Code, path)
	}
}

func TestConsoleNavigationPreservesPricingAccessAndDisablesContent(t *testing.T) {
	for _, raw := range []string{"", "invalid", "null", `{"home":true,"console":false,"rankings":{"enabled":true},"docs":true,"about":true,"pricing":{"enabled":true,"requireAuth":true}}`} {
		var modules map[string]any
		require.NoError(t, common.UnmarshalJsonStr(common.ConsoleHeaderNavModules(raw), &modules))
		assert.Equal(t, true, modules["console"])
		for _, name := range []string{"home", "rankings", "docs", "about"} {
			assert.Equal(t, false, modules[name], name)
		}
		if raw != "" && raw[0] == '{' {
			assert.Equal(t, map[string]any{"enabled": true, "requireAuth": true}, modules["pricing"])
		}
	}
}
