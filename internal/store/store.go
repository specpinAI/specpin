// Package store owns the .specpin/ folder: imported sources, docs, their
// versions and their tagged requirements.
//
// Layout:
//
//	.specpin/
//	  config.json
//	  sources/<sha256>.md        imported text, exactly as it came in, never edited
//	  docs/<slug>/doc.json       the doc and its version history
//	  docs/<slug>/v<N>.json      requirements tagged in version N
//	  links/<module>.yaml        a connected repo's approved links (internal/linkfile)
//
// Nothing here is committed to the repo, except links/. Versions come from this folder,
// not from git; each approved version records the commit the code was at,
// so any commit can later be matched to the doc version that was its baseline.
package store

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"specpin.dev/specpin/internal/atomicfile"
)

const DirName = ".specpin"

// ErrNoStore means no .specpin folder was found from the given directory up.
var ErrNoStore = errors.New("no .specpin folder here or above; run `specpin init` first")

// ErrNoDoc means the doc does not exist yet.
var ErrNoDoc = errors.New("no such doc")

type AgentConfig struct {
	// Name is shown to people ("claude", "codex").
	Name string `json:"name"`
	// Command is run with the prompt on stdin; the reply is read from stdout.
	Command []string `json:"command"`
}

type Config struct {
	Version int         `json:"version"`
	RepoID  string      `json:"repo_id"`
	Agent   AgentConfig `json:"agent"`
}

type Status string

const (
	Imported Status = "imported" // text stored, no requirements yet
	Tagged   Status = "tagged"   // requirements proposed, waiting for a person
	Approved Status = "approved" // a person accepted it; it is a baseline
)

type Version struct {
	N              int        `json:"v"`
	Source         string     `json:"source"` // sha256 of the imported text
	ImportedAt     time.Time  `json:"imported_at"`
	Status         Status     `json:"status"`
	TaggedAt       *time.Time `json:"tagged_at,omitempty"`
	TaggedBy       string     `json:"tagged_by,omitempty"`
	ApprovedAt     *time.Time `json:"approved_at,omitempty"`
	ApprovedBy     string     `json:"approved_by,omitempty"`
	BaselineCommit string     `json:"baseline_commit,omitempty"`
	Dirty          bool       `json:"dirty,omitempty"` // approved with uncommitted changes
	// RulesVersion is the project's rules version this was pulled at. 0 for
	// a doc imported here.
	RulesVersion int64 `json:"rules_version,omitempty"`
}

type Doc struct {
	Slug     string        `json:"slug"`
	Title    string        `json:"title"`
	Kind     string        `json:"kind"`
	Origin   string        `json:"origin"`           // where the latest import came from
	Parent   string        `json:"parent,omitempty"` // another doc's slug, for the future doc map
	Versions []Version     `json:"versions"`
	LinkSets []LinkSetMeta `json:"linksets,omitempty"`
	// Repo is the ID of the repo these rules were pulled for. Only the
	// PulledDoc has one.
	Repo string `json:"repo,omitempty"`
	// LinksMoved says that links kept here before the committed link files
	// existed were moved into them. It happens once.
	LinksMoved bool `json:"links_moved,omitempty"`
}

// LatestLinkSet returns the newest link set, or nil.
func (d *Doc) LatestLinkSet() *LinkSetMeta {
	if len(d.LinkSets) == 0 {
		return nil
	}
	return &d.LinkSets[len(d.LinkSets)-1]
}

// ApprovedLinkSet returns the newest approved link set, or nil.
func (d *Doc) ApprovedLinkSet() *LinkSetMeta {
	for i := len(d.LinkSets) - 1; i >= 0; i-- {
		if d.LinkSets[i].Status == LinkApproved {
			return &d.LinkSets[i]
		}
	}
	return nil
}

// Latest returns the newest version, or nil.
func (d *Doc) Latest() *Version {
	if len(d.Versions) == 0 {
		return nil
	}
	return &d.Versions[len(d.Versions)-1]
}

// Baseline returns the newest approved version, or nil.
func (d *Doc) Baseline() *Version {
	for i := len(d.Versions) - 1; i >= 0; i-- {
		if d.Versions[i].Status == Approved {
			return &d.Versions[i]
		}
	}
	return nil
}

