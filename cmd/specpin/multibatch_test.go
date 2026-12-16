package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/testrepo"
)

// setupMultiBatchDoc builds a repo with two requirements whose
// relevant code lives in two different, unrelated packages (x/auth,
// x/billing), tagged and approved -- so `specpin link` always splits
// them into two real batches, exercising the full CLI path instead of
// the single-batch case every other link CLI test takes.
func setupMultiBatchDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("auth/auth.go", "package auth\n\n// Login validates credentials.\nfunc Login() bool { return true }\n")
	repo.Write("billing/billing.go", "package billing\n\n// Invoice bills customers.\nfunc Invoice() bool { return true }\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tagReply := `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A user's login is checked.","quote":"A user's login is checked."},
		{"id":"O-2","kind":"outcome","text":"An invoice is created.","quote":"An invoice is created."}
	]}`
	setAgentReply(t, repo, tagReply)

	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- A user's login is checked.\n- An invoice is created.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	return repo
}

const authBatchReply = `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x/auth.Login","role":"implements"}]}]}`
const billingBatchReply = `{"items":[{"req":"O-2","status":"implemented","how":"Creates an invoice.","symbols":[{"id":"x/billing.Invoice","role":"implements"}]}]}`

// TestLinkRealMultiBatchRun exercises the full CLI path (fake agent,
// re-exec'd once per batch) against a doc that genuinely needs two
// batches -- not just the library-level tests in internal/link.
func TestLinkRealMultiBatchRun(t *testing.T) {
	repo := setupMultiBatchDoc(t)
	// Batches sort by primary package path (x/auth before x/billing),
	// so the fake agent's replies are consumed in that order.
	setAgentReply(t, repo, authBatchReply, billingBatchReply)
	out := mustRun(t, "link", "doc")
	if !strings.Contains(out, "O-1") || !strings.Contains(out, "O-2") {
		t.Fatalf("want both requirements reported linked, got:\n%s", out)
	}
}

func TestPrintPromptSingleBatchUnchanged(t *testing.T) {
	setupApprovedDocForLink(t)
	out := mustRun(t, "link", "doc", "--print-prompt")
	if strings.Contains(out, "Batch 1 of") {
		t.Fatalf("a single-batch doc should print its one prompt unchanged, with no batch labels, got:\n%s", out)
	}
	if !strings.Contains(out, "Document: Doc") {
		t.Fatalf("want the ordinary prompt content, got:\n%s", out)
	}
}

func TestPrintPromptMultiBatchLabelsEachOne(t *testing.T) {
	setupMultiBatchDoc(t)
	out := mustRun(t, "link", "doc", "--print-prompt")
	if !strings.Contains(out, "Batch 1 of 2") || !strings.Contains(out, "Batch 2 of 2") {
		t.Fatalf("want both batches labeled, got:\n%s", out)
	}
	if !strings.Contains(out, "packages: x/auth") || !strings.Contains(out, "packages: x/billing") {
		t.Fatalf("want each batch's scoped packages named, got:\n%s", out)
	}
}

