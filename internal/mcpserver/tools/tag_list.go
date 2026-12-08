package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
)

type TagListInput struct{}

type TagListOutput struct {
	Tags []string `json:"tags" jsonschema:"all tags"`
}

func (t *Tools) TagList(ctx context.Context, req *mcp.CallToolRequest, _ TagListInput) (*mcp.CallToolResult, any, error) {
	if err := auth.RequireScope(ctx, req, auth.ScopePromptRead); err != nil {
		return nil, nil, err
	}
	organization, err := auth.Organization(ctx, req)
	if err != nil {
		return nil, nil, err
	}

	tags, err := t.promptRepository.ListTags(ctx, organization)
	if err != nil {
		t.logger.ErrorContext(ctx, "can not list tags", "organization", organization, "error", err)
		return nil, nil, errors.New("can not list tags")
	}
	// An empty list, not null, if there are none.
	return nil, TagListOutput{Tags: append([]string{}, tags...)}, nil
}

var TagListTool = &mcp.Tool{
	Name:        "tag_list",
	Title:       "List all tags",
	Description: "List all tags of prompts. Returns example values for now.",
}