// Version returns version n, or nil if the doc has no such version.
func (d *Doc) Version(n int) *Version {
	for i := range d.Versions {
		if d.Versions[i].N == n {
			return &d.Versions[i]
		}
	}
	return nil
}

// Requirement is one checkable statement taken from a doc.
type Requirement struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Quote   string `json:"quote"`
	Section string `json:"section,omitempty"`
	// Module, RuleVersion and TextHash are set on a pulled rule only. An
	// empty Module there means the rule is project-wide.
	Module      string `json:"module,omitempty"`
	RuleVersion int    `json:"rule_version,omitempty"`
	TextHash    string `json:"text_hash,omitempty"`
}

type Store struct {
	Root string // the folder that holds .specpin (the repo root)
	Dir  string // the .specpin folder itself
}

// Init creates .specpin under root. It is safe to run twice.
func Init(root string, agent AgentConfig) (*Store, bool, error) {
	s := &Store{Root: root, Dir: filepath.Join(root, DirName)}
	if _, err := os.Stat(filepath.Join(s.Dir, "config.json")); err == nil {
		return s, false, nil
	}
	for _, d := range []string{"sources", "docs"} {
		if err := os.MkdirAll(filepath.Join(s.Dir, d), 0o755); err != nil {
			return nil, false, err
		}
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return nil, false, err
	}
	cfg := Config{Version: 1, RepoID: hex.EncodeToString(id), Agent: agent}
	if err := writeJSON(filepath.Join(s.Dir, "config.json"), cfg); err != nil {
		return nil, false, err
	}
	return s, true, nil
}

// Open finds .specpin in dir or the nearest folder above it.
func Open(dir string) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		p := filepath.Join(dir, DirName)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return &Store{Root: dir, Dir: p}, nil
		}
		if isConnected(dir) {
			return nil, ErrNoRules
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, ErrNoStore
		}
		dir = parent
	}
}

func (s *Store) Config() (Config, error) {
	var c Config
	err := readJSON(filepath.Join(s.Dir, "config.json"), &c)
	if errors.Is(err, os.ErrNotExist) {
		return c, errors.New("no agent is set up here yet; run `specpin init` first")
	}
	return c, err
}

// PutSource stores text by its hash and returns the hash.
func (s *Store) PutSource(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	p := filepath.Join(s.Dir, "sources", h+".md")
	if _, err := os.Stat(p); err == nil {
		return h, nil
	}
	return h, writeFile(p, data)
}

func (s *Store) Source(hash string) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.Dir, "sources", hash+".md"))
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// notionIDRe matches a trailing 32-character hex Notion page ID, with an
// optional single space or dash before it, so re-exporting a page under a
// new ID still slugifies to the same name.
var notionIDRe = regexp.MustCompile(`(?i)[ -]?[0-9a-f]{32}$`)

// Slugify turns a title or file name into a doc slug.
func Slugify(s string) string {
	s = strings.TrimSuffix(s, filepath.Ext(s))
	s = notionIDRe.ReplaceAllString(s, "")
	s = strings.ToLower(s)
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if len(out) > 63 {
		out = strings.TrimSuffix(out[:63], "-")
	}
	return out
}

func (s *Store) docDir(slug string) string { return filepath.Join(s.Dir, "docs", slug) }

func (s *Store) Doc(slug string) (*Doc, error) {
	if !slugRe.MatchString(slug) {
		return nil, fmt.Errorf("%q is not a valid doc name: use lower-case letters, digits and dashes", slug)
	}
	var d Doc
	if err := readJSON(filepath.Join(s.docDir(slug), "doc.json"), &d); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %q (`specpin docs` lists them)", ErrNoDoc, slug)
		}
		return nil, err
	}
	return &d, nil
}

func (s *Store) SaveDoc(d *Doc) error {
	return writeJSON(filepath.Join(s.docDir(d.Slug), "doc.json"), d)
}

// Docs lists the docs in use, sorted by slug: the pulled rules in a connected
// repo, and the imported docs in any other.
func (s *Store) Docs() ([]*Doc, error) {
	connected := s.Connected()
	return s.docs(func(slug string) bool { return (slug == PulledDoc) == connected })
}

