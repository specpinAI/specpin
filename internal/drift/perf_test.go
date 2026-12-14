package drift

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

// setupLargeLinkedRepo builds a 5,000-file repo (nDirs packages x
// filesPerDir files, one func each) with a doc baselined and nReqs
// requirements linked to that many of its symbols, approved -- a
// repo-shaped stand-in for a real large codebase, big enough to make
// D10's 5-second budget mean something. t is testing.TB so both
// BenchmarkVerify and a plain *testing.T budget test can share it.
func setupLargeLinkedRepo(t testing.TB, nDirs, filesPerDir, nReqs int) (*store.Store, string) {
	t.Helper()
	r := testrepo.New(t)
	r.SetConfig("user.name", "Bench")
	r.Write("go.mod", "module bench\n\ngo 1.22\n")

	var symbolIDs []string
	n := 0
	for d := 0; d < nDirs; d++ {
		pkg := fmt.Sprintf("pkg%d", d)
		for f := 0; f < filesPerDir; f++ {
			fn := fmt.Sprintf("F%d", f)
			content := fmt.Sprintf("package %s\n\nfunc %s() int {\n\treturn %d\n}\n", pkg, fn, n)
			r.Write(filepath.Join(pkg, fmt.Sprintf("f%d.go", f)), content)
			symbolIDs = append(symbolIDs, fmt.Sprintf("bench/%s.%s", pkg, fn))
			n++
		}
	}
	commit := r.Commit("generated")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}

	// Build the index once and reuse it for every requirement's symbol
	// lookup, rather than rebuilding per requirement.
	ix, err := codeindex.Build(r.Dir, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var reqs []store.Requirement
	var items []store.LinkItem
	for i := 0; i < nReqs; i++ {
		id := fmt.Sprintf("O-%d", i+1)
		reqs = append(reqs, store.Requirement{ID: id, Kind: "outcome", Text: fmt.Sprintf("Requirement %d.", i), Quote: fmt.Sprintf("Requirement %d.", i)})
		symID := symbolIDs[i%len(symbolIDs)]
		sym, ok := ix.Lookup(symID)
		if !ok {
			t.Fatalf("no such symbol %q", symID)
		}
		items = append(items, store.LinkItem{Req: id, Status: store.Implemented, How: "Generated.", Symbols: []store.SymbolRef{
			{ID: symID, Role: store.Implements, File: sym.File, Lines: [2]int{sym.StartLine, sym.EndLine}, Fingerprint: sym.Fingerprint},
		}})
	}

	if _, err := st.Import([]byte("# Bench\n- placeholder"), "bench", "Bench", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("bench", 1, reqs, nil); err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc("bench")
	if err != nil {
		t.Fatal(err)
	}
	d.Versions[0].Status = store.Tagged
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	d.Versions[0].Status, d.Versions[0].BaselineCommit = store.Approved, commit
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLinkItems("bench", 1, 1, items); err != nil {
		t.Fatal(err)
	}
	approvedAt := t0
	d.LinkSets = append(d.LinkSets, store.LinkSetMeta{K: 1, DocVersion: 1, Status: store.LinkApproved, Commit: commit, CreatedAt: t0, ApprovedAt: &approvedAt, ApprovedBy: "Bench"})
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	return st, r.Dir
}

func BenchmarkVerify(b *testing.B) {
	st, root := setupLargeLinkedRepo(b, 50, 100, 200)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Verify(st, root); err != nil {
			b.Fatal(err)
		}
	}
}

// TestVerifyUnder5Seconds enforces D10's actual budget: BenchmarkVerify
// alone only reports ns/op, nothing fails if it's slow. 5,000 files,
// 200 linked requirements, no --explain.
func TestVerifyUnder5Seconds(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	st, root := setupLargeLinkedRepo(t, 50, 100, 200)

	start := time.Now()
	if _, err := Verify(st, root); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	t.Logf("Verify on 5,000 files / 200 linked requirements took %s", elapsed)
	if elapsed > 5*time.Second {
		t.Fatalf("took %s, want under 5s", elapsed)
	}
}
