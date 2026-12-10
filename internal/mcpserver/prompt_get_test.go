package mcpserver_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/mcpserver"
)

// The link points to the prompt's page in the hub of the organization.
func TestPromptGetLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := mcpserver.NewMCPServer(slog.Default(), promptRepository{}, nil, webURL, nil, 0)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverCtx := auth.WithStdioOrganization(auth.WithStdioScopes(ctx), "den-haag")
	serverSession, err := server.Connect(serverCtx, serverTransport, nil)
	require.NoError(t, err)
	defer func() { _ = serverSession.Close() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer func() { _ = clientSession.Close() }()

	result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: "prompt_get", Arguments: map[string]any{"id": 42}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	output, ok := result.StructuredContent.(map[string]any)
	require.True(t, ok)
	require.Equal(t, "https://www.example.com/den-haag/apps/prompts/prompt/42/", output["link"])
}
