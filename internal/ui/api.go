package ui

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
)

// newAPI builds the JSON API mux: every route the UI calls, each
// backed by the same Go functions the CLI uses. now is a field so
// tests can fix the clock, the same pattern cmd/specpin uses.
func newAPI(st *store.Store) http.Handler {
	a := &api{st: st, now: time.Now, jobs: newJobManager()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/summary", a.getSummary)
	mux.HandleFunc("GET /api/docs", a.listDocs)
	mux.HandleFunc("GET /api/docs/{doc}", a.getDoc)
	mux.HandleFunc("GET /api/docs/{doc}/v/{n}", a.getVersion)
	mux.HandleFunc("GET /api/docs/{doc}/diff", a.getDiff)
	mux.HandleFunc("GET /api/docs/{doc}/links/{k}", a.getLinkSet)
	mux.HandleFunc("GET /api/docs/{doc}/export", a.getExport)
	mux.HandleFunc("GET /api/verify", a.getVerify)
	mux.HandleFunc("POST /api/verify", a.postVerify)
	mux.HandleFunc("POST /api/docs/{doc}/approve", a.postApprove)
	mux.HandleFunc("POST /api/docs/{doc}/links/approve", a.postApproveLinks)
	mux.HandleFunc("GET /api/drift/{doc}/{id}/code", a.getDriftCode)
	mux.HandleFunc("POST /api/drift/{doc}/{id}/ack", a.postAck)
	mux.HandleFunc("POST /api/drift/{doc}/{id}/fix", a.postFix)
	mux.HandleFunc("POST /api/jobs", a.postJob)
	mux.HandleFunc("GET /api/jobs/{job}/events", a.jobEvents)
	mux.HandleFunc("GET /api/events", a.events)
	return mux
}

type api struct {
	st   *store.Store
	now  func() time.Time
	jobs *jobManager
}

// fail turns err into the status code and plain-English message the
// plan's API contract calls for. store.ErrNoDoc and the few action
// packages' own sentinels always map the same way; anything else gets
// fallback, which callers choose per endpoint: read endpoints pass
// 500 (an error reading what's already on disk is a real bug), but
// the handful of action endpoints (approve, approve --links, ack,
// fix) pass 409 instead -- tag.Approve, link.ApproveLinks, drift.Ack
// and drift.Fix report nearly every failure as a plain fmt.Errorf
// with no sentinel ("already approved", "not tagged yet", "no such
// requirement"), and every one of those is the state not allowing the
// action, exactly what 409 means here, not a server fault.
func (a *api) fail(w http.ResponseWriter, err error, fallback int) {
	switch {
	case errors.Is(err, store.ErrNoDoc):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, link.ErrNoApprovedDoc),
		errors.Is(err, link.ErrNoApprovedLinkSet),
		errors.Is(err, link.ErrDirty),
		errors.Is(err, drift.ErrAckDirty),
		errors.Is(err, drift.ErrAckNoteRequired),
		errors.Is(err, drift.ErrAckMissing),
		errors.Is(err, drift.ErrAckNothingChanged):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, fallback, err.Error())
	}
}

// summaryResponse is GET /api/summary's shape: the headline numbers
// U3's Today screen needs without fetching the whole verify report.
type summaryResponse struct {
	NeedsDecision int        `json:"needs_decision"`
	LastVerifyAt  *time.Time `json:"last_verify_at,omitempty"`
	Agent         string     `json:"agent"`
}

