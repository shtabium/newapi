package router

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Explicit opt-in internal extension. Dedicated per-scope keys are not admin
// sessions, inference keys or customer tokens. Network isolation/TLS are required
// by the deployment contract; headers alone do not grant authorization.
func SetShtabiumCoreRouter(router *gin.Engine) {
	model.InitializeShtabiumAccessEnforcement()
	if os.Getenv("SHTABIUM_CORE_ENABLED") != "true" {
		return
	}
	deployment, environment := os.Getenv("SHTABIUM_DEPLOYMENT_ID"), os.Getenv("SHTABIUM_ENVIRONMENT")
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(deployment) || (environment != "test" && environment != "production") {
		panic("invalid Shtabium Core deployment scope")
	}
	seenKeys := map[string]bool{}
	for scope, variable := range map[string]string{"read": "SHTABIUM_CORE_READ_KEYS", "provision": "SHTABIUM_CORE_PROVISION_KEYS", "credit": "SHTABIUM_CORE_CREDIT_KEYS"} {
		keys := strings.Split(os.Getenv(variable), ",")
		if len(keys) > 4 {
			panic("too many Shtabium Core rotation keys")
		}
		expected := make([][32]byte, 0, len(keys))
		for _, key := range keys {
			if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(key) {
				panic("Shtabium Core requires dedicated random 256-bit keys")
			}
			if seenKeys[key] {
				panic("Shtabium scope keys must be distinct")
			}
			seenKeys[key] = true
			expected = append(expected, sha256.Sum256([]byte(key)))
		}
		group := router.Group("/internal/shtabium/v1")
		group.Use(middleware.GlobalAPIRateLimit())
		group.Use(func(c *gin.Context) {
			c.Header("Cache-Control", "no-store")
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
			provided, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
			digest := sha256.Sum256([]byte(provided))
			valid := 0
			for _, candidate := range expected {
				valid |= subtle.ConstantTimeCompare(digest[:], candidate[:])
			}
			if !ok || len(provided) != 64 || valid != 1 || c.GetHeader("X-Core-Audience") != "shtabium-newapi-internal" || c.GetHeader("X-Core-Deployment") != deployment || c.GetHeader("X-Core-Environment") != environment {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": gin.H{"code": "unauthorized"}})
				return
			}
			c.Next()
		})
		switch scope {
		case "read":
			group.GET("/customer-restrictions/:id", controller.ShtabiumGetRestriction)
			group.GET("/capabilities", controller.ShtabiumCapabilities)
			group.GET("/access/:id", controller.ShtabiumAccessStatus)
			group.GET("/access/:id/wallet", controller.ShtabiumWallet)
			group.GET("/customers/:customerId/spend-summary", controller.ShtabiumSpendSummary)
			group.GET("/access/:id/catalog", controller.ShtabiumCatalog)
			group.GET("/access/:id/inference/:requestId", controller.ShtabiumInferenceReceipt)
		case "provision":
			group.POST("/customer-restrictions", controller.ShtabiumApplyRestriction)
			group.POST("/customer-bindings", controller.ShtabiumEnsureCustomer)
			group.POST("/application-access", controller.ShtabiumEnsureAccess)
			group.GET("/access/:id/credentials", controller.ShtabiumAccessCredentials)
			group.POST("/access/:id/revoke", controller.ShtabiumRevokeAccess)
		case "credit":
			group.POST("/credits", controller.ShtabiumApplyCredit)
			group.GET("/credits/:id", controller.ShtabiumGetCredit)
		}
	}
	if err := model.ClearShtabiumWalletGrants(); err != nil {
		panic("failed to remove obsolete Shtabium wallet grants")
	}
	model.InitializeShtabiumDeploymentScope()
	service.StartInferenceBillingReconciler()
}
