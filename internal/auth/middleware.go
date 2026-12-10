package auth

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
)

// NewTokenVerifier validates the JWT, logs the sub claim, and resolves the
// organization claim for downstream use. A token without a usable
// organization is still accepted here; Protect refuses it with 403.
func (v *Validator) NewTokenVerifier() sdkauth.TokenVerifier {
	return func(ctx context.Context, token string, req *http.Request) (*sdkauth.TokenInfo, error) {
		parsed, err := v.ValidateToken(ctx, token)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", sdkauth.ErrInvalidToken, err)
		}

		// sub claim is a traceable reference to a real user identity
		// Log the subject (not the token) on every authenticated request for auditablity
		attributes := []any{"sub", parsed.Subject(), "path", req.URL.Path}
		extra := map[string]any{}
		organization, err := OrganizationFromToken(parsed)
		if err == nil {
			extra[organizationExtraKey] = organization
			// Not in the context yet, which logging.NewHandler uses.
			attributes = append(attributes, "organization", organization)
		}
		slog.InfoContext(ctx, "authenticated request", attributes...)
		if err != nil {
			slog.WarnContext(ctx, "refusing token", "sub", parsed.Subject(), "error", err)
		}

		return &sdkauth.TokenInfo{
			UserID:     parsed.Subject(),
			Scopes:     ExtractScopes(parsed),
			Expiration: parsed.Expiration(),
			Extra:      extra,
		}, nil
	}
}

// Protect authenticates every HTTP request and requires an organization;
// tools enforce their own scopes.
func (v *Validator) Protect(resourceMetadataURL string, next http.Handler) http.Handler {
	verifier := v.NewTokenVerifier()
	sdkMiddleware := sdkauth.RequireBearerToken(verifier, &sdkauth.RequireBearerTokenOptions{
		ResourceMetadataURL: resourceMetadataURL,
	})

	return sdkMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenInfo := sdkauth.TokenInfoFromContext(r.Context())
		var organization string
		if tokenInfo != nil {
			organization, _ = tokenInfo.Extra[organizationExtraKey].(string)
		}
		if !ValidOrganization(organization) {
			http.Error(w, "token has no usable organization", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	}))
}