func (a *api) getSummary(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.st.Config()
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	resp := summaryResponse{Agent: cfg.Agent.Name}
	var rep drift.Report
	if hit, err := a.st.ReadCache("last-verify.json", &rep); err == nil && hit {
		// "Needs a decision" means ack or fix is the next move, which is
		// only meaningful for changed/moved/missing/partial/
		// not_implemented; stale is resolved by relinking instead, a
		// different action entirely, and is surfaced via each doc's
		// latest_status/link_set_status instead. Partial and
		// not_implemented count here too: both are a linking agent's own
		// on-record admission that a requirement is not fully carried,
		// found to be silently invisible here by real field-testing.
		resp.NeedsDecision = rep.Summary.Changed + rep.Summary.Moved + rep.Summary.Missing +
			rep.Summary.Partial + rep.Summary.NotImplemented
		if !rep.GeneratedAt.IsZero() {
			t := rep.GeneratedAt
			resp.LastVerifyAt = &t
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// docSummary is one row of GET /api/docs.
type docSummary struct {
	Slug             string `json:"slug"`
	Title            string `json:"title"`
	Kind             string `json:"kind"`
	Parent           string `json:"parent,omitempty"`
	Baseline         int    `json:"baseline,omitempty"`
	Latest           int    `json:"latest,omitempty"`
	LatestStatus     string `json:"latest_status,omitempty"`
	LinkSetK         int    `json:"link_set_k,omitempty"`
	LinkSetStatus    string `json:"link_set_status,omitempty"`
	RequirementCount int    `json:"requirement_count"`
	// HasDrift is true when the last cached verify report found a
	// changed, moved, missing, partial or not_implemented requirement
	// in this doc -- the doc map's (U6) only use for it. False (not
	// just absent) when verify has never run, since the map can't
	// claim drift it hasn't checked.
	HasDrift bool `json:"has_drift,omitempty"`
}

// needsDecisionStates are the ReqStates that mean a person has
// something to act on: real drift (changed/moved/missing) and a
// linking agent's own on-record admission of a gap (partial/
// not_implemented). Shared by listDocs' HasDrift and the Today
// screen's card filter so the two can't drift apart from each other.
var needsDecisionStates = map[drift.ReqState]bool{
	drift.ReqChanged:        true,
	drift.ReqMoved:          true,
	drift.ReqMissing:        true,
	drift.ReqPartial:        true,
	drift.ReqNotImplemented: true,
}

func (a *api) listDocs(w http.ResponseWriter, r *http.Request) {
	docs, err := a.st.Docs()
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	drifting := map[string]bool{}
	var rep drift.Report
	if hit, err := a.st.ReadCache("last-verify.json", &rep); err == nil && hit {
		for _, dr := range rep.Docs {
			for _, rr := range dr.Requirements {
				if needsDecisionStates[rr.State] {
					drifting[dr.Doc] = true
				}
			}
		}
	}
	out := make([]docSummary, 0, len(docs))
	for _, d := range docs {
		s := docSummary{Slug: d.Slug, Title: d.Title, Kind: d.Kind, Parent: d.Parent, HasDrift: drifting[d.Slug]}
		if b := d.Baseline(); b != nil {
			s.Baseline = b.N
			if reqs, err := a.st.Requirements(d.Slug, b.N); err == nil {
				s.RequirementCount = len(reqs)
			}
		}
		if l := d.Latest(); l != nil {
			s.Latest = l.N
			if l.Status != store.Approved {
				s.LatestStatus = string(l.Status)
			}
		}
		if ls := d.LatestLinkSet(); ls != nil && ls.Status != store.LinkApproved {
			s.LinkSetK, s.LinkSetStatus = ls.K, string(ls.Status)
		}
		out = append(out, s)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) getDoc(w http.ResponseWriter, r *http.Request) {
	d, err := a.st.Doc(r.PathValue("doc"))
	if err != nil {
		a.fail(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type versionDetail struct {
	V            int                 `json:"v"`
	Status       store.Status        `json:"status"`
	Requirements []store.Requirement `json:"requirements"`
	Source       string              `json:"source"`
}

func (a *api) getVersion(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("doc")
	d, err := a.st.Doc(slug)
	if err != nil {
		a.fail(w, err, http.StatusBadRequest)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "version must be a number")
		return
	}
	v := d.Version(n)
	if n == 0 {
		v = d.Latest()
	}
	if v == nil {
		writeError(w, http.StatusNotFound, slug+" has no such version")
		return
	}
	reqs, err := a.st.Requirements(slug, v.N)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	src, err := a.st.Source(v.Source)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, versionDetail{V: v.N, Status: v.Status, Requirements: reqs, Source: string(src)})
}

func (a *api) getDiff(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("doc")
	d, err := a.st.Doc(slug)
	if err != nil {
		a.fail(w, err, http.StatusBadRequest)
		return
	}
	fromStr, toStr := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	var vA, vB *store.Version
	switch {
	case fromStr == "" && toStr == "":
		if len(d.Versions) < 2 {
			writeError(w, http.StatusBadRequest, slug+" has only one version; nothing to diff yet")
			return
		}
		vA, vB = &d.Versions[len(d.Versions)-2], d.Latest()
	case fromStr == "":
		vA = d.Baseline()
		if vA == nil {
			writeError(w, http.StatusBadRequest, slug+" has no approved baseline yet")
			return
		}
		vB, err = parseVersion(d, toStr)
	default:
		vA, err = parseVersion(d, fromStr)
		if err == nil {
			vB, err = parseVersion(d, toStr)
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	reqsA, err := a.st.Requirements(slug, vA.N)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	reqsB, err := a.st.Requirements(slug, vB.N)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, tag.Diff(reqsA, reqsB))
}

func parseVersion(d *store.Doc, s string) (*store.Version, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil, errors.New(s + " is not a version number")
	}
	if v := d.Version(n); v != nil {
		return v, nil
	}
	return nil, errors.New(d.Slug + " has no such version")
}

type linkSetDetail struct {
	store.LinkSetMeta
	Items []store.LinkItem `json:"items"`
}

func (a *api) getLinkSet(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("doc")
	k, err := strconv.Atoi(r.PathValue("k"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "link set number must be a number")
		return
	}
	d, err := a.st.Doc(slug)
	if err != nil {
		a.fail(w, err, http.StatusBadRequest)
		return
	}
	var meta *store.LinkSetMeta
	for i := range d.LinkSets {
		if d.LinkSets[i].K == k {
			meta = &d.LinkSets[i]
			break
		}
	}
	var items []store.LinkItem
	if meta != nil {
		items, err = a.st.LinkItems(slug, k)
	} else if slug == store.PulledDoc {
		if meta, items, err = linkfile.Approved(a.st, d); meta != nil && meta.K != k {
			meta = nil
		}
	}
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	if meta == nil {
		writeError(w, http.StatusNotFound, slug+" has no link set with that number")
		return
	}
	writeJSON(w, http.StatusOK, linkSetDetail{LinkSetMeta: *meta, Items: items})
}

// exportItem is one requirement plus its link, for U7's implementation
// spec view -- the same merge `specpin export` does between
// Requirements and the approved link set's Items, by requirement ID.
type exportItem struct {
	store.Requirement
	Status  string            `json:"status"` // one of store.LinkStatus's values, or "unlinked"
	How     string            `json:"how,omitempty"`
	Symbols []store.SymbolRef `json:"symbols,omitempty"`
}

type exportView struct {
	Doc           string       `json:"doc"`
	Title         string       `json:"title"`
	DocVersion    int          `json:"doc_version"`
	LinkSetK      int          `json:"link_set_k,omitempty"`
	LinkSetStatus string       `json:"link_set_status,omitempty"`
	Items         []exportItem `json:"items"`
}

func (a *api) getExport(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("doc")
	d, err := a.st.Doc(slug)
	if err != nil {
		a.fail(w, err, http.StatusBadRequest)
		return
	}
	baseline := d.Baseline()
	if baseline == nil {
		writeError(w, http.StatusConflict, slug+" has no approved version yet")
		return
	}
	reqs, err := a.st.Requirements(slug, baseline.N)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	ls, items, err := linkfile.Approved(a.st, d)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	byReq := map[string]store.LinkItem{}
	for _, it := range items {
		byReq[it.Req] = it
	}
	resp := exportView{Doc: slug, Title: d.Title, DocVersion: baseline.N}
	if ls != nil {
		resp.LinkSetK, resp.LinkSetStatus = ls.K, string(ls.Status)
	}
	for _, req := range reqs {
		item := exportItem{Requirement: req, Status: "unlinked"}
		if it, ok := byReq[req.ID]; ok {
			item.Status, item.How, item.Symbols = string(it.Status), it.How, it.Symbols
		}
		resp.Items = append(resp.Items, item)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *api) getVerify(w http.ResponseWriter, r *http.Request) {
	var rep drift.Report
	hit, err := a.st.ReadCache("last-verify.json", &rep)
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	if !hit {
		writeError(w, http.StatusNotFound, "verify has never been run; POST /api/verify or run `specpin verify`")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (a *api) postVerify(w http.ResponseWriter, r *http.Request) {
	rep, err := a.runVerify()
	if err != nil {
		a.fail(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// runVerify is GET/POST /api/verify's and the job system's shared
// path: build the report, stamp it the same way cmdVerify does, cache
// it, return it.
func (a *api) runVerify() (*drift.Report, error) {
	rep, err := drift.Verify(a.st, a.st.Root)
	if err != nil {
		return nil, err
	}
	rep.GeneratedAt = a.now().UTC()
	// gitx state (Commit/Dirty) is cosmetic on the report and not worth
	// failing the whole request over; best effort only.
	return rep, a.st.WriteCache("last-verify.json", rep)
}

type approveRequest struct {
	AcceptRenumbers bool `json:"accept_renumbers"`
}

func (a *api) postApprove(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("doc")
	var body approveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	commit := gitx.Head(a.st.Root)
	v, err := tag.Approve(a.st, slug, commit, body.AcceptRenumbers, false, a.now())
	if err != nil {
		a.fail(w, err, http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *api) postApproveLinks(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("doc")
	ls, err := link.ApproveLinks(a.st, slug, false, a.now())
	if err != nil {
		a.fail(w, err, http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, ls)
}

func (a *api) getDriftCode(w http.ResponseWriter, r *http.Request) {
	slug, id := r.PathValue("doc"), r.PathValue("id")
	cmp, err := drift.BuildCodeComparison(a.st, a.st.Root, slug, id)
	if err != nil {
		a.fail(w, err, http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, cmp)
}

type noteRequest struct {
	Note string `json:"note"`
}

func (a *api) postAck(w http.ResponseWriter, r *http.Request) {
	slug, id := r.PathValue("doc"), r.PathValue("id")
	var body noteRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	ls, err := drift.Ack(a.st, slug, id, body.Note, false, a.now())
	if err != nil {
		a.fail(w, err, http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, ls)
}

func (a *api) postFix(w http.ResponseWriter, r *http.Request) {
	slug, id := r.PathValue("doc"), r.PathValue("id")
	var body noteRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := drift.Fix(a.st, slug, id, body.Note, a.now()); err != nil {
		a.fail(w, err, http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
