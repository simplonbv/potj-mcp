package model

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const tagTable = "prompts_tag"

// Tag is a tag of prompts, with its Dutch name as title.
type Tag struct {
	ID    string
	Title string
}

func (r PostgresPromptRepository) ListTags(ctx context.Context, organization string) ([]Tag, error) {
	table, err := hubTable(organization)
	if err != nil {
		return nil, err
	}

	// A new tag may not have a Dutch name yet.
	rows, err := r.conn.Query(withQueryName(ctx, "list_tags"), visiblePrompts(table)+fmt.Sprintf(`
SELECT used.key, COALESCE(NULLIF(tag.names->>'nl', ''), upper(left(used.key, 1)) || substr(used.key, 2)) AS title
FROM (SELECT DISTINCT jsonb_array_elements_text(tags) AS key FROM visible) AS used
LEFT JOIN %s AS tag ON tag.key = used.key
ORDER BY title, used.key`, pgx.Identifier{centralSchema, tagTable}.Sanitize()))
	if err != nil {
		return nil, &DatabaseError{err}
	}
	tags, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Tag, error) {
		var t Tag
		err := row.Scan(&t.ID, &t.Title)
		return t, err
	})
	if err != nil {
		return nil, &DatabaseError{err}
	}
	return tags, nil
}
