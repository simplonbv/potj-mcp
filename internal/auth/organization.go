package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/lestrrat-go/jwx/v2/jwt"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OrganizationClaim is the token claim naming the user's organization (the
// Kik-OS hub slug, which is also the Keycloak organization alias).
const OrganizationClaim = "organization"

// organizationExtraKey is the TokenInfo.Extra key holding the resolved slug.
const organizationExtraKey = "organization"

// maxSlugLength keeps "org_" + slug within PostgreSQL's 63 byte identifier
// limit. A longer name would be silently truncated by PostgreSQL and could
// name another organization's schema.
const maxSlugLength = 63 - len("org_")

// validSlug follows the hub slug rules of kik_oidc.hubs.
var validSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ErrNoOrganization means a request carries no usable organization.
var ErrNoOrganization = errors.New("no usable organization")

// ValidOrganization reports whether slug is a well-formed organization slug.
func ValidOrganization(slug string) bool {
	return len(slug) <= maxSlugLength && validSlug.MatchString(slug)
}

// OrganizationFromClaim resolves the organization claim to one slug. The
// claim must be a plain string holding a valid slug.
func OrganizationFromClaim(claim any) (string, error) {
	switch v := claim.(type) {
	case nil:
		return "", fmt.Errorf("%w: claim missing", ErrNoOrganization)
	case string:
		if v == "" {
			return "", fmt.Errorf("%w: claim empty", ErrNoOrganization)
		}
		if !ValidOrganization(v) {
			return "", fmt.Errorf("%w: invalid slug", ErrNoOrganization)
		}
		return v, nil
	default:
		return "", fmt.Errorf("%w: claim is a %T, not a string", ErrNoOrganization, claim)
	}
}

// OrganizationFromToken resolves the organization claim of a parsed token.
func OrganizationFromToken(token jwt.Token) (string, error) {
	claim, _ := token.Get(OrganizationClaim)
	return OrganizationFromClaim(claim)
}

type stdioOrganizationKey struct{}

// WithStdioOrganization sets the organization for the trusted local
// transport, which has no token.
func WithStdioOrganization(ctx context.Context, slug string) context.Context {
	return context.WithValue(ctx, stdioOrganizationKey{}, slug)
}

// OrganizationFromContext returns the organization for log messages, or an
// empty string if there is none. Use Organization to decide what to show.
func OrganizationFromContext(ctx context.Context) string {
	if tokenInfo := sdkauth.TokenInfoFromContext(ctx); tokenInfo != nil {
		slug, _ := tokenInfo.Extra[organizationExtraKey].(string)
		return slug
	}
	slug, _ := ctx.Value(stdioOrganizationKey{}).(string)
	return slug
}

// Organization returns the organization of the current request: from the
// bearer token over HTTP, or from WithStdioOrganization for stdio.
func Organization(ctx context.Context, req mcp.Request) (string, error) {
	var slug string
	if extra := req.GetExtra(); extra != nil {
		if extra.TokenInfo != nil {
			slug, _ = extra.TokenInfo.Extra[organizationExtraKey].(string)
		}
	} else {
		slug, _ = ctx.Value(stdioOrganizationKey{}).(string)
	}
	if !ValidOrganization(slug) {
		return "", ErrNoOrganization
	}
	return slug, nil
}
