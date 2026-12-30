package remote

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"specpin.dev/specpin/internal/store"
)

// projectWide is the heading over rules that belong to no module.
const projectWide = "Project-wide"

// Sync makes the store's PulledDoc say what the copy says: a new approved
// version when a rule changed, nothing otherwise. A local command runs it
// too, so a pull that was cut off between the two files repairs itself.
func Sync(st *store.Store, c *Copy) error {
	d, err := st.Doc(store.PulledDoc)
	switch {
	case errors.Is(err, store.ErrNoDoc):
		d = &store.Doc{Slug: store.PulledDoc}
	case err != nil:
		return err
	case d.Repo == "":
		return fmt.Errorf("a doc called %s was imported here before this repo was connected, and pulled rules need that name. Rename the folder .specpin/docs/%s, then run specpin pull", d.Slug, d.Slug)
	}
	reqs := requirements(c)
	if b := d.Baseline(); b != nil && d.Repo == c.Repo.ID && d.Title == c.Project.Name {
		have, err := st.Requirements(d.Slug, b.N)
		if err != nil {
			return err
		}
		if reflect.DeepEqual(have, reqs) {
			return nil
		}
	}
	src, err := st.PutSource([]byte(text(c)))
	if err != nil {
		return err
	}
	at := c.PulledAt
	v := store.Version{N: len(d.Versions) + 1, Source: src, ImportedAt: at, Status: store.Approved, ApprovedAt: &at, RulesVersion: c.Version}
	if err := st.SaveRequirements(d.Slug, v.N, reqs, nil); err != nil {
		return err
	}
	d.Title, d.Kind, d.Origin, d.Repo = c.Project.Name, "rules", "specpin pull", c.Repo.ID
	d.Versions = append(d.Versions, v)
	return st.SaveDoc(d)
}

func requirements(c *Copy) []store.Requirement {
	reqs := make([]store.Requirement, 0, len(c.Rules))
	for _, r := range c.Rules {
		reqs = append(reqs, store.Requirement{
			ID: r.Key, Kind: r.Kind, Text: r.Text, Quote: r.Text, Section: r.Source.Doc,
			Module: r.Module, RuleVersion: r.Version, TextHash: r.TextHash,
		})
	}
	return reqs
}

// text is the rules as a page to read, grouped by module, project-wide last.
func text(c *Copy) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", c.Project.Name)
	for _, m := range Modules(c) {
		fmt.Fprintf(&b, "\n## %s\n\n", ModuleTitle(m))
		for _, r := range c.Rules {
			if r.Module == m {
				fmt.Fprintf(&b, "- %s: %s\n", r.Key, r.Text)
			}
		}
	}
	return b.String()
}
