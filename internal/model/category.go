package model

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const settingTable = "prompts_setting"

// Category is a category of prompts, with its Dutch name as title.
type Category struct {
	ID    string
	Title string
}

func (r PostgresPromptRepository) ListCategories(ctx context.Context, _ string) ([]Category, error) {
	var stored []byte
	err := r.conn.QueryRow(withQueryName(ctx, "list_categories"), fmt.Sprintf(
		"SELECT tips->'categories' FROM %s WHERE hub = ''",
		pgx.Identifier{centralSchema, settingTable}.Sanitize())).Scan(&stored)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, &DatabaseError{err}
	}
	if stored == nil {
		return nil, nil
	}

	var rows []struct {
		Key   string            `json:"key"`
		Names map[string]string `json:"names"`
	}
	if err := json.Unmarshal(stored, &rows); err != nil {
		return nil, fmt.Errorf("invalid categories in the settings: %w", err)
	}
	categories := make([]Category, 0, len(rows))
	for _, row := range rows {
		categories = append(categories, Category{ID: row.Key, Title: cmp.Or(row.Names["nl"], row.Key)})
	}
	return categories, nil
}
