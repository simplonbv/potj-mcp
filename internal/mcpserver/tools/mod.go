package tools

import (
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/model"
)

type Tools struct {
	logger           *slog.Logger
	promptRepository model.PromptRepository
	// embedder is nil if there is no embedding server.
	embedder embeddings.Embedder
}

func NewTools(logger *slog.Logger, promptRepository model.PromptRepository, embedder embeddings.Embedder) *Tools {
	return &Tools{
		logger,
		promptRepository,
		embedder,
	}
}

func (t *Tools) Register(server *mcp.Server) {
	mcp.AddTool(server, PromptSearchTool, t.PromptSearch)
	mcp.AddTool(server, PromptGetTool, t.PromptGet)
	mcp.AddTool(server, CategoryListTool, t.CategoryList)
	mcp.AddTool(server, TagListTool, t.TagList)
}
