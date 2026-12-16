package link

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// batchFixtureIndex builds two packages with distinct, non-overlapping
// vocabulary: x/auth (login) and x/billing (invoice) -- plus x/billing
// also mentions "payment", giving a requirement that overlaps both
// billing and, less so, nothing else, for testing union-of-packages
// batch scope.
func batchFixtureIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"auth/auth.go": "package auth\n\n" +
			"// Login validates credentials.\n" +
			"func Login() bool { return true }\n",
		"billing/billing.go": "package billing\n\n" +
			"// Invoice bills customers.\n" +
			"func Invoice() bool { return true }\n\n" +
			"// Payment settles transactions.\n" +
			"func Payment() bool { return true }\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestBatchRequirementsGroupsByPrimaryPackage(t *testing.T) {
	ix := batchFixtureIndex(t)
	reqs := []store.Requirement{
		{ID: "O-1", Text: "A user's login is checked."},
		{ID: "O-2", Text: "An invoice is created."},
	}
	batches := batchRequirements(reqs, ix)
	if len(batches) != 2 {
		t.Fatalf("want 2 batches (one per package), got %d: %+v", len(batches), batches)
	}
	byReq := map[string]batch{}
	for _, b := range batches {
		for _, r := range b.reqs {
			byReq[r.ID] = b
		}
	}
	if !contains(byReq["O-1"].packages, "x/auth") {
		t.Fatalf("O-1 should scope to x/auth, got %+v", byReq["O-1"])
	}
	if !contains(byReq["O-2"].packages, "x/billing") {
		t.Fatalf("O-2 should scope to x/billing, got %+v", byReq["O-2"])
	}
}

func TestBatchRequirementsChunksLargeGroupsAtMaxSize(t *testing.T) {
	ix := batchFixtureIndex(t)
	var reqs []store.Requirement
	for i := 0; i < maxBatchSize+5; i++ {
		reqs = append(reqs, store.Requirement{ID: fmt.Sprintf("O-%02d", i), Text: "A user's login is checked."})
	}
	batches := batchRequirements(reqs, ix)
	if len(batches) != 2 {
		t.Fatalf("want 2 batches (20 + 5), got %d", len(batches))
	}
	total := 0
	for _, b := range batches {
		if len(b.reqs) > maxBatchSize {
			t.Fatalf("a batch exceeded maxBatchSize: %d", len(b.reqs))
		}
		total += len(b.reqs)
	}
	if total != maxBatchSize+5 {
		t.Fatalf("got %d total requirements across batches, want %d", total, maxBatchSize+5)
	}
}

func TestBatchRequirementsUnscopedFallbackForNoSignal(t *testing.T) {
	ix := batchFixtureIndex(t)
	reqs := []store.Requirement{
		{ID: "O-1", Text: "zebra quantum hologram flux capacitor"},
	}
	batches := batchRequirements(reqs, ix)
	if len(batches) != 1 || batches[0].packages != nil {
		t.Fatalf("want one unscoped batch (nil packages), got %+v", batches)
	}
	if len(batches[0].reqs) != 1 || batches[0].reqs[0].ID != "O-1" {
		t.Fatalf("got %+v", batches[0].reqs)
	}
}

// TestBatchRequirementsBatchScopeIsUnionOfMemberPackages checks that
// a batch's packages cover every member requirement's relevant
// packages, not just the bucket's primary pick: both O-1 and O-2
// primarily score x/billing (so they share a bucket), but O-2 also
// scores x/auth as a weaker, secondary signal -- that secondary
// package must still show up in the batch's own scope.
func TestBatchRequirementsBatchScopeIsUnionOfMemberPackages(t *testing.T) {
	ix := batchFixtureIndex(t)
	reqs := []store.Requirement{
		{ID: "O-1", Text: "Invoice bills customers for transactions."},
		{ID: "O-2", Text: "Invoice invoice bills transactions settles after a login."},
	}
	batches := batchRequirements(reqs, ix)
	if len(batches) != 1 {
		t.Fatalf("want both requirements in one batch (same primary package), got %d: %+v", len(batches), batches)
	}
	if !contains(batches[0].packages, "x/billing") || !contains(batches[0].packages, "x/auth") {
		t.Fatalf("want the batch's scope to include both x/billing and x/auth (O-2's secondary relevance), got %+v", batches[0].packages)
	}
}

func TestBatchRequirementsDeterministicRegardlessOfInputOrder(t *testing.T) {
	ix := batchFixtureIndex(t)
	reqs := []store.Requirement{
		{ID: "O-1", Text: "A user's login is checked."},
		{ID: "O-2", Text: "An invoice is created."},
		{ID: "O-3", Text: "A payment is processed."},
	}
	reversed := []store.Requirement{reqs[2], reqs[0], reqs[1]}

	a := batchRequirements(reqs, ix)
	b := batchRequirements(reversed, ix)
	if !sameBatches(a, b) {
		t.Fatalf("batching should be deterministic regardless of input order:\n%+v\nvs\n%+v", a, b)
	}
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

func sameBatches(a, b []batch) bool {
	if len(a) != len(b) {
		return false
	}
	norm := func(bs []batch) []string {
		var out []string
		for _, bb := range bs {
			var ids []string
			for _, r := range bb.reqs {
				ids = append(ids, r.ID)
			}
			sort.Strings(ids)
			pkgs := append([]string{}, bb.packages...)
			sort.Strings(pkgs)
			out = append(out, strJoin(ids)+"|"+strJoin(pkgs))
		}
		sort.Strings(out)
		return out
	}
	na, nb := norm(a), norm(b)
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

func TestBatchBudgetScalesWithRequirementCount(t *testing.T) {
	if got := batchBudget(1); got != perReqBudget {
		t.Fatalf("got %d, want %d for one requirement", got, perReqBudget)
	}
	if got := batchBudget(3); got != 3*perReqBudget {
		t.Fatalf("got %d, want %d for three requirements", got, 3*perReqBudget)
	}
}

func TestBatchBudgetCapsAtDefaultForLargeBatches(t *testing.T) {
	// maxBatchSize (20) * perReqBudget (8000) = 160,000, well past
	// DefaultBudget -- a full batch must still cap at the default,
	// not grow unbounded with requirement count.
	if got := batchBudget(maxBatchSize); got != codeindex.DefaultBudget {
		t.Fatalf("got %d, want the %d default for a full-size batch", got, codeindex.DefaultBudget)
	}
}

func strJoin(ss []string) string {
	out := ""
	for _, s := range ss {
		out += s + ","
	}
	return out
}
