package mcpserver

import (
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/mcpserver/tools"
	"promptsonthejob.nl/mcp/internal/model"
)

// NewMCPServer creates the server with all its tools. Without an embedder (nil)
// a search only looks at the words of a query.
func NewMCPServer(logger *slog.Logger, promptRepository model.PromptRepository, embedder embeddings.Embedder) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "promptsonthejob_mcp", Version: "v1.0.0"}, nil)
	tools := tools.NewTools(logger, promptRepository, embedder)
	tools.Register(server)
	return server

}
