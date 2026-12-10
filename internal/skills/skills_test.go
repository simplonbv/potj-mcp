package skills_test

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"promptsonthejob.nl/mcp/internal/skills"
)

const main = "---\nname: letter\ndescription: Write a letter\n---\n# Letter\n"

func file(data string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(data)}
}

func TestLoad(t *testing.T) {
	binary := "\x89PNG\xff\x00"
	got, err := skills.Load(fstest.MapFS{
		".gitkeep":                          file(""),
		".git/config":                       file("secret"),
		"README.md":                         file("not a skill"),
		"letter/SKILL.md":                   file(main),
		"letter/.env":                       file("secret"),
		"letter/.cache/data":                file("secret"),
		"letter/assets/logo.png":            file(binary),
		"letter/assets/raw":                 file(binary),
		"letter/my file é.TXT":              file("text"),
		"letter/nested/a/SKILL.md":          file("no frontmatter"),
		"letter/templates/form.unknowntype": file("text"),
		"other-2/SKILL.md":                  file("---\r\nname: other-2\r\ndescription: Other\r\n---\r\n"),
	})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "letter", got[0].Name)
	assert.Equal(t, "Write a letter", got[0].Description)
	assert.Equal(t, "skill://letter/SKILL.md", got[0].URI())
	assert.Equal(t, "skill://other-2/SKILL.md", got[1].URI())

	types := map[string]string{}
	for _, f := range got[0].Files {
		types[f.URI] = f.MIMEType
		assert.Equal(t, fmt.Sprintf("sha256:%x", sha256.Sum256(f.Data)), f.Digest)
		assert.Equal(t, string(f.Data) != binary, f.IsText(), f.Path)
	}
	assert.Equal(t, map[string]string{
		"skill://letter/SKILL.md":                   "text/markdown",
		"skill://letter/assets/logo.png":            "image/png",
		"skill://letter/assets/raw":                 "application/octet-stream",
		"skill://letter/my%20file%20%C3%A9.TXT":     "text/plain",
		"skill://letter/nested/a/SKILL.md":          "text/markdown",
		"skill://letter/templates/form.unknowntype": "text/plain",
	}, types)
}

func TestLoadFrontmatter(t *testing.T) {
	got, err := skills.Load(fstest.MapFS{"letter/SKILL.md": file(`---
name: letter
description: >-
  Write
  a letter
license: EUPL-1.2
metadata: {version: "1.0", date: 2026-12-11, count: 3, tags: [a, b]}
---
`)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name": "letter", "description": "Write a letter", "license": "EUPL-1.2",
		"metadata": {"version": "1.0", "date": "2026-12-11", "count": 3, "tags": ["a", "b"]}}`,
		string(got[0].Frontmatter))
}

func TestLoadNothing(t *testing.T) {
	for name, fsys := range map[string]fs.FS{
		"missing": os.DirFS(t.TempDir() + "/missing"),
		"empty":   os.DirFS(t.TempDir()),
	} {
		got, err := skills.Load(fsys)
		require.NoError(t, err, name)
		assert.Empty(t, got, name)
	}
}

func TestLoadInvalid(t *testing.T) {
	many := fstest.MapFS{"letter/SKILL.md": file(main)}
	for i := range 512 {
		many[fmt.Sprintf("letter/%d", i)] = file("")
	}
	with := func(frontmatter string) fstest.MapFS {
		return fstest.MapFS{"letter/SKILL.md": file("---\n" + frontmatter + "\n---\n")}
	}
	named := func(name string) fstest.MapFS {
		return fstest.MapFS{name + "/SKILL.md": file("---\nname: " + name + "\ndescription: x\n---\n")}
	}
	for name, tc := range map[string]struct {
		files fstest.MapFS
		want  string
	}{
		"no SKILL.md":          {fstest.MapFS{"letter/nested/SKILL.md": file(main)}, "has no SKILL.md"},
		"no frontmatter":       {fstest.MapFS{"letter/SKILL.md": file("# Letter")}, "no frontmatter"},
		"empty file":           {fstest.MapFS{"letter/SKILL.md": file("")}, "no frontmatter"},
		"unclosed frontmatter": {fstest.MapFS{"letter/SKILL.md": file("---\nname: letter\n")}, "no frontmatter"},
		"empty frontmatter":    {with(""), "not that of the directory"},
		"invalid YAML":         {with("name: ["), "invalid frontmatter"},
		"list":                 {with("- letter"), "invalid frontmatter"},
		"not JSON":             {with("name: letter\ndescription: x\nn: .nan"), "invalid frontmatter"},
		"other name":           {with("name: other\ndescription: x"), "not that of the directory"},
		"no name":              {with("description: x"), "not that of the directory"},
		"no description":       {with("name: letter"), "no description"},
		"blank description":    {with(`{name: letter, description: " "}`), "no description"},
		"long description":     {with("name: letter\ndescription: " + strings.Repeat("é", 1025)), "1024 characters"},
		"upper case":           {named("Letter"), "invalid name"},
		"underscore":           {named("a_b"), "invalid name"},
		"leading hyphen":       {named("-a"), "invalid name"},
		"trailing hyphen":      {named("a-"), "invalid name"},
		"double hyphen":        {named("a--b"), "invalid name"},
		"long name":            {named(strings.Repeat("a", 65)), "invalid name"},
		"too many files":       {many, "more than 512 files"},
		"too large": {fstest.MapFS{"letter/SKILL.md": file(main),
			"letter/x": {Data: make([]byte, 16<<20)}}, "16777216 bytes"},
		"symlink": {fstest.MapFS{"letter/SKILL.md": file(main),
			"letter/x": {Data: []byte("SKILL.md"), Mode: fs.ModeSymlink}}, "not a regular file"},
		"symlinked skill": {fstest.MapFS{"letter": {Data: []byte("other"), Mode: fs.ModeSymlink}}, "not a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := skills.Load(tc.files)
			assert.ErrorContains(t, err, tc.want)
		})
	}

	_, err := skills.Load(with("name: letter\ndescription: " + strings.Repeat("é", 1024)))
	assert.NoError(t, err)
	_, err = skills.Load(named(strings.Repeat("a", 64)))
	assert.NoError(t, err)
}

// The skills in this repository must be valid: the server does not start with
// an invalid one.
func TestOurSkills(t *testing.T) {
	const dir = "../../skills"
	require.DirExists(t, dir)
	_, err := skills.Load(os.DirFS(dir))
	require.NoError(t, err)
}
