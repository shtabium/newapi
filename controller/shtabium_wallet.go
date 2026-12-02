package controller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	walletAPIPath  = "/api/user/shtabium-wallet"
	walletClientID = "shtabium-newapi"
)

var walletInviteCode = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)
var walletIdempotencyKey = regexp.MustCompile(`^[A-Za-z0-9_-]{22,128}$`)
var walletCoreErrorCode = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)
var walletServiceKey = regexp.MustCompile(`^[a-f0-9]{64}$`)

type ShtabiumWalletAPI struct {
	enabled     bool
	configured  bool
	origin      string
	core        string
	issuer      string
	providerID  int
	deployment  string
	environment string
	client      *http.Client
}

func NewShtabiumWallet() *ShtabiumWalletAPI {
	w := &ShtabiumWalletAPI{enabled: os.Getenv("SHTABIUM_WALLET_ENABLED") == "true"}
	if !w.enabled {
		return w
	}
	w.origin = strings.TrimSpace(os.Getenv("SHTABIUM_WALLET_ORIGIN"))
	w.core = strings.TrimSpace(os.Getenv("SHTABIUM_CORE_PUBLIC_ORIGIN"))
	issuer := strings.TrimRight(strings.TrimSpace(os.Getenv("SHTABIUM_KEYCLOAK_ISSUER")), "/")
	issuerURL, err := url.Parse(issuer)
	providerID, _ := strconv.Atoi(os.Getenv("SHTABIUM_OAUTH_PROVIDER_ID"))
	w.deployment = os.Getenv("SHTABIUM_DEPLOYMENT_ID")
	w.environment = os.Getenv("SHTABIUM_ENVIRONMENT")
	origin, originErr := common.NormalizeOrigin(w.origin)
	core, coreErr := common.NormalizeOrigin(w.core)
	if !common.SessionCookieSecure || os.Getenv("SHTABIUM_CORE_ENABLED") != "true" ||
		!walletServiceKey.MatchString(os.Getenv("SHTABIUM_CORE_WALLET_KEY")) ||
		originErr != nil || origin != w.origin || !strings.HasPrefix(origin, "https://") ||
		coreErr != nil || core != w.core || !strings.HasPrefix(core, "https://") ||
		err != nil || issuerURL.Scheme != "https" || issuerURL.Host == "" || issuerURL.User != nil ||
		issuerURL.RawQuery != "" || issuerURL.Fragment != "" || !strings.HasPrefix(issuerURL.Path, "/realms/") ||
		providerID <= 0 || w.deployment == "" || w.environment == "" {
		common.SysError("Shtabium Wallet configuration is incomplete")
		return w
	}
	w.issuer, w.providerID = issuer, providerID
	// The authorization server and Core are fixed deployment origins.
	w.client = &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	w.configured = true
	return w
}

func walletError(c *gin.Context, status int, code string) {
	c.JSON(status, gin.H{"error": gin.H{"code": code}})
}

func (w *ShtabiumWalletAPI) providerMatches(p *model.CustomOAuthProvider) bool {
	base := w.issuer + "/protocol/openid-connect"
	return p != nil && p.Id == w.providerID && p.Enabled && p.ClientId == walletClientID && p.ClientSecret != "" &&
		p.UserIdField == "sub" && p.AuthorizationEndpoint == base+"/auth" &&
		p.TokenEndpoint == base+"/token" && p.UserInfoEndpoint == base+"/userinfo" &&
		strings.Contains(" "+p.Scopes+" ", " openid ")
}

func (w *ShtabiumWalletAPI) subject(userID int) (string, error) {
	provider, err := model.GetCustomOAuthProviderById(w.providerID)
	if err != nil || !w.providerMatches(provider) {
		return "", errors.New("wallet identity provider unavailable")
	}
	binding, err := model.GetUserOAuthBinding(userID, w.providerID)
	if err != nil || binding == nil || binding.ProviderUserId == "" {
		return "", errors.New("wallet identity not linked")
	}
	return binding.ProviderUserId, nil
}

func (w *ShtabiumWalletAPI) assertion(identity service.AuthIdentity, subject string) (string, error) {
	token, err := service.IssueShtabiumWalletAssertion(identity, w.issuer, subject)
	if err != nil {
		return "", err
	}
	return token, nil
}

