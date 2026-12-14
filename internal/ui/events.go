package ui

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"time"
)

// eventsPollInterval is how often GET /api/events checks .specpin/
// for changes. A var, not a constant, so tests can shorten it instead
// of waiting on the real interval -- the same clock-override pattern
// cmd/specpin uses for `now`.
var eventsPollInterval = 2 * time.Second

// events streams a "changed" SSE event whenever anything under
// .specpin/ is modified, polling mtimes rather than using fsnotify
// (the plan's own choice: one dependency-free stat walk beats a
// filesystem-watcher dependency for something checked every couple of
// seconds).
func (a *api) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	last := latestMtime(a.st.Dir)
	ticker := time.NewTicker(eventsPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			cur := latestMtime(a.st.Dir)
			if !cur.Equal(last) {
				last = cur
				writeSSE(w, "changed", map[string]bool{"changed": true})
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

// latestMtime returns the most recent modification time of any file
// under root, or the zero time if root doesn't exist yet.
func latestMtime(root string) time.Time {
	var latest time.Time
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a half-written or just-removed file; keep walking
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	return latest
}
