package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestShtabiumMissingAccessErrorIsExplicit(t *testing.T) {
	for _, item := range []struct {
		err    error
		status int
		code   string
	}{
		{model.ErrCoreAccessNotConfigured, 404, "access_not_configured"},
		{gorm.ErrInvalidDB, 503, "dependency_unavailable"},
		{model.ErrCoreAccessRevoked, 403, "access_revoked"},
	} {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		shtabiumError(context, item.err)
		require.Equal(t, item.status, recorder.Code)
		require.Contains(t, recorder.Body.String(), `"code":"`+item.code+`"`)
		require.NotContains(t, recorder.Body.String(), item.err.Error())
	}
}
