package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FingerprintChange records one symbol's fingerprint before and after a
// decision (an ack, say) that intentionally moved the baseline.
type FingerprintChange struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Decision is one entry in the append-only decision log,
// .specpin/decisions.jsonl. Kind is one of approve_doc, approve_links,
// ack, relink, fix_requested.
type Decision struct {
	At      time.Time           `json:"at"`
	By      string              `json:"by"`
	Kind    string              `json:"kind"`
	Doc     string              `json:"doc"`
	Req     string              `json:"req,omitempty"`
	Commit  string              `json:"commit,omitempty"`
	Symbols []FingerprintChange `json:"symbols,omitempty"`
	Note    string              `json:"note,omitempty"`
}

func (s *Store) decisionsPath() string { return filepath.Join(s.Dir, "decisions.jsonl") }

// AppendDecision adds one entry to the decision log. The log is
// append-only: entries are never edited or removed, and a plain O_APPEND
// write is enough since SpecPin never has more than one writer (see
// docs/decisions/0001: one person, one copy).
func (s *Store) AppendDecision(d Decision) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.decisionsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}

// Decisions reads every entry in the decision log, oldest first. A
// missing log (nothing has ever been decided) is not an error.
func (s *Store) Decisions() ([]Decision, error) {
	data, err := os.ReadFile(s.decisionsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Decision
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		var d Decision
		if err := json.Unmarshal([]byte(line), &d); err != nil {
			return nil, fmt.Errorf("%s is damaged: %v", s.decisionsPath(), err)
		}
		out = append(out, d)
	}
	return out, nil
}
