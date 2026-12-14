package ui

import (
	"net/http"

	"specpin.dev/specpin/internal/store"
)

// newAPI builds the JSON API mux. Empty for now -- every route is
// U2's work; U1 only needs something to mount at /api/ so the token
// and Host checks have a real handler to guard.
func newAPI(st *store.Store) http.Handler {
	mux := http.NewServeMux()
	_ = st
	return mux
}
