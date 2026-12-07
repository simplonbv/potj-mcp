package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The same cases as test_words in kik-prompts (tests/test_search.py).
func TestSearchWords(t *testing.T) {
	for query, want := range map[string][]string{
		"Wat is de Woo?":         {"Woo"},
		"een brief, HET bezwaar": {"brief", "bezwaar"},
		"brief brief":            {"brief"},
		"de-escalatie":           {"de-escalatie"},
		"de het een ?":           nil,
		"„Woo”…":                 {"Woo"},
	} {
		assert.Equal(t, want, searchWords(query), query)
	}
}

func TestSearchWordsMaximum(t *testing.T) {
	var query strings.Builder
	for i := range 30 {
		fmt.Fprintf(&query, "de woord%d ", i)
	}
	words := searchWords(query.String())
	assert.Len(t, words, 20)
	assert.Equal(t, "woord19", words[19])
}
