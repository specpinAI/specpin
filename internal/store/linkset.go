package store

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
// Lines and Fingerprint always come from the code index, never from an
// agent's reply.
type SymbolRef struct {
	ID          string     `json:"id"`
	Role        SymbolRole `json:"role"`
	File        string     `json:"file,omitempty"`
	Lines       [2]int     `json:"lines,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
}

// LinkItem is one requirement's link: its status, a plain-English
// explanation anyone can follow, and the symbols that carry it.
type LinkItem struct {
	Req     string      `json:"req"`
	Status  LinkStatus  `json:"status"`
	How     string      `json:"how"`
	Symbols []SymbolRef `json:"symbols"`
}
