// Package embeddings turns a search query into the vector prompts are compared
// with. It is the query half of prompts/embeddings.py in kik-prompts, which
// makes the vectors of the prompts themselves.
package embeddings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"promptsonthejob.nl/mcp/internal/metrics"
)

// These describe the embedding model. They must be the same as MODEL in
// prompts/embeddings.py (kik-prompts), and change together with it.
const (
	// ModelName is the name the server reports, and the one stored with the
	// embedding of every prompt.
	ModelName = "clips/e5-small-trm-nl"
	// Dimensions is the size of a vector.
	Dimensions = 384
	// MaxDistance is how far a prompt without the words of a query may be
	// from that query.
	MaxDistance = 0.47

	queryPrefix = "query: "
)

const (
	// Someone is waiting for the search.
	timeout         = 2 * time.Second
	maxResponseSize = 1 << 20
)

// Embedder makes the embedding of a search query.
type Embedder interface {
	EmbedQuery(ctx context.Context, query string) ([]float32, error)
}

// Client uses a Text Embeddings Inference (TEI) server.
type Client struct {
	url      string
	http     *http.Client
	duration metric.Float64Histogram
}

// NewClient returns a client for the server with the given base URL.
func NewClient(baseURL string) *Client {
	return &Client{
		url:  strings.TrimRight(baseURL, "/") + "/v1/embeddings",
		http: &http.Client{Timeout: timeout},
		duration: metrics.NewDurationHistogram(
			"gen_ai.client.operation.duration", "Duration of requests to the embedding server.",
			0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2),
	}
}

type request struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type response struct {
	Model string `json:"model"`
	Data  []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// EmbedQuery returns the vector of a search query. Its errors do not contain
// the query.
func (c *Client) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	start := time.Now()
	vector, errorType, err := c.embedQuery(ctx, query)
	attributes := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "embeddings"),
		attribute.String("gen_ai.request.model", ModelName),
	}
	if err != nil {
		attributes = append(attributes, semconv.ErrorTypeKey.String(errorType))
	}
	c.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attributes...))
	return vector, err
}

// embedQuery also returns the type of an error, for the metrics.
func (c *Client) embedQuery(ctx context.Context, query string) ([]float32, string, error) {
	body, err := json.Marshal(request{Model: ModelName, Input: []string{queryPrefix + query}})
	if err != nil {
		return nil, metrics.ErrorType(err), err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, metrics.ErrorType(err), err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, metrics.ErrorType(err), err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, strconv.Itoa(res.StatusCode), fmt.Errorf("embedding server answered %s", res.Status)
	}

	var answer response
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseSize)).Decode(&answer); err != nil {
		errorType := "invalid_response"
		// The connection can also fail halfway the answer.
		if t := metrics.ErrorType(err); t != semconv.ErrorTypeOther.Value.AsString() {
			errorType = t
		}
		return nil, errorType, fmt.Errorf("invalid answer from embedding server: %w", err)
	}
	// The server answers with the model it has, whichever was asked for.
	if answer.Model != ModelName {
		return nil, "wrong_model", fmt.Errorf("embedding server runs %q, not %q", answer.Model, ModelName)
	}
	if len(answer.Data) != 1 || len(answer.Data[0].Embedding) != Dimensions {
		return nil, "invalid_response", fmt.Errorf("expected one vector of %d dimensions from embedding server", Dimensions)
	}
	return answer.Data[0].Embedding, "", nil
}
