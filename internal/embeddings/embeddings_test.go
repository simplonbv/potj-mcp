package embeddings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/metrics/metricstest"
)

func answer(model string, vectors ...[]float32) map[string]any {
	data := []map[string]any{}
	for i, v := range vectors {
		data = append(data, map[string]any{"index": i, "embedding": v})
	}
	return map[string]any{"model": model, "data": data}
}

// counted is what the metrics hold after one request.
func counted(errorType string) map[string]int {
	if errorType != "" {
		errorType = "error.type=" + errorType + ","
	}
	return map[string]int{errorType + "gen_ai.operation.name=embeddings,gen_ai.request.model=" + ModelName: 1}
}

func TestEmbedQuery(t *testing.T) {
	recorded := metricstest.New(t)
	vector := make([]float32, Dimensions)
	vector[0] = 0.25
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/embeddings", r.URL.Path)
		var body request
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, request{Model: ModelName, Input: []string{"query: Wat is de Woo?"}}, body)
		_ = json.NewEncoder(w).Encode(answer(ModelName, vector))
	}))
	defer server.Close()

	got, err := NewClient(server.URL+"/").EmbedQuery(context.Background(), "Wat is de Woo?")
	require.NoError(t, err)
	assert.Equal(t, vector, got)
	assert.Equal(t, counted(""), recorded.Counts(t, "gen_ai.client.operation.duration"))
}

func TestEmbedQueryUnusableAnswer(t *testing.T) {
	vector := make([]float32, Dimensions)
	for name, tc := range map[string]struct {
		status    int
		body      any
		errorType string
	}{
		"error status":     {http.StatusTooManyRequests, answer(ModelName, vector), "429"},
		"not an answer":    {http.StatusOK, "hello", "invalid_response"},
		"other model":      {http.StatusOK, answer("other/model", vector), "wrong_model"},
		"other dimensions": {http.StatusOK, answer(ModelName, vector[1:]), "invalid_response"},
		"no vector":        {http.StatusOK, answer(ModelName), "invalid_response"},
		"two vectors":      {http.StatusOK, answer(ModelName, vector, vector), "invalid_response"},
	} {
		t.Run(name, func(t *testing.T) {
			recorded := metricstest.New(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer server.Close()
			got, err := NewClient(server.URL).EmbedQuery(context.Background(), "geheim")
			assert.Nil(t, got)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "geheim")
			assert.Equal(t, counted(tc.errorType), recorded.Counts(t, "gen_ai.client.operation.duration"))
		})
	}
}

func TestEmbedQueryTimeout(t *testing.T) {
	recorded := metricstest.New(t)
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-done }))
	defer server.Close()
	defer close(done)

	client := NewClient(server.URL)
	assert.Equal(t, timeout, client.http.Timeout)
	client.http.Timeout = 20 * time.Millisecond
	_, err := client.EmbedQuery(context.Background(), "geheim")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "geheim")
	assert.Equal(t, counted("timeout"), recorded.Counts(t, "gen_ai.client.operation.duration"))
}
