package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
)

type CategoryListInput struct{}

type Category struct {
	ID    string `json:"id" jsonschema:"id of the category, to use in prompt_search"`
	Title string `json:"title" jsonschema:"Dutch name of the category"`
}

type CategoryListOutput struct {
	Categories []Category `json:"categories" jsonschema:"all categories"`
}

func (t *Tools) CategoryList(ctx context.Context, req *mcp.CallToolRequest, _ CategoryListInput) (*mcp.CallToolResult, any, error) {
	if err := auth.RequireScope(ctx, req, auth.ScopePromptRead); err != nil {
		return nil, nil, err
	}
	organization, err := auth.Organization(ctx, req)
	if err != nil {
		return nil, nil, err
	}

	categories, err := t.promptRepository.ListCategories(ctx, organization)
	if err != nil {
		t.logger.ErrorContext(ctx, "can not list categories", "organization", organization, "error", err)
		return nil, nil, errors.New("can not list categories")
	}
	// An empty list, not null, if there are none.
	output := CategoryListOutput{Categories: make([]Category, 0, len(categories))}
	for _, c := range categories {
		output.Categories = append(output.Categories, Category(c))
	}
	return nil, output, nil
}

var CategoryListTool = &mcp.Tool{
	Name:        "category_list",
	Title:       "List all categories",
	Description: "List all categories of prompts.",
	Annotations: readOnly(),
}
