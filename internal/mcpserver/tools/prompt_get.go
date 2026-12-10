package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/model"
)

type PromptGetInput struct {
	Id int `json:"id" jsonschema:"id of the prompt, as returned by prompt_search"`
}

type PromptGetOutput struct {
	ID           int              `json:"id" jsonschema:"id of the prompt"`
	Title        string           `json:"title" jsonschema:"title of the prompt"`
	Description  string           `json:"description" jsonschema:"what the prompt is for"`
	Organization string           `json:"organization" jsonschema:"organization the prompt is shared in; empty when shared with every organization"`
	Type         model.PromptType `json:"type" jsonschema:"user for a user prompt, system for a system prompt. Not supported yet: always user"`
	Category     string           `json:"category" jsonschema:"id of the category of the prompt, as returned by category_list"`
	Tags         []string         `json:"tags" jsonschema:"ids of the tags of the prompt, as returned by tag_list"`
	Prompt       string           `json:"prompt_text" jsonschema:"the prompt text itself"`
	Featured     bool             `json:"featured" jsonschema:"whether the prompt is featured"`
	Link         string           `json:"link" jsonschema:"URL of the prompt on the Prompts on the Job website"`
}

func (t *Tools) PromptGet(ctx context.Context, req *mcp.CallToolRequest, input PromptGetInput) (*mcp.CallToolResult, any, error) {
	if err := auth.RequireScope(ctx, req, auth.ScopePromptRead); err != nil {
		return nil, nil, err
	}
	organization, err := auth.Organization(ctx, req)
	if err != nil {
		return nil, nil, err
	}

	prompt, err := t.promptRepository.GetPromptByID(ctx, organization, input.Id)
	if errors.Is(err, model.ErrNotFound) {
		return nil, nil, errors.New("prompt not found")
	} else if err != nil {
		t.logger.ErrorContext(ctx, "can not get prompt", "organization", organization, "id", input.Id, "error", err)
		return nil, nil, errors.New("can not get prompt")
	}
	output := PromptGetOutput{
		ID:           prompt.ID,
		Title:        prompt.Title,
		Description:  prompt.Description,
		Organization: prompt.Organization,
		Type:         prompt.Type,
		Category:     prompt.Category,
		// An empty list, not null, if there are none.
		Tags:     append([]string{}, prompt.Tags...),
		Prompt:   prompt.Prompt,
		Featured: prompt.Featured,
		Link:     t.promptLink(organization, prompt.ID),
	}
	return nil, output, nil
}

var PromptGetTool = &mcp.Tool{
	Name:        "prompt_get",
	Title:       "Get a specific prompt",
	Description: "Get the full text and details of one prompt by its id.",
	Annotations: readOnly(),
}
