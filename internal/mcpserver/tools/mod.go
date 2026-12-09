package tools

import (
	"log/slog"
	"slices"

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

// Exists reports whether Register adds a tool with the given name.
func Exists(name string) bool {
	return slices.Contains([]string{
		PromptSearchTool.Name,
		PromptGetTool.Name,
		CategoryListTool.Name,
		TagListTool.Name,
	}, name)
}

// Register adds all tools to the server. Keep Exists in step with it.
func (t *Tools) Register(server *mcp.Server) {
	mcp.AddTool(server, PromptSearchTool, t.PromptSearch)
	mcp.AddTool(server, PromptGetTool, t.PromptGet)
	mcp.AddTool(server, CategoryListTool, t.CategoryList)
	mcp.AddTool(server, TagListTool, t.TagList)
}

// readOnly is the annotation of a tool that only reads prompts. Kik-OS only
// offers a tool to its model without asking if it is read-only.
func readOnly() *mcp.ToolAnnotations {
	closed := false
	return &mcp.ToolAnnotations{
		ReadOnlyHint:   true,
		IdempotentHint: true,
		OpenWorldHint:  &closed,
	}
}
