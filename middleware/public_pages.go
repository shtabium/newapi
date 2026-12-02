package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// PublicPageAvailability blocks content before the SPA shell or API handler is
// sent. Root remains a useful entry point by redirecting to the model square.
func PublicPageAvailability() gin.HandlerFunc {
	return func(c *gin.Context) {
		if common.PublicContentPagesEnabled {
			return
		}
		path := strings.TrimSuffix(c.Request.URL.Path, "/")
		if path == "" {
			target := "/pricing"
			if c.Request.URL.RawQuery != "" {
				target += "?" + c.Request.URL.RawQuery
			}
			c.Redirect(http.StatusTemporaryRedirect, target)
			c.Abort()
			return
		}
		for _, prefix := range []string{"/about", "/docs", "/rankings", "/api/about", "/api/home_page_content", "/api/rankings"} {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				c.Header("Cache-Control", "no-store")
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
		}
	}
}
