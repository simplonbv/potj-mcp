package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
)

type CategoryListInput struct{}

type CategoryListOutput struct {
	Categories []string `json:"categories" jsonschema:"all categories"`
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
	return nil, CategoryListOutput{Categories: append([]string{}, categories...)}, nil
}

var CategoryListTool = &mcp.Tool{
	Name:        "category_list",
	Title:       "List all categories",
	Description: "List all categories of prompts. Returns example values for now.",
}
