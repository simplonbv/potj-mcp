package auth

import (
	"context"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const ScopePromptRead = "prompt:read"

// AllScopes lists the supported OAuth scopes.
var AllScopes = []string{ScopePromptRead}

type stdioScopesKey struct{}

// WithStdioScopes grants all supported scopes to the trusted local transport.
func WithStdioScopes(ctx context.Context) context.Context {
	return context.WithValue(ctx, stdioScopesKey{}, slices.Clone(AllScopes))
}

// RequireScope checks the grants on the current request, not at session setup.
func RequireScope(ctx context.Context, req mcp.Request, scope string) error {
	var scopes []string
	if extra := req.GetExtra(); extra != nil {
		if extra.TokenInfo != nil {
			scopes = extra.TokenInfo.Scopes
		}
	} else {
		scopes, _ = ctx.Value(stdioScopesKey{}).([]string)
	}
	if !slices.Contains(scopes, scope) {
		return fmt.Errorf("insufficient scope: %s required", scope)
	}
	return nil
}
