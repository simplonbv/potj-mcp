package auth_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
)

func TestOrganizationFromClaim(t *testing.T) {
	for _, tc := range []struct {
		name  string
		claim any
		want  string
	}{
		{"string", "leiden", "leiden"},
		{"string with hyphen", "den-haag", "den-haag"},
		{"longest", strings.Repeat("a", 59), strings.Repeat("a", 59)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := auth.OrganizationFromClaim(tc.claim)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestOrganizationFromClaimRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		claim any
	}{
		{"missing", nil},
		{"empty string", ""},
		{"list", []any{"leiden"}},
		{"typed list", []string{"leiden"}},
		{"object", map[string]any{"leiden": map[string]any{"id": "abc"}}},
		{"number", 42},
		{"upper case", "Leiden"},
		{"leading hyphen", "-leiden"},
		{"underscore", "den_haag"},
		{"quote", `leiden"; drop table x; --`},
		{"too long", strings.Repeat("a", 60)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := auth.OrganizationFromClaim(tc.claim)
			assert.ErrorIs(t, err, auth.ErrNoOrganization)
		})
	}
}
