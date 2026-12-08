package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
)

func TestDiscoverJWKSURL(t *testing.T) {
	const keys = "https://issuer.example/keys"
	for name, tc := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"found":        {http.StatusOK, `{"issuer": "x", "jwks_uri": "` + keys + `"}`, keys},
		"no jwks_uri":  {http.StatusOK, `{"issuer": "x"}`, ""},
		"invalid JSON": {http.StatusOK, `<html>`, ""},
		"error status": {http.StatusNotFound, `{"jwks_uri": "` + keys + `"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/realms/potj/.well-known/openid-configuration", r.URL.Path)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer issuer.Close()

			got, err := auth.DiscoverJWKSURL(t.Context(), issuer.URL+"/realms/potj")
			if tc.want == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
