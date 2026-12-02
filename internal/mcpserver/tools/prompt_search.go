package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/model"
)

type PromptSearchInput struct {
	Query      string   `json:"query" jsonschema:"search query for prompts; every word must appear in the title, description or text"`
	Categories []string `json:"categories,omitempty" jsonschema:"only include prompts in one of these categories"`
	Tags       []string `json:"tags,omitempty" jsonschema:"only include prompts with at least one of these tags"`
	Featured   bool     `json:"featured,omitempty" jsonschema:"only include featured prompts"`
	Offset     *int     `json:"offset,omitempty" jsonschema:"offset when batching results"`
	BatchSize  *int     `json:"batch_size,omitempty" jsonschema:"maximum number of results to return (default 50, at most 500)"`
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

	criteria := []model.PromptFilter{
		model.WithCategories(input.Categories...),
		model.WithTags(input.Tags...),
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
	prompts, nextOffset, more, err := t.promptRepository.SearchPrompts(ctx, organization, input.Query, criteria...)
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
	Description: "Search for prompts that help to accomplish a common task.",
}
