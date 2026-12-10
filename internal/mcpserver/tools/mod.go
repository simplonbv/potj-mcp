package tools

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/model"
)

type Tools struct {
	logger           *slog.Logger
	promptRepository model.PromptRepository
	// embedder is nil if there is no embedding server.
	embedder embeddings.Embedder
	// webURL is the base URL of the web platform, without a trailing slash.
	webURL string
}

// NewTools creates the tools. webURL is the base URL of the web platform, used
// for links to prompts.
func NewTools(logger *slog.Logger, promptRepository model.PromptRepository, embedder embeddings.Embedder, webURL string) *Tools {
	return &Tools{
		logger,
		promptRepository,
		embedder,
		strings.TrimSuffix(webURL, "/"),
	}
}

// promptLink returns the URL of a prompt on the web platform, in the hub of the
// organization. The slug and id need no escaping: auth only accepts slugs
// matching ^[a-z0-9][a-z0-9-]*$.
func (t *Tools) promptLink(organization string, id int) string {
	return fmt.Sprintf("%s/%s/apps/prompts/prompt/%d/", t.webURL, organization, id)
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
