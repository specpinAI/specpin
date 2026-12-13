// Package link maps a doc's requirements to the Go symbols that
// implement and verify them. As with tagging, the agent proposes and
// plain code decides: every reply is parsed and validated before
// anything is saved.
package link

import (
	_ "embed"
	"fmt"
	"strings"

	"specpin.dev/specpin/internal/store"
)

//go:embed prompt.md
var promptTemplate string

// Prompt builds the instructions sent to the agent for linking reqs (an
// approved doc version's requirements) to the code described by outline
// (built by codeindex.Outline). When prev is non-empty, it is the most
// recently approved link set for an earlier version of the same doc;
// the agent is told to keep those links for any requirement whose text
// has not changed, and to link only the changed and added ones.
func Prompt(title string, reqs []store.Requirement, outline string, prev []store.LinkItem) string {
	var reqsText strings.Builder
	for _, r := range reqs {
		fmt.Fprintf(&reqsText, "- %s (%s): %s | quote: %q\n", r.ID, r.Kind, r.Text, r.Quote)
	}

	var prevBlock strings.Builder
	if len(prev) > 0 {
		prevBlock.WriteString("\nAn approved link set already exists for an earlier version of this document. Keep the existing links below for any requirement whose text has not changed since. Only link requirements that are new or changed.\n\nExisting links:\n")
		for _, item := range prev {
			var syms []string
			for _, s := range item.Symbols {
				syms = append(syms, fmt.Sprintf("%s (%s)", s.ID, s.Role))
			}
			fmt.Fprintf(&prevBlock, "- %s: %s | %s | %s\n", item.Req, item.Status, item.How, strings.Join(syms, ", "))
		}
	}

	// The markers fence the code; make sure the code cannot close them
	// early (a comment containing the literal closing marker, say).
	safeOutline := strings.ReplaceAll(outline, "CODE>>>", "CODE> > >")

	return strings.NewReplacer(
		"{{TITLE}}", title,
		"{{REQUIREMENTS}}", reqsText.String(),
		"{{PREVIOUS_LINKS}}", prevBlock.String(),
		"{{OUTLINE}}", safeOutline,
	).Replace(promptTemplate)
}
