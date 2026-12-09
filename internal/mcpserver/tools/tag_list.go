package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
)

type TagListInput struct{}

type Tag struct {
	ID    string `json:"id" jsonschema:"id of the tag, to use in prompt_search"`
	Title string `json:"title" jsonschema:"Dutch name of the tag"`
}

type TagListOutput struct {
	Tags []Tag `json:"tags" jsonschema:"all tags"`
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
	output := TagListOutput{Tags: make([]Tag, 0, len(tags))}
	for _, tag := range tags {
		output.Tags = append(output.Tags, Tag(tag))
	}
	return nil, output, nil
}

var TagListTool = &mcp.Tool{
	Name:        "tag_list",
	Title:       "List all tags",
	Description: "List all tags of prompts.",
	Annotations: readOnly(),
}
