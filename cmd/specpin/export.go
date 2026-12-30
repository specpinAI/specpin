package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"specpin.dev/specpin/internal/store"
)

// exportDoc is the JSON shape of `specpin export --format json`: the
// doc's identity plus its approved link set's items, in the exact
// shape persisted in links/l<K>.json.
type exportDoc struct {
	Doc        string           `json:"doc"`
	Title      string           `json:"title"`
	DocVersion int              `json:"doc_version"`
	LinkSet    int              `json:"linkset,omitempty"`
	Items      []store.LinkItem `json:"items"`
}

func cmdExport(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	format := fs.String("format", "md", "md or json")
	outFile := fs.String("out", "", "write to this file instead of stdout")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) != 1 {
		return usageError("export takes one doc name")
	}
	if *format != "md" && *format != "json" {
		return usageError("--format must be md or json")
	}
	st, err := open()
	if err != nil {
		return err
	}
	slug := pos[0]
	d, err := st.Doc(slug)
	if err != nil {
		return err
	}
	baseline := d.Baseline()
	if baseline == nil {
		return fmt.Errorf("%s has no approved version yet", slug)
	}
	reqs, err := st.Requirements(slug, baseline.N)
	if err != nil {
		return err
	}
	ls := d.ApprovedLinkSet()
	var items []store.LinkItem
	if ls != nil {
		if items, err = st.LinkItems(slug, ls.K); err != nil {
			return err
		}
	}

	var content string
	if *format == "json" {
		ed := exportDoc{Doc: slug, Title: d.Title, DocVersion: baseline.N, Items: items}
		if ls != nil {
			ed.LinkSet = ls.K
		}
		b, err := json.MarshalIndent(ed, "", "  ")
		if err != nil {
			return err
		}
		content = string(b) + "\n"
	} else {
		byReq := map[string]store.LinkItem{}
		for _, it := range items {
			byReq[it.Req] = it
		}
		content = exportMarkdown(d, baseline, ls, reqs, byReq)
	}

	if *outFile != "" {
		return os.WriteFile(*outFile, []byte(content), 0o644)
	}
	fmt.Fprint(out, content)
	return nil
}

func exportMarkdown(d *store.Doc, baseline *store.Version, ls *store.LinkSetMeta, reqs []store.Requirement, byReq map[string]store.LinkItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", d.Title)
	fmt.Fprintf(&b, "Doc version: v%d\n", baseline.N)
	if ls != nil {
		fmt.Fprintf(&b, "Link set: l%d (%s)\n", ls.K, ls.Status)
	} else {
		b.WriteString("Link set: none yet\n")
	}

	for _, r := range reqs {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n\n> quote: %q\n", r.ID, r.Text, r.Quote)
		it, ok := byReq[r.ID]
		if !ok {
			b.WriteString("\nStatus: not linked yet\n")
			continue
		}
		fmt.Fprintf(&b, "\nStatus: %s\n\n%s\n", it.Status, it.How)
		if len(it.Symbols) > 0 {
			b.WriteString("\nSymbols:\n")
			for _, s := range it.Symbols {
				lines := symbolRefLines(s)
				fmt.Fprintf(&b, "- %s (%s) — %s:%d-%d\n", shortSymbolID(s.ID), s.Role, s.File, lines[0], lines[1])
			}
		}
	}
	return b.String()
}
