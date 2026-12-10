package mcpserver

import (
	"log/slog"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/mcpserver/tools"
	"promptsonthejob.nl/mcp/internal/model"
)

// NewMCPServer creates the server with all its tools. Without an embedder (nil)
// a search only looks at the words of a query. webURL is the base URL of the
// web platform, for links to prompts.
func NewMCPServer(logger *slog.Logger, promptRepository model.PromptRepository, embedder embeddings.Embedder, webURL string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "promptsonthejob_mcp", Version: "v1.0.0"}, &mcp.ServerOptions{
		// The tools never change. Without listChanged clients do not keep a
		// subscriptions/listen stream open, which would delay a shutdown.
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	tools := tools.NewTools(logger, promptRepository, embedder, webURL)
	tools.Register(server)
	server.AddReceivingMiddleware(metricsMiddleware(), loggingMiddleware(logger))
	return server
}

// NewHTTPHandler serves the Streamable HTTP transport. It is stateless: the SDK
// only accepts protocol version 2026-07-28 that way. Older versions work too,
// but the server can not send requests to their clients.
func NewHTTPHandler(server *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		PropagateRequestCancellation: true,
	})
}
