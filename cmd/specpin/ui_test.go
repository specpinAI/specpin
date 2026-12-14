package main

import (
	"bytes"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/testrepo"
)

// TestUIWithoutStoreRefusesToStart locks in U8's "no .specpin/" empty
// state: the server must never start (never bind a port, never block)
// when there's nothing to serve, and the error must name the exact
// command to fix it.
func TestUIWithoutStoreRefusesToStart(t *testing.T) {
	repo := testrepo.New(t)
	repo.Chdir(t)
	var out, errb bytes.Buffer
	err := run([]string{"ui", "--no-open"}, &out, &errb)
	if err == nil {
		t.Fatal("want an error, got nil")
	}
	if !strings.Contains(err.Error(), "specpin init") {
		t.Fatalf("got %q, want a message naming `specpin init`", err.Error())
	}
}
