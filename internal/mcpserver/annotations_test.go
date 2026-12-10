package mcpserver_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/mcpserver"
	"promptsonthejob.nl/mcp/internal/mcpserver/tools"
)

// Kik-OS only offers a tool to its model without asking if it is read-only.
func TestToolsReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := mcpserver.NewMCPServer(slog.Default(), promptRepository{}, nil, webURL, nil, 0)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(auth.WithStdioScopes(ctx), serverTransport, nil)
	require.NoError(t, err)
	defer func() { _ = serverSession.Close() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer func() { _ = clientSession.Close() }()

	result, err := clientSession.ListTools(ctx, nil)
	require.NoError(t, err)
	require.NotEmpty(t, result.Tools)
	for _, tool := range result.Tools {
		require.True(t, tools.Exists(tool.Name), tool.Name)
		require.NotNil(t, tool.Annotations, tool.Name)
		require.True(t, tool.Annotations.ReadOnlyHint, tool.Name)
		require.True(t, tool.Annotations.IdempotentHint, tool.Name)
		require.NotNil(t, tool.Annotations.OpenWorldHint, tool.Name)
		require.False(t, *tool.Annotations.OpenWorldHint, tool.Name)
	}
}

// The annotations must be on the wire as JSON, not only in the Go client.
func TestHTTPToolsReadOnly(t *testing.T) {
	h := newTestHTTP(t)
	response := h.post(t, modernVersion, h.token(t, auth.ScopePromptRead, "leiden"), "tools/list", nil)
	require.Equal(t, 4, strings.Count(response.Body.String(), `"readOnlyHint":true`), response.Body.String())
}
