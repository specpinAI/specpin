package store

import (
	"fmt"
	"path/filepath"
	"time"
)

// LinkSetStatus is a link set's lifecycle stage. Named distinctly from
// Status (Imported/Tagged/Approved): a link set has no "imported" stage,
// it goes straight from proposed to approved.
type LinkSetStatus string

const (
	LinkProposed LinkSetStatus = "proposed"
	LinkApproved LinkSetStatus = "approved"
)

// LinkSetMeta is one entry in doc.json's "linksets" array: lifecycle
// metadata about a link set. Its content (the actual links) lives
// separately, in links/l<K>.json.
type LinkSetMeta struct {
	K          int           `json:"k"`
	DocVersion int           `json:"doc_version"`
	Status     LinkSetStatus `json:"status"`
	Commit     string        `json:"commit,omitempty"`
	CreatedAt  time.Time     `json:"created_at"`
	ApprovedAt *time.Time    `json:"approved_at,omitempty"`
	ApprovedBy string        `json:"approved_by,omitempty"`
	By         string        `json:"by,omitempty"` // which agent proposed it
}

// SymbolRole says whether a symbol implements a requirement's behavior
// or verifies it with a test.
type SymbolRole string

const (
	Implements SymbolRole = "implements"
	Verifies   SymbolRole = "verifies"
)

// LinkStatus says how well a requirement is carried by its linked
// symbols.
type LinkStatus string

const (
	Implemented    LinkStatus = "implemented"
	Partial        LinkStatus = "partial"
	NotImplemented LinkStatus = "not_implemented"
	NotApplicable  LinkStatus = "not_applicable"
)

// SymbolRef is one code or test symbol linked to a requirement. File,
// Lines, Fingerprint and SubFingerprint always come from the code
// index, never from an agent's reply.
type SymbolRef struct {
	ID          string     `json:"id"`
	Role        SymbolRole `json:"role"`
	File        string     `json:"file,omitempty"`
	Lines       [2]int     `json:"lines,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
	// SubLines, when non-nil, narrows this ref to specific statements
	// within the symbol: a 1-indexed, inclusive line range relative to
	// the symbol's own current StartLine (line 1 is the symbol's own
	// first line) -- not an absolute file line number, so the range
	// survives the symbol itself moving to a different place in the
	// file or to a different file entirely. Only meaningful for a func
	// or method symbol. nil means "the whole symbol," the only
	// behavior before this field existed. A pointer, not a plain
	// [2]int: encoding/json's omitempty never omits a fixed-size array
	// (it always has len 2), so a plain [2]int would serialize every
	// existing symbol ref with "sub_lines":[0,0] -- not additive.
	SubLines       *[2]int `json:"sub_lines,omitempty"`
	SubFingerprint string  `json:"sub_fingerprint,omitempty"`
}

// LinkItem is one requirement's link: its status, a plain-English
// explanation anyone can follow, and the symbols that carry it.
type LinkItem struct {
	Req     string      `json:"req"`
	Status  LinkStatus  `json:"status"`
	How     string      `json:"how"`
	Symbols []SymbolRef `json:"symbols"`
}

func (s *Store) linkSetPath(slug string, k int) string {
	return filepath.Join(s.docDir(slug), "links", fmt.Sprintf("l%d.json", k))
}

type linkSetFile struct {
	DocVersion int        `json:"doc_version"`
	Items      []LinkItem `json:"items"`
}

// SaveLinkItems writes link set k's items for slug.
func (s *Store) SaveLinkItems(slug string, k int, docVersion int, items []LinkItem) error {
	return writeJSON(s.linkSetPath(slug, k), linkSetFile{DocVersion: docVersion, Items: items})
}

// LinkItems reads link set k's items for slug.
func (s *Store) LinkItems(slug string, k int) ([]LinkItem, error) {
	var f linkSetFile
	err := readJSON(s.linkSetPath(slug, k), &f)
	return f.Items, err
}