func (s *Store) docs(want func(slug string) bool) ([]*Doc, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "docs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // pull makes .specpin/ without one until there are rules
	}
	if err != nil {
		return nil, err
	}
	var out []*Doc
	for _, e := range entries {
		if !e.IsDir() || !want(e.Name()) {
			continue
		}
		d, err := s.Doc(e.Name())
		if err != nil {
			continue // a half-written folder; skip rather than fail the list
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// SetParent sets slug's parent to another doc's slug, for the future doc
// map, refusing if parent does not exist or would create a cycle. An
// empty parent clears it.
func (s *Store) SetParent(slug, parent string) error {
	d, err := s.Doc(slug)
	if err != nil {
		return err
	}
	if parent == "" {
		d.Parent = ""
		return s.SaveDoc(d)
	}
	if parent == slug {
		return fmt.Errorf("%q cannot be its own parent", slug)
	}
	if _, err := s.Doc(parent); err != nil {
		return err
	}
	// Walk up from parent; if slug appears again, setting it would close
	// a loop. Seeding with slug itself catches both this direct case and
	// any longer chain that eventually leads back to it.
	seen := map[string]bool{slug: true}
	for cur := parent; cur != ""; {
		if seen[cur] {
			return fmt.Errorf("setting %q's parent to %q would create a cycle", slug, parent)
		}
		seen[cur] = true
		pd, err := s.Doc(cur)
		if err != nil {
			break // a damaged or already-missing ancestor; nothing more to check
		}
		cur = pd.Parent
	}
	d.Parent = parent
	return s.SaveDoc(d)
}

// ImportResult says what Import did.
type ImportResult struct {
	Doc          *Doc
	Version      *Version
	New          bool // the doc did not exist before
	Unchanged    bool // the text matches the latest version; nothing stored
	Replaced     bool // an unapproved latest version was replaced
	DroppedDraft int  // > 0: the text matched the baseline, so this draft version was removed
}

// ErrNotText means the data is not a Markdown/plain-text document: it is
// binary, or contains bytes no text file would.
var ErrNotText = errors.New("this is not a text file. Export the page as Markdown and import that.")

// binarySignatures are the first bytes of file formats SpecPin does not
// read: PK\x03\x04 covers .docx/.xlsx/.zip (they are all zip containers),
// %PDF covers PDF, and the OLE signature covers legacy .doc/.xls.
var binarySignatures = [][]byte{
	[]byte("PK\x03\x04"),
	[]byte("%PDF"),
	{0xD0, 0xCF, 0x11, 0xE0},
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// prepareText rejects data that is not a text document and otherwise
// normalizes it: a UTF-8 BOM is stripped and CRLF line endings become LF,
// so the same page exported from Windows hashes the same as from a Mac.
func prepareText(data []byte) ([]byte, error) {
	for _, sig := range binarySignatures {
		if bytes.HasPrefix(data, sig) {
			return nil, ErrNotText
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, ErrNotText
	}
	data = bytes.TrimPrefix(data, utf8BOM)
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	return data, nil
}

// Import stores text as the next version of a doc, creating the doc if needed.
// A doc keeps at most one unapproved version: importing again before approval
// replaces it, so history only holds versions someone accepted plus the draft.
func (s *Store) Import(data []byte, slug, title, kind, origin string, now time.Time) (*ImportResult, error) {
	if !slugRe.MatchString(slug) {
		return nil, fmt.Errorf("%q is not a valid doc name: use lower-case letters, digits and dashes", slug)
	}
	if s.Connected() {
		return nil, ErrApprovedOnDashboard
	}
	if slug == PulledDoc {
		return nil, fmt.Errorf("%q is the name of the rules a connected repo pulls. Pick another with --doc", slug)
	}
	data, err := prepareText(data)
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, errors.New("the file is empty")
	}
	hash, err := s.PutSource(data)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{}
	d, err := s.Doc(slug)
	switch {
	case errors.Is(err, ErrNoDoc):
		d = &Doc{Slug: slug, Title: title, Kind: kind}
		res.New = true
	case err != nil:
		return nil, err // damaged doc.json: stop rather than overwrite history
	}
	if title != "" && !res.New {
		d.Title = title
	}
	d.Origin = origin
	if l := d.Latest(); l != nil && l.Source == hash {
		res.Doc, res.Version, res.Unchanged = d, l, true
		return res, nil
	}
	if b := d.Baseline(); b != nil && b.Source == hash {
		// The latest version here is necessarily an unapproved draft: if
		// it were the baseline itself, the check above would already
		// have matched. Re-importing the approved text means that draft
		// never happened, so drop it instead of keeping it around.
		l := d.Latest()
		_ = os.Remove(s.reqPath(slug, l.N))
		d.Versions = d.Versions[:len(d.Versions)-1]
		if err := s.SaveDoc(d); err != nil {
			return nil, err
		}
		res.Doc, res.Version, res.Unchanged, res.DroppedDraft = d, b, true, l.N
		return res, nil
	}
	v := Version{Source: hash, ImportedAt: now.UTC(), Status: Imported}
	if l := d.Latest(); l != nil && l.Status != Approved {
		v.N = l.N
		_ = os.Remove(s.reqPath(slug, l.N))
		d.Versions[len(d.Versions)-1] = v
		res.Replaced = true
	} else {
		v.N = len(d.Versions) + 1
		d.Versions = append(d.Versions, v)
	}
	if err := os.MkdirAll(s.docDir(slug), 0o755); err != nil {
		return nil, err
	}
	if err := s.SaveDoc(d); err != nil {
		return nil, err
	}
	res.Doc, res.Version = d, d.Latest()
	return res, nil
}

func (s *Store) reqPath(slug string, n int) string {
	return filepath.Join(s.docDir(slug), fmt.Sprintf("v%d.json", n))
}

// Suspect is a baseline requirement and a newly added one that look like
// the same requirement under a different ID -- usually a rewording the
// agent renumbered instead of keeping stable.
type Suspect struct {
	Old   string  `json:"old"`
	New   string  `json:"new"`
	Score float64 `json:"score"`
}

type reqFile struct {
	Requirements []Requirement `json:"requirements"`
	Suspects     []Suspect     `json:"suspects,omitempty"`
}

func (s *Store) SaveRequirements(slug string, n int, reqs []Requirement, suspects []Suspect) error {
	return writeJSON(s.reqPath(slug, n), reqFile{Requirements: reqs, Suspects: suspects})
}

func (s *Store) Requirements(slug string, n int) ([]Requirement, error) {
	var f reqFile
	err := readJSON(s.reqPath(slug, n), &f)
	return f.Requirements, err
}

// Suspects returns the suspected renumbers recorded for version n, if any.
func (s *Store) Suspects(slug string, n int) ([]Suspect, error) {
	var f reqFile
	err := readJSON(s.reqPath(slug, n), &f)
	return f.Suspects, err
}

// IDsEverUsed returns every requirement ID that appears in any stored
// version of the doc except version skip. Retired IDs stay in this set
// forever, so they are never handed to a different requirement.
func (s *Store) IDsEverUsed(d *Doc, skip int) map[string]bool {
	ids := map[string]bool{}
	for _, v := range d.Versions {
		if v.N == skip {
			continue
		}
		reqs, err := s.Requirements(d.Slug, v.N)
		if err != nil {
			continue
		}
		for _, r := range reqs {
			ids[r.ID] = true
		}
	}
	return ids
}

// CachePath returns relPath's location under .specpin/cache, e.g.
// "last-verify.json" or filepath.Join("explain", hash+".json"). Cache
// files are recomputed freely; losing them costs time, never data.
func (s *Store) CachePath(relPath string) string {
	return filepath.Join(s.Dir, "cache", relPath)
}

// WriteCache writes v as JSON to CachePath(relPath), atomically.
func (s *Store) WriteCache(relPath string, v any) error {
	return writeJSON(s.CachePath(relPath), v)
}

// ReadCache reads CachePath(relPath) into v, reporting whether it
// existed. A missing cache file is not an error -- cache misses are
// normal and expected.
func (s *Store) ReadCache(relPath string, v any) (bool, error) {
	data, err := os.ReadFile(s.CachePath(relPath))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("%s is damaged: %v", s.CachePath(relPath), err)
	}
	return true, nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// writeFile replaces path in one step, so a crash never leaves a half-written
// doc.json behind.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0o600)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s is damaged: %v", path, err)
	}
	return nil
}
