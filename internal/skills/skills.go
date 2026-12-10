// Package skills loads Agent Skills (https://agentskills.io/specification)
// from files.
package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// MainFile is the file every skill must have.
const MainFile = "SKILL.md"

const (
	maxNameLength        = 64
	maxDescriptionLength = 1024
	// What clients must be able to handle, according to the MCP extension.
	maxFiles = 512
	maxSize  = 16 << 20
)

var validName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// A Skill is a directory with a MainFile and any other files.
type Skill struct {
	Name        string
	Description string
	// Frontmatter is all frontmatter of the MainFile, as a JSON object.
	Frontmatter json.RawMessage
	// Files are all files of the skill, including the MainFile.
	Files []File
}

// URI returns the URI of the skill, which is that of its MainFile.
func (s *Skill) URI() string {
	return fileURI(s.Name, MainFile)
}

// A File is one file of a skill.
type File struct {
	// Path is relative to the directory of the skill.
	Path     string
	URI      string
	MIMEType string
	// Digest is "sha256:" and the hexadecimal hash of Data.
	Digest string
	Data   []byte
}

// IsText reports whether the file can be sent as text without changing it.
func (f *File) IsText() bool {
	return utf8.Valid(f.Data)
}

// Load reads all skills: every directory in fsys is one. It skips files and
// directories with a name that starts with a dot, and returns an error if any
// skill is invalid. If fsys itself does not exist there are no skills.
func Load(fsys fs.FS) ([]*Skill, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var skills []*Skill
	for _, entry := range entries {
		name := entry.Name()
		if isHidden(name) || entry.Type().IsRegular() {
			continue
		}
		if !entry.IsDir() {
			return nil, fmt.Errorf("skill %s: not a directory", name)
		}
		skill, err := loadSkill(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", name, err)
		}
		skills = append(skills, skill)
	}
	return skills, nil
}

func loadSkill(fsys fs.FS, name string) (*Skill, error) {
	if len(name) > maxNameLength || !validName.MatchString(name) {
		return nil, errors.New("invalid name")
	}
	skill := &Skill{Name: name}
	var size int
	hasMain := false
	err := fs.WalkDir(fsys, name, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if isHidden(entry.Name()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		size += len(data)
		if len(skill.Files) >= maxFiles || size > maxSize {
			return fmt.Errorf("more than %d files or %d bytes", maxFiles, maxSize)
		}
		file := newFile(name, strings.TrimPrefix(p, name+"/"), data)
		skill.Files = append(skill.Files, file)
		if file.Path == MainFile {
			hasMain = true
			if err := skill.parseMain(data); err != nil {
				return fmt.Errorf("%s: %w", MainFile, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !hasMain {
		return nil, fmt.Errorf("has no %s", MainFile)
	}
	return skill, nil
}

func isHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

func fileURI(skill, file string) string {
	return (&url.URL{Scheme: "skill", Host: skill, Path: "/" + file}).String()
}

func newFile(skill, name string, data []byte) File {
	file := File{
		Path:   name,
		URI:    fileURI(skill, name),
		Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data)),
		Data:   data,
	}
	file.MIMEType = mimeType(&file)
	return file
}

func mimeType(file *File) string {
	extension := path.Ext(file.Path)
	// Not a type Go always knows.
	if strings.EqualFold(extension, ".md") {
		return "text/markdown"
	}
	if mediaType, _, err := mime.ParseMediaType(mime.TypeByExtension(extension)); err == nil {
		return mediaType
	}
	if file.IsText() {
		return "text/plain"
	}
	return "application/octet-stream"
}

// parseMain sets the details of the skill from the contents of its MainFile.
func (s *Skill) parseMain(data []byte) error {
	source, err := frontmatter(data)
	if err != nil {
		return err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(source, &document); err != nil {
		return fmt.Errorf("invalid frontmatter: %w", err)
	}
	keepTimestamps(&document)
	var fields map[string]any
	if err := document.Decode(&fields); err != nil {
		return fmt.Errorf("invalid frontmatter: %w", err)
	}
	if s.Frontmatter, err = json.Marshal(fields); err != nil {
		return fmt.Errorf("invalid frontmatter: %w", err)
	}

	if name, _ := fields["name"].(string); name != s.Name {
		return fmt.Errorf("name %q is not that of the directory", name)
	}
	s.Description, _ = fields["description"].(string)
	if strings.TrimSpace(s.Description) == "" {
		return errors.New("has no description")
	}
	if utf8.RuneCountInString(s.Description) > maxDescriptionLength {
		return fmt.Errorf("description has more than %d characters", maxDescriptionLength)
	}
	return nil
}

// frontmatter returns the YAML between the first two lines with only "---".
func frontmatter(data []byte) ([]byte, error) {
	var source []byte
	first := true
	for line := range bytes.Lines(data) {
		isMarker := string(bytes.TrimRight(line, " \t\r\n")) == "---"
		switch {
		case first && !isMarker:
			return nil, errors.New("has no frontmatter")
		case first:
			first = false
		case isMarker:
			return source, nil
		default:
			source = append(source, line...)
		}
	}
	return nil, errors.New("has no frontmatter")
}

// keepTimestamps makes dates decode as the text in the file. JSON has no dates,
// and the frontmatter must not differ from what the author wrote.
func keepTimestamps(node *yaml.Node) {
	if node.ShortTag() == "!!timestamp" {
		node.Tag = "!!str"
	}
	for _, child := range node.Content {
		keepTimestamps(child)
	}
}