// TestReportLinkShowsFailedReqsWithRetryCommand checks that a batch
// failing every attempt is reported clearly, with the exact retry
// command, rather than silently dropped or confused with total
// rejection -- the other batch's result must still be reported as
// linked.
func TestReportLinkShowsFailedReqsWithRetryCommand(t *testing.T) {
	repo := setupMultiBatchDoc(t)
	// x/auth's batch gets an unparseable reply, twice (the retry);
	// x/billing's batch succeeds on its first try.
	setAgentReply(t, repo, "not valid json at all", "not valid json at all", billingBatchReply)
	var buf bytes.Buffer
	if err := run([]string{"link", "doc"}, &buf, &buf); err != nil {
		t.Fatalf("a partial success should not be a hard CLI error, got %v\n%s", err, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "could not be linked this run: O-1") {
		t.Fatalf("want O-1 reported as failed, got:\n%s", out)
	}
	if !strings.Contains(out, "specpin link doc --only O-1") {
		t.Fatalf("want the exact retry command, got:\n%s", out)
	}
	if !strings.Contains(out, "O-2") {
		t.Fatalf("want O-2 still reported as linked, got:\n%s", out)
	}
}

// TestLinkOnlyAcceptsCommaSeparatedRequirementIDs is the exact retry
// command reportLink suggests after a partial failure (K5) --
// --only must actually accept more than one requirement ID, not just
// "changed", or that suggested command would be a dead end.
func TestLinkOnlyAcceptsCommaSeparatedRequirementIDs(t *testing.T) {
	repo := setupMultiBatchDoc(t)
	setAgentReply(t, repo, authBatchReply, billingBatchReply)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	reply := `{"items":[{"req":"O-2","status":"partial","how":"Bills a customer via invoice, now with tax.","symbols":[{"id":"x/billing.Invoice","role":"implements"}]}]}`
	tmp := filepath.Join(t.TempDir(), "reply.json")
	if err := os.WriteFile(tmp, []byte(reply), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := run([]string{"link", "doc", "--only", "O-1,O-2", "--from", tmp}, &buf, &buf); err != nil {
		t.Fatalf("got %v\n%s", err, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "could not be linked this run: O-1") {
		t.Fatalf("O-1 was asked about (--only O-1,O-2) but not answered in the reply, want it reported failed, got:\n%s", out)
	}
	if !strings.Contains(out, "O-2") {
		t.Fatalf("want O-2's updated link reported, got:\n%s", out)
	}
}

func TestLinkStatsReportsPerBatchCharacterCounts(t *testing.T) {
	setupMultiBatchDoc(t)
	out := mustRun(t, "link", "doc", "--stats")
	if !strings.Contains(out, "1/2") || !strings.Contains(out, "2/2") {
		t.Fatalf("want both batches reported, got:\n%s", out)
	}
	if !strings.Contains(out, "batch(es)") {
		t.Fatalf("want a total line, got:\n%s", out)
	}
}

// TestLinkStatsReportsOmittedPackagesAndLines uses a single package
// too big to fit Outline's summary cap whole, so --stats has a real,
// nonzero omission count to report, not just zeros.
func TestLinkStatsReportsOmittedPackagesAndLines(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	var big strings.Builder
	big.WriteString("package big\n\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&big, "// Helper%d does an unrelated bit of wiring.\nfunc Helper%d(x int) int { return x + %d }\n\n", i, i, i)
	}
	repo.Write("big/big.go", big.String())
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"Something is checked.","quote":"Something is checked."}]}`)
	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- Something is checked.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	out := mustRun(t, "link", "doc", "--stats")
	if strings.Contains(out, " 0 pkg, 0 lines, 0 bodies") {
		t.Fatalf("want real, nonzero omissions for a package this big, got:\n%s", out)
	}
}

func TestLinkStatsSilentWithoutTheFlag(t *testing.T) {
	setupMultiBatchDoc(t)
	out := mustRun(t, "link", "doc", "--print-prompt")
	if strings.Contains(out, "batch(es)") {
		t.Fatalf("--print-prompt should never print --stats' own summary line, got:\n%s", out)
	}
}

// TestRelinkSingleRequirementUsesSmallBudget is the real gin finding:
// a single requirement with no real lexical signal anywhere falls
// into batchRequirements' unscoped bucket, which used to get
// codeindex.Outline's full 60,000-character default regardless of
// there being only one requirement to serve. Against a repository
// with a genuinely large amount of code (so the old behavior would
// have had plenty to fill that budget with), relinking just that one
// requirement must now cost far less.
func TestRelinkSingleRequirementUsesSmallBudget(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	var big strings.Builder
	big.WriteString("package big\n\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&big, "// Helper%d does an unrelated bit of wiring.\nfunc Helper%d(x int) int { return x + %d }\n\n", i, i, i)
	}
	repo.Write("big/big.go", big.String())
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"Something is checked.","quote":"Something is checked."}]}`)
	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- Something is checked.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	setAgentReply(t, repo, `{"items":[{"req":"O-1","status":"not_implemented","how":"Nothing checks this yet.","symbols":[]}]}`)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	out := mustRun(t, "relink", "doc", "O-1", "--stats")
	var chars int
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "1/1") {
			fields := strings.Fields(line)
			// Batch  Requirements  Packages  Chars  Omitted...
			fmt.Sscanf(fields[3], "%d", &chars)
		}
	}
	if chars == 0 {
		t.Fatalf("could not find the batch's character count in:\n%s", out)
	}
	if chars > 20000 {
		t.Fatalf("a single-requirement relink should cost far less than the 60000 default, got %d characters", chars)
	}
}
