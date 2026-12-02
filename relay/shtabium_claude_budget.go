package relay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Check the managed route's declared tool budget against the final Messages
// body, including channel overrides. Measurements are wire bytes, not tokens.
// Large histories and images do not consume the budget for tool declarations.
func checkHostedClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, converted any, final []byte, passthrough common.BodyStorage) *types.NewAPIError {
	switch converted.(type) {
	case *dto.ClaudeRequest, *vertex.VertexAIClaudeRequest:
	default:
		return nil
	}
	value, _ := c.Get(service.ShtabiumAdmissionCatalogKey)
	catalog, ok := value.(*service.ShtabiumCatalog)
	if !ok || catalog == nil || !catalog.Usable {
		return nil
	}
	routeID := c.GetHeader("X-Shtabium-Route")
	for _, route := range catalog.Routes {
		if route.ID != routeID {
			continue
		}
		for _, entry := range route.Models {
			if entry.ID != info.OriginModelName {
				continue
			}
			return checkClaudeToolBudget(c, info, final, passthrough, entry.MaxRequestToolBytes)
		}
		break
	}
	return nil
}

func checkClaudeToolBudget(c *gin.Context, info *relaycommon.RelayInfo, final []byte, passthrough common.BodyStorage, limit int) *types.NewAPIError {
	var bodyBytes int64
	var toolBytes, tools, systemBytes, messageBytes int
	if passthrough != nil {
		bodyBytes = passthrough.Size()
		if !passthrough.IsDisk() {
			final, _ = passthrough.Bytes()
		}
	} else {
		bodyBytes = int64(len(final))
	}
	systemBytes, messageBytes = -1, -1
	if len(final) != 0 {
		var selected [3]ojson.Result
		fields := ojson.GetManyBytesNoCopy(selected[:], final, "tools", "system", "messages")
		if fields[0].IsArray() {
			toolBytes, tools = len(fields[0].Raw), int(fields[0].Get("#").Int())
		}
		systemBytes, messageBytes = len(fields[1].Raw), len(fields[2].Raw)
	}
	if limit > 0 || len(final) == 0 {
		// Match ordinary JSON decoding for repeated keys, even in verbatim
		// passthrough. Decode just Tools; the seekable decoder can skip large
		// attachments without materializing them.
		var reader io.Reader = bytes.NewReader(final)
		var err error
		if passthrough != nil && len(final) == 0 {
			var stored io.ReadCloser
			stored, err = passthrough.NewReader()
			if err == nil {
				defer stored.Close()
				reader = stored
			}
		}
		var shape struct {
			Tools common.RawMessage `json:"tools"`
		}
		if err == nil {
			err = common.DecodeJsonBody(reader, &shape)
		}
		if err != nil {
			if limit > 0 {
				return types.NewError(errors.New("could not measure tool declarations"), types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
			}
			toolBytes, tools = -1, -1
		} else {
			toolBytes, tools = 0, 0
			if field := ojson.ParseBytes(shape.Tools); field.IsArray() {
				toolBytes, tools = len(shape.Tools), int(field.Get("#").Int())
			}
		}
	}
	var ingressBytes int64 = -1
	value, _ := c.Get(common.KeyBodyStorage)
	if storage, ok := value.(common.BodyStorage); ok {
		ingressBytes = storage.Size()
	}
	rejected := limit > 0 && toolBytes > limit
	logger.LogInfo(c, fmt.Sprintf("managed Claude egress shape channel=%d ingress_wire_bytes=%d final_wire_bytes=%d final_system_wire_bytes=%d final_messages_wire_bytes=%d final_tools_wire_bytes=%d final_tools=%d tool_byte_limit=%d rejected=%t",
		info.ChannelId, ingressBytes, bodyBytes, systemBytes, messageBytes, toolBytes, tools, limit, rejected))
	if !rejected {
		return nil
	}
	return types.NewErrorWithStatusCode(
		fmt.Errorf("Tool declarations exceed the configured budget for this model (%d bytes, limit %d). Disable unused tools or choose a route that supports a larger tool inventory.", toolBytes, limit),
		types.ErrorCode("request_tool_budget_exceeded"), http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
}
