package model

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type PromptEntry struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type Prompt struct {
	PromptEntry
	Organization string `json:"organization"`
	Category     string `json:"category"`
	Prompt       string `json:"prompt_text"`
	Featured     bool   `json:"featured"`
}

type promptQueryFilter struct {
	query  string
	limit  int
	offset int
}

type PromptFilter func(*promptQueryFilter)

// WithLimit adds a search filter that limits the number of returned results.
func WithLimit(v int) PromptFilter {
	return func(f *promptQueryFilter) {
		f.limit = min(v, 500)
	}
}

func WithOffset(v int) PromptFilter {
	return func(f *promptQueryFilter) {
		f.offset = v
	}
}

type PromptRepository interface {
	// Search for prompts, filtered by optional criteria
	//
	// Returns a tuple of:
	//  - the list of prompts
	//  - the offset of the next search batch (if any)
	//  - a flag indicating if there are more results
	//  - an error value
	SearchPrompts(context.Context, string, ...PromptFilter) ([]PromptEntry, int, bool, error)
	GetPromptByID(context.Context, int) (*Prompt, error)
}

type PostgresPromptRepository struct {
	conn Connection
}

func NewPostgresPromptRepository(conn Connection) PromptRepository {
	return PostgresPromptRepository{conn}
}

func (r PostgresPromptRepository) SearchPrompts(ctx context.Context, q string, args ...PromptFilter) ([]PromptEntry, int, bool, error) {
	flt := promptQueryFilter{query: q, limit: 50}
	for _, o := range args {
		o(&flt)
	}
	return nil, 0, false, nil
}

func (r PostgresPromptRepository) GetPromptByID(ctx context.Context, id int) (*Prompt, error) {
	prompt := &Prompt{ID: id}
	err := r.conn.QueryRow(ctx, `
		SELECT title
		FROM prompt_prompts
		WHERE id=$1
		`, id).Scan(&prompt.Title)
	if err == pgx.ErrNoRows {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, &DatabaseError{err}
	}

	return prompt, nil
}
