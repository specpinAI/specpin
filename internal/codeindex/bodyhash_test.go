package codeindex

import (
	"strings"
	"testing"
)

func bodyHashOf(t *testing.T, file, src, id string) string {
	t.Helper()
	ix, err := Build(writeModule(t, map[string]string{"go.mod": "module x\n", file: src}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	sym, ok := ix.Lookup(id)
	if !ok {
		t.Fatalf("no %s", id)
	}
	h := ix.BodyHash(sym)
	if !strings.HasPrefix(h, "b1:") || len(h) != 3+64 {
		t.Fatalf("got %q", h)
	}
	return h
}

const topUp = `package w

func TopUp(amount int) bool {
	limit := 50
	return amount <= limit
}
`

func TestBodyHashIgnoresCommentsAndSpacing(t *testing.T) {
	want := bodyHashOf(t, "w/a.go", topUp, "x/w.TopUp")
	got := bodyHashOf(t, "w/a.go", `package w

// TopUp says whether the amount is fine.
func TopUp(  amount int ) bool {

	// the limit

	limit   :=   50 /* rupees */
	return amount <=
		limit
}
`, "x/w.TopUp")
	if got != want {
		t.Error("comments and layout aren't code")
	}
}

func TestBodyHashSameAfterRename(t *testing.T) {
	want := bodyHashOf(t, "w/a.go", topUp, "x/w.TopUp")
	if got := bodyHashOf(t, "pay/b.go", strings.NewReplacer("package w", "package pay", "TopUp", "AddMoney").Replace(topUp), "x/pay.AddMoney"); got != want {
		t.Error("another name, package and file, but the same code")
	}
}

func TestBodyHashChangesWithCode(t *testing.T) {
	want := bodyHashOf(t, "w/a.go", topUp, "x/w.TopUp")
	for _, r := range [][2]string{{"50", "500"}, {"<=", "<"}, {"amount int", "amount int64"}} {
		if bodyHashOf(t, "w/a.go", strings.Replace(topUp, r[0], r[1], 1), "x/w.TopUp") == want {
			t.Errorf("%s to %s must change the hash", r[0], r[1])
		}
	}
}
