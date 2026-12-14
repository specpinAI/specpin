package ui

import (
	"encoding/json"
	"net/http"
)

// writeJSON marshals v as the response body with status and the
// correct content type.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiError is every error response's shape: {"error": "plain English
// message"}, per the plan's own contract -- never a stack trace, never
// an internal type name.
type apiError struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, apiError{Error: message})
}

// decodeJSON reads and decodes the request body into v. An empty body
// is treated as a zero-value v (so a POST with no body still works
// when none of its fields are required), not an error.
func decodeJSON(r *http.Request, v any) error {
	if r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(v)
	if err != nil && err.Error() == "EOF" {
		return nil
	}
	return err
}