func (w *ShtabiumWalletAPI) Status(c *gin.Context) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		walletError(c, http.StatusForbidden, "wallet_session_required")
		return
	}
	status := gin.H{"enabled": w.enabled, "configured": w.configured, "connected": false}
	if !w.configured {
		c.JSON(http.StatusOK, status)
		return
	}
	subject, err := w.subject(identity.UserID)
	status["linked"] = err == nil
	if err != nil {
		c.JSON(http.StatusOK, status)
		return
	}
	if c.Request.Method == http.MethodGet {
		status["connected"] = true
		c.JSON(http.StatusOK, status)
		return
	}
	if c.GetHeader("Origin") != w.origin {
		walletError(c, http.StatusForbidden, "invalid_request")
		return
	}
	var input struct {
		Invite string `json:"invite"`
	}
	if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &input); err != nil ||
		(input.Invite != "" && !walletInviteCode.MatchString(input.Invite)) {
		walletError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	token, err := w.assertion(identity, subject)
	if err != nil {
		walletError(c, http.StatusServiceUnavailable, "wallet_core_unavailable")
		return
	}
	registration := gin.H{}
	if input.Invite != "" {
		invitation, _ := common.Marshal(gin.H{"code": input.Invite})
		data, code, err := w.coreRequest(c.Request.Context(), http.MethodPost, "/v1/referral-intents", "", "", invitation)
		var result struct {
			IntentToken string `json:"intentToken"`
			State       string `json:"state"`
		}
		if err != nil || code != http.StatusOK || common.Unmarshal(data, &result) != nil ||
			(result.IntentToken == "" && result.State != "unavailable") {
			walletError(c, http.StatusBadGateway, "wallet_core_unavailable")
			return
		}
		if result.IntentToken != "" {
			registration["intentToken"] = result.IntentToken
		}
	}
	body, _ := common.Marshal(registration)
	data, code, err := w.coreRequest(c.Request.Context(), http.MethodPost, "/v1/me/register", token, "", body)
	var registered struct {
		CustomerID uuid.UUID              `json:"customerId"`
		Invitation struct{ State string } `json:"invitation"`
	}
	if code == http.StatusForbidden {
		c.Data(code, "application/json", data)
		return
	}
	if err != nil || code < 200 || code >= 300 || common.Unmarshal(data, &registered) != nil || registered.CustomerID == uuid.Nil {
		walletError(c, http.StatusBadGateway, "wallet_core_unavailable")
		return
	}
	status["connected"] = true
	status["invitationUnavailable"] = input.Invite != "" && registered.Invitation.State != "attached"
	c.JSON(http.StatusOK, status)
}

// Forward exposes only routes registered by the Wallet. Core owns the
// financial validation, idempotency and authorization for each operation.
func (w *ShtabiumWalletAPI) Forward(corePath string) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok || !w.configured {
			walletError(c, http.StatusForbidden, "wallet_connection_unavailable")
			return
		}
		subject, err := w.subject(identity.UserID)
		if err != nil {
			walletError(c, http.StatusConflict, "wallet_identity_not_linked")
			return
		}
		if c.Request.Method == http.MethodPost && c.GetHeader("Origin") != w.origin {
			walletError(c, http.StatusForbidden, "invalid_request")
			return
		}
		token, err := w.assertion(identity, subject)
		if err != nil {
			walletError(c, http.StatusServiceUnavailable, "wallet_core_unavailable")
			return
		}
		path := corePath
		if strings.Contains(path, "{id}") {
			id, err := uuid.Parse(c.Param("id"))
			if err != nil || id.String() != c.Param("id") {
				walletError(c, http.StatusBadRequest, "invalid_request")
				return
			}
			path = strings.Replace(path, "{id}", id.String(), 1)
		}
		var body []byte
		key := ""
		if c.Request.Method == http.MethodPost {
			key = c.GetHeader("Idempotency-Key")
			if !walletIdempotencyKey.MatchString(key) {
				walletError(c, http.StatusForbidden, "invalid_request")
				return
			}
			var binding model.ShtabiumCustomerBinding
			err := model.DB.WithContext(c.Request.Context()).Where(&model.ShtabiumCustomerBinding{
				Deployment: w.deployment, Environment: w.environment,
				UserID: identity.UserID, Issuer: w.issuer, Subject: subject, ProviderID: w.providerID,
			}).First(&binding).Error
			if err != nil || binding.Suspended {
				walletError(c, http.StatusConflict, "wallet_binding_pending")
				return
			}
			body, err = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
			if err != nil {
				walletError(c, http.StatusBadRequest, "invalid_request")
				return
			}
		} else {
			query := c.Request.URL.Query()
			if len(c.Request.URL.RawQuery) > 256 {
				walletError(c, http.StatusBadRequest, "invalid_request")
				return
			}
			if len(query) != 0 {
				path += "?" + query.Encode()
			}
		}
		data, status, err := w.coreRequest(c.Request.Context(), c.Request.Method, path, token, key, body)
		if err != nil || status >= 500 || status < 200 || (status >= 300 && status < 400) {
			walletError(c, http.StatusBadGateway, "wallet_core_unavailable")
			return
		}
		if status == http.StatusUnauthorized {
			walletError(c, http.StatusPreconditionRequired, "wallet_reconnect")
			return
		}
		if status >= 400 {
			var failure struct {
				Error struct{ Code string } `json:"error"`
			}
			if common.Unmarshal(data, &failure) != nil || !walletCoreErrorCode.MatchString(failure.Error.Code) {
				failure.Error.Code = "wallet_core_unavailable"
			}
			walletError(c, status, failure.Error.Code)
			return
		}
		if c.Request.Method == http.MethodPost && (corePath == "/v1/topups/quotes" || corePath == "/v1/topups/orders") {
			var accepted struct {
				OperationID string `json:"operationId"`
			}
			if common.Unmarshal(data, &accepted) != nil {
				walletError(c, http.StatusBadGateway, "wallet_core_unavailable")
				return
			}
			id, err := uuid.Parse(accepted.OperationID)
			if err != nil {
				walletError(c, http.StatusBadGateway, "wallet_core_unavailable")
				return
			}
			data, status, err = w.coreRequest(c.Request.Context(), http.MethodGet, "/v1/operations/"+id.String(), token, "", nil)
			if err != nil || status != http.StatusOK {
				walletError(c, http.StatusBadGateway, "wallet_core_unavailable")
				return
			}
		}
		c.Data(status, "application/json", data)
	}
}

func (w *ShtabiumWalletAPI) coreRequest(ctx context.Context, method, path, token, key string, body []byte) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, method, w.core+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response, err := w.client.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	const maxBody = 1 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if len(data) > maxBody {
		return nil, 0, errors.New("wallet response too large")
	}
	return data, response.StatusCode, err
}
