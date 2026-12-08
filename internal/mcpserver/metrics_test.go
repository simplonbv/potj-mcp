package mcpserver_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/metrics/metricstest"
)

func TestToolMetrics(t *testing.T) {
	recorded := metricstest.New(t)
	h := newTestHTTP(t)
	leiden, delft := h.token(t, auth.ScopePromptRead, "leiden"), h.token(t, auth.ScopePromptRead, "delft")
	get := map[string]any{"name": "prompt_get", "arguments": map[string]any{"id": 1}}

	h.post(t, modernVersion, leiden, "tools/call", get)
	h.post(t, modernVersion, leiden, "tools/call", get)
	h.post(t, modernVersion, delft, "tools/call", get)
	// Failures: no scope, invalid arguments, and tools that do not exist.
	h.post(t, modernVersion, h.token(t, "", "delft"), "tools/call", get)
	h.post(t, modernVersion, leiden, "tools/call", map[string]any{"name": "prompt_get", "arguments": map[string]any{"id": "x"}})
	h.post(t, modernVersion, leiden, "tools/call", map[string]any{"name": "made_up_1"})
	h.post(t, modernVersion, leiden, "tools/call", map[string]any{"name": "made_up_2"})
	// Not tool calls; only the first is a request that counts.
	h.post(t, modernVersion, leiden, "tools/list", nil)
	h.post(t, modernVersion, leiden, "made/up", nil)
	require.Equal(t, http.StatusAccepted, h.post(t, legacyVersion, leiden, "notifications/initialized", nil).Code)
	require.Equal(t, http.StatusUnauthorized, h.post(t, modernVersion, "", "tools/call", get).Code)
	require.Equal(t, http.StatusForbidden,
		h.post(t, modernVersion, h.token(t, auth.ScopePromptRead, nil), "tools/call", get).Code)

	require.Equal(t, map[string]int{
		"gen_ai.tool.name=prompt_get,mcp.method.name=tools/call":                       3,
		"error.type=tool_error,gen_ai.tool.name=prompt_get,mcp.method.name=tools/call": 2,
		"error.type=-32602,gen_ai.tool.name=_OTHER,mcp.method.name=tools/call":         2,
	}, recorded.Counts(t, "mcp.server.operation.duration"))
	require.Equal(t, map[string]int{
		"gen_ai.tool.name=prompt_get,mcp.method.name=tools/call,potj.organization=leiden": 3,
		"gen_ai.tool.name=prompt_get,mcp.method.name=tools/call,potj.organization=delft":  2,
		"gen_ai.tool.name=_OTHER,mcp.method.name=tools/call,potj.organization=leiden":     2,
		"mcp.method.name=tools/list,potj.organization=leiden":                             1,
	}, recorded.Counts(t, "potj.mcp.requests"))
}

// Every tool is measured under its own name.
func TestToolMetricsNames(t *testing.T) {
	recorded := metricstest.New(t)
	h := newTestHTTP(t)
	token := h.token(t, "", "leiden")
	body := h.post(t, modernVersion, token, "tools/list", nil).Body.String()
	// The answer is JSON, or an event stream with one message.
	var list struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.NewDecoder(strings.NewReader(body[strings.Index(body, "{"):])).Decode(&list))
	require.NotEmpty(t, list.Result.Tools)

	want := map[string]int{}
	for _, tool := range list.Result.Tools {
		h.post(t, modernVersion, token, "tools/call", map[string]any{"name": tool.Name})
		want["error.type=tool_error,gen_ai.tool.name="+tool.Name+",mcp.method.name=tools/call"] = 1
	}
	require.Equal(t, want, recorded.Counts(t, "mcp.server.operation.duration"))
}
