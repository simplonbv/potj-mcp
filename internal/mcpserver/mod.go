package mcpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/mcpserver/tools"
	"promptsonthejob.nl/mcp/internal/model"
	"promptsonthejob.nl/mcp/internal/skills"
)

// NewMCPServer creates the server with all its tools. Without an embedder (nil)
// a search only looks at the words of a query. webURL is the base URL of the
// web platform, for links to prompts. Clients can cache the skills in catalog for
// skillsTTL.
func NewMCPServer(logger *slog.Logger, promptRepository model.PromptRepository, embedder embeddings.Embedder, webURL string, catalog []*skills.Skill, skillsTTL time.Duration) *mcp.Server {
	capabilities := &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}
	if len(catalog) > 0 {
		capabilities.Resources = &mcp.ResourceCapabilities{}
		capabilities.AddExtension(skillsExtension, nil)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "promptsonthejob_mcp", Version: "v1.0.0"}, &mcp.ServerOptions{
		// The tools and skills never change. Without listChanged clients do not keep a
		// subscriptions/listen stream open, which would delay a shutdown.
		Capabilities: capabilities,
		SetCacheable: func(_ context.Context, req mcp.Request, c *mcp.Cacheable) {
			// The SDK makes this list itself. All its resources are skills.
			if _, ok := req.(*mcp.ListResourcesRequest); ok {
				*c = skillsCacheable(skillsTTL)
			}
		},
	})
	tools := tools.NewTools(logger, promptRepository, embedder, webURL)
	tools.Register(server)
	if len(catalog) > 0 {
		registerSkills(server, catalog, skillsTTL)
	}
	server.AddReceivingMiddleware(metricsMiddleware(catalog), loggingMiddleware(logger), skillScopeMiddleware())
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
