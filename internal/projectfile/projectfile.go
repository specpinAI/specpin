// Package projectfile reads and writes specpin.yaml, the one committed file
// that ties a repo to its specpin project.
//
// It holds IDs only: no rules, no roles, no secrets. connect writes it;
// nothing edits it afterwards.
package projectfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"specpin.dev/specpin/internal/atomicfile"
)

// Name is the file's name at the repo root.
const Name = "specpin.yaml"

// Version is the only file version this binary understands.
const Version = 1

// ErrNotConnected means there is no specpin.yaml at the repo root.
var ErrNotConnected = errors.New("this repo isn't connected. Run specpin connect")

// File is specpin.yaml.
type File struct {
	Version      int    `yaml:"version"`
	Project      string `yaml:"project"`
	ProjectName  string `yaml:"project_name,omitempty"` // display only
	Repo         string `yaml:"repo"`
	GitHubRepoID int64  `yaml:"github_repo_id,omitempty"`
}

var known = map[string]bool{"version": true, "project": true, "project_name": true, "repo": true, "github_repo_id": true}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ParseError points at the line that is wrong.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s line %d: %s", Name, e.Line, e.Msg)
	}
	return fmt.Sprintf("%s: %s", Name, e.Msg)
}

// Parse reads the file's bytes. Unknown keys are returned as warnings, not
// errors, so an older binary can read a newer file's extra keys; a higher
// version: is refused.
func Parse(b []byte) (*File, []string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, nil, broken(err)
	}
	if len(doc.Content) == 0 {
		return nil, nil, &ParseError{Msg: "the file is empty. Run specpin connect --force"}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, nil, &ParseError{Line: root.Line, Msg: "expected keys like project: and repo:"}
	}
	var warnings []string
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i]
		if !known[k.Value] {
			warnings = append(warnings, fmt.Sprintf("%s line %d: unknown key %q (ignored)", Name, k.Line, k.Value))
		}
	}
	var f File
	if err := root.Decode(&f); err != nil {
		return nil, warnings, broken(err)
	}
	line := func(key string) int {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == key {
				return root.Content[i].Line
			}
		}
		return 0
	}
	switch {
	case f.Version == 0:
		return nil, warnings, &ParseError{Msg: "missing version: 1. Run specpin connect --force"}
	case f.Version > Version:
		return nil, warnings, &ParseError{Line: line("version"), Msg: fmt.Sprintf("is version %d; update specpin", f.Version)}
	case f.Version < 0:
		return nil, warnings, &ParseError{Line: line("version"), Msg: "version must be 1"}
	case !uuidRE.MatchString(f.Project):
		return nil, warnings, &ParseError{Line: line("project"), Msg: "project must be the project's ID. Run specpin connect --force"}
	case !uuidRE.MatchString(f.Repo):
		return nil, warnings, &ParseError{Line: line("repo"), Msg: "repo must be the repo's ID. Run specpin connect --force"}
	case f.GitHubRepoID < 0:
		return nil, warnings, &ParseError{Line: line("github_repo_id"), Msg: "github_repo_id must be a positive number"}
	}
	f.Project, f.Repo = strings.ToLower(f.Project), strings.ToLower(f.Repo)
	return &f, warnings, nil
}

var yamlLine = regexp.MustCompile(`^(?:yaml: )?(?:unmarshal errors:\s*)?line (\d+): `)

// broken turns the YAML library's error into one that names the line and says
// what to do. Its first line is enough: fixing one often fixes the rest.
func broken(err error) error {
	msg := err.Error()
	pe := &ParseError{}
	if m := yamlLine.FindStringSubmatch(msg); m != nil {
		pe.Line, _ = strconv.Atoi(m[1])
		msg = msg[len(m[0]):]
	}
	msg, _, _ = strings.Cut(strings.TrimPrefix(msg, "yaml: "), "\n")
	pe.Msg = msg + ". Fix it, or run specpin connect --force"
	return pe
}

// Read loads specpin.yaml from the repo root.
func Read(root string) (*File, []string, error) {
	b, err := os.ReadFile(filepath.Join(root, Name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, ErrNotConnected
	}
	if err != nil {
		return nil, nil, err
	}
	return Parse(b)
}

const header = "# specpin.yaml: ties this repo to its specpin project. Commit this file.\n" +
	"# Written by `specpin connect`. Holds no rules and no secrets.\n"

// Marshal renders the file with its comment header, in a fixed key order.
func Marshal(f File) ([]byte, error) {
	f.Version = Version
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Write saves specpin.yaml in one step, so a crash never leaves half a file.
func Write(root string, f File) error {
	b, err := Marshal(f)
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(root, Name), b, 0o644)
}
