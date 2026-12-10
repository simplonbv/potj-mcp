package tools_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/mcpserver/tools"
	"promptsonthejob.nl/mcp/internal/model"
)

type embedder struct {
	err     error
	queries []string
}

func (e *embedder) EmbedQuery(_ context.Context, query string) ([]float32, error) {
	e.queries = append(e.queries, query)
	if e.err != nil {
		return nil, e.err
	}
	return []float32{0.5, -1}, nil
}

func TestPromptSearchEmbedding(t *testing.T) {
	word := []any{"%geheim%", 51, 0}
	for name, tc := range map[string]struct {
		query    string
		embedder *embedder
		embedded []string
		args     []any
		warning  bool
	}{
		"embedding":    {" geheim ", &embedder{}, []string{"geheim"}, []any{"%geheim%", embeddings.ModelName, "[0.5,-1]", embeddings.MaxDistance, 51, 0}, false},
		"server down":  {"geheim", &embedder{err: errors.New("down")}, []string{"geheim"}, word, true},
		"no server":    {"geheim", nil, nil, word, false},
		"empty search": {"  ", &embedder{}, nil, []any{51, 0}, false},
	} {
		t.Run(name, func(t *testing.T) {
			mock, err := pgxmock.NewPool()
			require.NoError(t, err)
			defer mock.Close()
			mock.ExpectQuery(`FROM visible`).WithArgs(tc.args...).
				WillReturnRows(mock.NewRows([]string{"id", "title", "description"}).AddRow(1, "One", "First"))

			var logged bytes.Buffer
			var e embeddings.Embedder
			if tc.embedder != nil {
				e = tc.embedder
			}
			handler := tools.NewTools(slog.New(slog.NewTextHandler(&logged, nil)), model.NewPostgresPromptRepository(mock), e, "https://www.example.com")
			ctx := auth.WithStdioOrganization(auth.WithStdioScopes(context.Background()), "leiden")
			_, output, err := handler.PromptSearch(ctx, &mcp.CallToolRequest{}, tools.PromptSearchInput{Query: tc.query})
			require.NoError(t, err)
			assert.Len(t, output.(tools.PromptSearchOutput).Prompts, 1)
			if tc.embedder != nil {
				assert.Equal(t, tc.embedded, tc.embedder.queries)
			}
			assert.Equal(t, tc.warning, logged.Len() > 0, logged.String())
			assert.NotContains(t, logged.String(), "geheim")
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
