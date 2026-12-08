package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const maxMetadataSize = 1 << 20

// DiscoverJWKSURL returns the URL of the signing keys of an OpenID Connect
// issuer, from the metadata the issuer publishes.
func DiscoverJWKSURL(ctx context.Context, issuer string) (string, error) {
	url := issuer + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", url, res.Status)
	}

	var metadata struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxMetadataSize)).Decode(&metadata); err != nil {
		return "", fmt.Errorf("invalid issuer metadata: %w", err)
	}
	if metadata.JWKSURI == "" {
		return "", errors.New("issuer metadata has no jwks_uri")
	}
	return metadata.JWKSURI, nil
}
