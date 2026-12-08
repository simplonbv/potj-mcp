package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/model"
)

type PromptSearchInput struct {
	Query     string   `json:"query" jsonschema:"what to find prompts for, preferably in Dutch: a short description of the task, or words from the prompt such as a name or acronym. Leave empty to list all prompts"`
	Category  string   `json:"category,omitempty" jsonschema:"category to search in, as returned by category_list. Not supported yet: it does not filter the results"`
	Tags      []string `json:"tags,omitempty" jsonschema:"tags to search for, as returned by tag_list. Not supported yet: they do not filter the results"`
	Featured  bool     `json:"featured,omitempty" jsonschema:"only include featured prompts"`
	Offset    *int     `json:"offset,omitempty" jsonschema:"offset when batching results"`
	BatchSize *int     `json:"batch_size,omitempty" jsonschema:"maximum number of results to return (default 50, at most 500)"`
}

type Prompt struct {
	ID          int    `json:"id"`
	Title       string `json:"title" jsonschema:"title of the prompt"`
	Description string `json:"description" jsonschema:"description of the prompt"`
}

type PromptSearchOutput struct {
	Prompts    []Prompt `json:"prompts" jsonschema:"prompts found"`
	HasMore    bool     `json:"has_more" jsonschema:"more prompts are available"`
	NextOffset int      `json:"next_offset,omitempty" jsonschema:"offset to use when retrieving next batch of prompts"`
}

func (t *Tools) PromptSearch(ctx context.Context, req *mcp.CallToolRequest, input PromptSearchInput) (*mcp.CallToolResult, any, error) {
	if err := auth.RequireScope(ctx, req, auth.ScopePromptRead); err != nil {
		return nil, nil, err
	}
	organization, err := auth.Organization(ctx, req)
	if err != nil {
		return nil, nil, err
	}

	var criteria []model.PromptFilter
	if input.Category != "" {
		criteria = append(criteria, model.WithCategory(input.Category))
	}
	if len(input.Tags) > 0 {
		criteria = append(criteria, model.WithTags(input.Tags...))
	}
	if input.Featured {
		criteria = append(criteria, model.WithFeatured())
	}
	if input.Offset != nil {
		criteria = append(criteria, model.WithOffset(*input.Offset))
	}
	if input.BatchSize != nil {
		criteria = append(criteria, model.WithLimit(*input.BatchSize))
	}
	// The same trimmed query as kik-prompts embeds.
	query := strings.TrimSpace(input.Query)
	if query != "" && t.embedder != nil {
		embedding, err := t.embedder.EmbedQuery(ctx, query)
		if err != nil {
			t.logger.WarnContext(ctx, "no embedding for a search, only using its words", "error", err)
		} else {
			criteria = append(criteria, model.WithEmbedding(embedding))
		}
	}
	prompts, nextOffset, more, err := t.promptRepository.SearchPrompts(ctx, organization, query, criteria...)
	if err != nil {
		t.logger.ErrorContext(ctx, "can not search prompts", "organization", organization, "error", err)
		return nil, nil, errors.New("can not search prompts")
	}

	outPrompts := make([]Prompt, 0, len(prompts))
	for _, p := range prompts {
		outPrompts = append(outPrompts, Prompt{
			ID:          p.ID,
			Title:       p.Title,
			Description: p.Description,
		})
	}
	output := PromptSearchOutput{
		Prompts:    outPrompts,
		HasMore:    more,
		NextOffset: nextOffset,
	}
	return nil, output, nil
}

var PromptSearchTool = &mcp.Tool{
	Name:        "prompt_search",
	Title:       "Search for prompts",
	Description: "Search for prompts that help to accomplish a common task. Finds prompts that contain the words of the query or have a similar meaning, most relevant first.",
}
