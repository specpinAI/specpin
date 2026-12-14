package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"specpin.dev/specpin/internal/agent"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/tag"
)

// ErrJobRunning means an agent job is already in flight. SpecPin never
// runs two agent calls at once (the CLI never does either): the agent
// gets the repo's full attention, and a person reading progress only
// has to watch one thing.
var ErrJobRunning = errors.New("another agent job is already running")

type jobKind string

const (
	jobTag     jobKind = "tag"
	jobLink    jobKind = "link"
	jobExplain jobKind = "explain"
)

// jobEvent is one line of a job's SSE stream.
type jobEvent struct {
	Type    string `json:"type"` // "progress" | "done" | "error"
	Message string `json:"message,omitempty"`
}

type job struct {
	id     string
	events chan jobEvent
}

// jobManager ensures at most one agent job runs at a time and lets
// GET /api/jobs/{job}/events find the job POST /api/jobs started.
type jobManager struct {
	mu      sync.Mutex
	running bool
	jobs    map[string]*job
}

func newJobManager() *jobManager {
	return &jobManager{jobs: map[string]*job{}}
}

func (jm *jobManager) start(id string) (*job, error) {
	jm.mu.Lock()
	defer jm.mu.Unlock()
	if jm.running {
		return nil, ErrJobRunning
	}
	jm.running = true
	j := &job{id: id, events: make(chan jobEvent, 64)}
	jm.jobs[id] = j
	return j, nil
}

func (jm *jobManager) finish() {
	jm.mu.Lock()
	jm.running = false
	jm.mu.Unlock()
}

func (jm *jobManager) get(id string) (*job, bool) {
	jm.mu.Lock()
	defer jm.mu.Unlock()
	j, ok := jm.jobs[id]
	return j, ok
}

type jobRequest struct {
	Kind jobKind `json:"kind"`
	Doc  string  `json:"doc"`
	ID   string  `json:"id,omitempty"` // a requirement ID; only meaningful for "explain"
}

func (a *api) postJob(w http.ResponseWriter, r *http.Request) {
	var body jobRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Doc == "" {
		writeError(w, http.StatusBadRequest, "doc is required")
		return
	}
	switch body.Kind {
	case jobTag, jobLink, jobExplain:
	default:
		writeError(w, http.StatusBadRequest, `kind must be "tag", "link" or "explain"`)
		return
	}
	if _, err := a.st.Doc(body.Doc); err != nil {
		a.fail(w, err, http.StatusBadRequest)
		return
	}

	id, err := newToken()
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	j, err := a.jobs.start(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	go a.runJob(j, body.Kind, body.Doc, body.ID)
	writeJSON(w, http.StatusOK, map[string]string{"job": id})
}

func (a *api) runJob(j *job, kind jobKind, doc, reqID string) {
	defer a.jobs.finish()
	defer close(j.events)

	cfg, err := a.st.Config()
	if err != nil {
		j.events <- jobEvent{Type: "error", Message: err.Error()}
		return
	}
	respond := func(prompt string) (string, error) {
		return agent.Run(context.Background(), cfg.Agent.Command, prompt, 5*time.Minute)
	}

	switch kind {
	case jobTag:
		j.events <- jobEvent{Type: "progress", Message: "asking the agent to tag " + doc}
		res, err := tag.Tag(a.st, doc, respond, cfg.Agent.Name, a.now())
		if err != nil {
			j.events <- jobEvent{Type: "error", Message: err.Error()}
			return
		}
		j.events <- jobEvent{Type: "done", Message: fmt.Sprintf("tagged v%d", res.Version)}

	case jobLink:
		j.events <- jobEvent{Type: "progress", Message: "asking the agent to link " + doc}
		res, err := link.Link(a.st, doc, respond, cfg.Agent.Name, gitx.Head(a.st.Root), link.Options{}, a.now())
		if err != nil {
			j.events <- jobEvent{Type: "error", Message: err.Error()}
			return
		}
		j.events <- jobEvent{Type: "done", Message: fmt.Sprintf("linked l%d", res.K)}

	case jobExplain:
		a.runExplainJob(j, respond, cfg.Agent.Name, doc, reqID)
	}
}

// runExplainJob explains every changed/moved requirement, or just
// reqID if it's set. reqID is handled by building a one-requirement
// copy of the real report, explaining that, and copying the result
// back -- drift.ExplainReport itself has no notion of "just this one",
// and giving it one doesn't need to change that.
func (a *api) runExplainJob(j *job, respond drift.Respond, agentName, doc, reqID string) {
	rep, err := a.runVerify()
	if err != nil {
		j.events <- jobEvent{Type: "error", Message: err.Error()}
		return
	}
	progress := func(d, id string) { j.events <- jobEvent{Type: "progress", Message: "checking " + d + " " + id} }

	target := rep
	if reqID != "" {
		target = &drift.Report{}
		for _, d := range rep.Docs {
			if d.Doc != doc {
				continue
			}
			for _, req := range d.Requirements {
				if req.ID == reqID {
					target.Docs = append(target.Docs, drift.DocReport{Doc: d.Doc, Requirements: []drift.ReqReport{req}})
				}
			}
		}
	}

	if err := drift.ExplainReport(a.st, a.st.Root, target, respond, agentName, a.now(), 1, progress); err != nil {
		j.events <- jobEvent{Type: "error", Message: err.Error()}
		return
	}

	if reqID != "" && len(target.Docs) == 1 && len(target.Docs[0].Requirements) == 1 {
		explained := target.Docs[0].Requirements[0]
		for di := range rep.Docs {
			if rep.Docs[di].Doc != doc {
				continue
			}
			for ri := range rep.Docs[di].Requirements {
				if rep.Docs[di].Requirements[ri].ID == reqID {
					rep.Docs[di].Requirements[ri].Explanation = explained.Explanation
				}
			}
		}
	}

	if err := a.st.WriteCache("last-verify.json", rep); err != nil {
		j.events <- jobEvent{Type: "error", Message: err.Error()}
		return
	}
	j.events <- jobEvent{Type: "done", Message: "explained"}
}

func (a *api) jobEvents(w http.ResponseWriter, r *http.Request) {
	j, ok := a.jobs.get(r.PathValue("job"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such job")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	for {
		select {
		case ev, open := <-j.events:
			if !open {
				return
			}
			writeSSE(w, ev.Type, ev)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func writeSSE(w http.ResponseWriter, event string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
}
