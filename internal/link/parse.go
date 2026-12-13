package link

import (
	"encoding/json"
	"errors"
	"strings"

	"specpin.dev/specpin/internal/store"
)

// Parse pulls the link items out of an agent's reply. As with tag.Parse,
// agents wrap JSON in prose or code fences however they are asked, so
// this accepts a fenced block, a bare object, or a bare array.
func Parse(reply string) ([]store.LinkItem, error) {
	body := strings.TrimSpace(reply)
	if i := strings.Index(body, "```"); i >= 0 {
		rest := body[i+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if j := strings.Index(rest, "```"); j >= 0 {
			body = strings.TrimSpace(rest[:j])
		}
	}
	var obj struct {
		Items []store.LinkItem `json:"items"`
	}
	if s, e := strings.IndexByte(body, '{'), strings.LastIndexByte(body, '}'); s >= 0 && e > s {
		if err := json.Unmarshal([]byte(body[s:e+1]), &obj); err == nil && obj.Items != nil {
			return obj.Items, nil
		}
	}
	if s, e := strings.IndexByte(body, '['), strings.LastIndexByte(body, ']'); s >= 0 && e > s {
		var arr []store.LinkItem
		if err := json.Unmarshal([]byte(body[s:e+1]), &arr); err == nil {
			return arr, nil
		}
	}
	return nil, errors.New(`the reply has no JSON with an "items" list`)
}
