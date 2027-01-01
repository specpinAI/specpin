// SpecPin local UI. Plain JS, no build step, no external requests --
// everything this page needs is served by the same Go process.
(function () {
  "use strict";

  var params = new URLSearchParams(window.location.search);
  var urlToken = params.get("t");
  if (urlToken) {
    window.sessionStorage.setItem("specpinToken", urlToken);
    // Drop the token from the visible URL so it doesn't end up in
    // browser history or get shared by accident.
    params.delete("t");
    var clean = window.location.pathname + (params.toString() ? "?" + params.toString() : "") + window.location.hash;
    window.history.replaceState(null, "", clean);
  }

  function apiToken() {
    return window.sessionStorage.getItem("specpinToken") || "";
  }

  // api fetches path under /api/, with the token header attached.
  function api(path, opts) {
    opts = opts || {};
    opts.headers = Object.assign({}, opts.headers, { "X-SpecPin-Token": apiToken() });
    return fetch(path, opts);
  }

  function postJSON(path, body) {
    return api(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body || {}),
    });
  }

  function esc(s) {
    var d = document.createElement("div");
    d.textContent = s == null ? "" : String(s);
    return d.innerHTML;
  }

  // bareName returns id without its package or receiver type, e.g.
  // "example.com/app/otp.codeTTL" -> "codeTTL" -- mirrors cmd/specpin's
  // symbolTail, so a changed reference is named the same short way the
  // CLI names it.
  function bareName(id) {
    var dot = (id || "").lastIndexOf(".");
    return dot >= 0 ? id.slice(dot + 1) : id;
  }

  // relDate renders an ISO timestamp the same plain way the CLI does:
  // just a readable local date, nothing fancier needed here.
  function relDate(iso) {
    if (!iso) return "";
    var d = new Date(iso);
    return d.toLocaleString();
  }

  var view = document.getElementById("view");

  function setView(html) {
    view.innerHTML = html;
  }

  // ---- Today screen ----

  function stateLabel(s) {
    return {
      changed: "Changed", moved: "Moved", missing: "Missing",
      partial: "Partial", not_implemented: "Not implemented",
      needs_recheck: "Needs recheck", approved: "Approved",
    }[s] || s;
  }

  // NEEDS_DECISION_STATES mirrors the Go side's needsDecisionStates
  // (internal/ui/api.go) -- real drift (changed/moved/missing) and a
  // linking agent's own on-record admission of a gap (partial/
  // not_implemented), which field-testing against a real repo found
  // was silently invisible here: an unchanged "partial" link read as a
  // plain match, and "not_implemented" was indistinguishable from
  // never having been linked at all.
  var NEEDS_DECISION_STATES = { changed: true, moved: true, missing: true, partial: true, not_implemented: true };

  function driftCard(doc, req) {
    var built = req.explanation ? esc(req.explanation.built) : esc(req.how || "Not explained yet.");
    var sym = (req.symbols || []).find(function (s) { return s.state !== "ok"; }) || (req.symbols || [])[0];
    var commit = sym && sym.commits && sym.commits.length ? sym.commits[0] : null;
    var symLine = sym && sym.sub_lines ? sym.sub_lines[0] : (sym && sym.lines ? sym.lines[0] : "");
    var meta = sym
      ? (sym.parse_error
          ? esc(sym.parse_error) + " (shown as missing because this file doesn't parse right now, not because it was deleted)"
          : '<span class="mono">' + esc(sym.file) + ":" + symLine + "</span>" +
            (commit && commit.sha ? ", changed in <span class=\"mono\">" + esc(commit.sha.slice(0, 7)) + "</span> by " + esc(commit.author) : "") +
            (sym.changed_refs && sym.changed_refs.length
              ? " &mdash; " + esc(sym.changed_refs.map(bareName).join(", ")) + " changed, not " + esc(bareName(sym.id)) + " itself"
              : ""))
      : "no linked symbol";
    if (req.relink_hint) {
      meta += ' &mdash; code near this changed since it was linked; run <code>specpin relink ' + esc(doc.doc) + ' ' + esc(req.id) + '</code> to check if it’s done now';
    }

    return (
      '<div class="card" data-doc="' + esc(doc.doc) + '" data-req="' + esc(req.id) + '">' +
        '<div class="card-head">' +
          '<span class="card-title">' + esc(doc.title) + " &middot; " + esc(req.id) + "</span>" +
          '<span class="state-badge state-' + esc(req.state) + '">' + stateLabel(req.state) + "</span>" +
        "</div>" +
        '<div class="compare">' +
          '<div class="compare-col agreed"><div class="label">Agreed</div><div class="text">' + esc(req.text) + "</div></div>" +
          '<div class="compare-col built"><div class="label">Built</div><div class="text">' + built + "</div></div>" +
        "</div>" +
        '<div class="meta-line">' + meta + "</div>" +
        '<div class="card-actions">' +
          '<button class="btn-ack">Ack, it still matches</button>' +
          '<button class="btn-fix">Mark fix needed</button>' +
          '<a class="btn btn-proof" href="#drift/' + esc(doc.doc) + "/" + esc(req.id) + '">See the proof</a>' +
        "</div>" +
      "</div>"
    );
  }

  function docsTable(docs) {
    if (!docs.length) {
      return '<div class="empty-state">No docs yet. Bring one in with <code>specpin import &lt;file&gt;</code>.</div>';
    }
    var rows = docs.map(function (d) {
      var baseline = d.baseline ? "v" + d.baseline : "none yet";
      var draft = "";
      if (d.latest_status) draft += '<span class="tag">v' + d.latest + " " + esc(d.latest_status) + "</span> ";
      if (d.link_set_status) draft += '<span class="tag">l' + d.link_set_k + " " + esc(d.link_set_status) + "</span>";
      return (
        '<tr><td><a href="#docs/' + esc(d.slug) + '">' + esc(d.title) + "</a></td><td>" + baseline + "</td><td>" + d.requirement_count +
        "</td><td>" + (draft || "&ndash;") + "</td></tr>"
      );
    }).join("");
    return (
      "<table><thead><tr><th>Doc</th><th>Baseline</th><th>Requirements</th><th>Waiting on you</th></tr></thead>" +
      "<tbody>" + rows + "</tbody></table>"
    );
  }

  function wireCardActions() {
    view.querySelectorAll(".btn-ack").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var card = btn.closest(".card");
        var note = window.prompt("Note for this ack (optional):", "") || "";
        postJSON("/api/drift/" + encodeURIComponent(card.dataset.doc) + "/" + encodeURIComponent(card.dataset.req) + "/ack", { note: note })
          .then(function (r) {
            if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
            return loadToday();
          })
          .catch(function (e) { window.alert("Could not ack: " + e.message); });
      });
    });
    view.querySelectorAll(".btn-fix").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var card = btn.closest(".card");
        var note = window.prompt("What needs to change back?", "") || "";
        postJSON("/api/drift/" + encodeURIComponent(card.dataset.doc) + "/" + encodeURIComponent(card.dataset.req) + "/fix", { note: note })
          .then(function (r) {
            if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
            return loadToday();
          })
          .catch(function (e) { window.alert("Could not mark fix needed: " + e.message); });
      });
    });
  }

  function renderToday(summary, docs, verify, verifyMissing) {
    var count = summary.needs_decision || 0;
    var headline = count === 0
      ? "Nothing needs a decision right now."
      : count + " requirement" + (count === 1 ? "" : "s") + " need" + (count === 1 ? "s" : "") + " a decision.";

    var cardsHTML = "";
    var blameNotesHTML = "";
    if (verifyMissing) {
      cardsHTML = '<div class="empty-state">Verify has never been run. Click "Run check" to see where things stand.</div>';
    } else if (verify) {
      var cards = [];
      var blameNotes = [];
      (verify.docs || []).forEach(function (d) {
        if (d.blame_unavailable) {
          blameNotes.push('<p class="subtitle">' + esc(d.title) + ": " + esc(d.blame_unavailable) + "</p>");
        }
        (d.requirements || []).forEach(function (r) {
          if (NEEDS_DECISION_STATES[r.state]) {
            cards.push(driftCard(d, r));
          }
        });
      });
      cardsHTML = cards.length ? cards.join("") : '<div class="empty-state">Everything checked matches what was agreed.</div>';
      blameNotesHTML = blameNotes.join("");
    }

    setView(
      '<div class="today-header"><h1>Today</h1><button id="run-check" class="primary">Run check</button></div>' +
      '<p class="subtitle">' + esc(headline) +
        (summary.last_verify_at ? " Last checked " + esc(relDate(summary.last_verify_at)) + "." : "") +
      "</p>" + blameNotesHTML +
      "<h2>Needs a decision</h2>" + cardsHTML +
      "<h2>Docs</h2>" + docsTable(docs)
    );

    document.getElementById("run-check").addEventListener("click", function () {
      var btn = document.getElementById("run-check");
      btn.disabled = true;
      btn.textContent = "Checking…";
      postJSON("/api/verify", {})
        .then(function (r) {
          if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
          return loadToday();
        })
        .catch(function (e) { window.alert("Verify failed: " + e.message); })
        .finally(function () {
          var b = document.getElementById("run-check");
          if (b) { b.disabled = false; b.textContent = "Run check"; }
        });
    });
    wireCardActions();
  }

  function loadToday() {
    return Promise.all([
      api("/api/summary").then(function (r) { return r.json(); }),
      api("/api/docs").then(function (r) { return r.json(); }),
      api("/api/verify").then(function (r) {
        if (r.status === 404) return { missing: true };
        return r.json();
      }),
    ]).then(function (results) {
      var summary = results[0], docs = results[1], verifyResult = results[2];
      if (verifyResult && verifyResult.missing) {
        renderToday(summary, docs, null, true);
      } else {
        renderToday(summary, docs, verifyResult, false);
      }
    }).catch(function (e) {
      setView('<div class="empty-state">Could not load Today: ' + esc(e.message) + "</div>");
    });
  }

  // ---- Docs list ----

  function loadDocsList() {
    api("/api/docs").then(function (r) { return r.json(); }).then(function (docs) {
      setView(
        '<div class="today-header"><h1>Docs</h1></div>' +
        '<p class="subtitle">Every doc SpecPin knows about, with its approved baseline.</p>' +
        docsTable(docs)
      );
    }).catch(function (e) {
      setView('<div class="empty-state">Could not load docs: ' + esc(e.message) + "</div>");
    });
  }

  // ---- Doc map ----

  var DOC_MAP_LANES = ["roadmap", "functional", "design", "limits", "other"];
  var DOC_MAP_LANE_LABELS = { roadmap: "Roadmap", functional: "Functional", design: "Design", limits: "Limits", other: "Other" };

  function laneFor(kind) {
    return DOC_MAP_LANES.indexOf(kind) >= 0 ? kind : "other";
  }

  // depthOf walks d's parent chain, stopping at a missing parent or a
  // repeat (store.SetParent already refuses to save a cycle, but the
  // UI's own walk stays defensive rather than trusting that forever).
  function depthOf(slug, byslug, seen) {
    var d = byslug[slug];
    if (!d || !d.parent || !byslug[d.parent] || seen[slug]) return 0;
    seen[slug] = true;
    return 1 + depthOf(d.parent, byslug, seen);
  }

  // descendantCounts returns, for every slug, how many docs sit below
  // it (any depth), by walking each doc's ancestor chain and crediting
  // every ancestor along the way.
  function descendantCounts(docs, byslug) {
    var counts = {};
    docs.forEach(function (d) { counts[d.slug] = 0; });
    docs.forEach(function (d) {
      var seen = {};
      var cur = d.parent;
      while (cur && byslug[cur] && !seen[cur]) {
        seen[cur] = true;
        counts[cur] = (counts[cur] || 0) + 1;
        cur = byslug[cur].parent;
      }
    });
    return counts;
  }

  var SVG_NS = "http://www.w3.org/2000/svg";

  // renderDocMap builds the map with real DOM nodes rather than an
  // HTML string, and positions each box by setting individual style
  // properties (el.style.left = ...) rather than an inline style=""
  // attribute. That distinction matters here: U1's CSP is
  // "default-src 'self'" with no style-src, which per spec makes
  // style-src fall back to default-src -- 'self' with no
  // 'unsafe-inline' -- so the browser silently drops every inline
  // style="" attribute and every el.style.cssText assignment, but
  // leaves individual CSSOM property sets alone. The first version of
  // this screen used style="left:...px;..." strings and every box
  // silently collapsed onto the same spot; this was caught by
  // rendering it in a real browser and reading getBoundingClientRect,
  // not by any unit test, since no test here drives a real CSP-
  // enforcing browser.
  function renderDocMap(root, docs) {
    if (docs.length === 0) {
      root.innerHTML = '<div class="empty-state">No docs yet. Import one: <code>specpin import &lt;file&gt; --doc &lt;slug&gt;</code></div>';
      return;
    }
    var byslug = {};
    docs.forEach(function (d) { byslug[d.slug] = d; });
    var counts = descendantCounts(docs, byslug);

    var laneW = 220, boxW = 184, boxH = 56, levelH = 96, tieGap = 68, marginTop = 24;
    var lanes = {};
    DOC_MAP_LANES.forEach(function (k) { lanes[k] = []; });
    docs.forEach(function (d) {
      var depth = depthOf(d.slug, byslug, {});
      lanes[laneFor(d.kind)].push({ doc: d, depth: depth });
    });

    var pos = {}; // slug -> {x, y}
    var maxY = marginTop;
    DOC_MAP_LANES.forEach(function (lane, laneIdx) {
      var byDepth = {};
      lanes[lane].forEach(function (e) { (byDepth[e.depth] = byDepth[e.depth] || []).push(e); });
      Object.keys(byDepth).forEach(function (depthKey) {
        var depth = parseInt(depthKey, 10);
        var group = byDepth[depth].sort(function (a, b) { return a.doc.slug < b.doc.slug ? -1 : 1; });
        group.forEach(function (e, tie) {
          var x = laneIdx * laneW + 18;
          var y = marginTop + depth * levelH + tie * tieGap;
          pos[e.doc.slug] = { x: x, y: y };
          maxY = Math.max(maxY, y + boxH);
        });
      });
    });

    var width = DOC_MAP_LANES.length * laneW;
    var height = maxY + 24;

    root.innerHTML = "";
    var map = document.createElement("div");
    map.className = "docmap";
    map.style.width = width + "px";
    map.style.height = (height + 32) + "px";

    DOC_MAP_LANES.forEach(function (lane, i) {
      var head = document.createElement("div");
      head.className = "docmap-lane-head";
      head.style.left = (i * laneW) + "px";
      head.style.width = laneW + "px";
      head.textContent = DOC_MAP_LANE_LABELS[lane];
      map.appendChild(head);
    });

    var canvas = document.createElement("div");
    canvas.className = "docmap-canvas";
    canvas.style.top = "32px";
    canvas.style.width = width + "px";
    canvas.style.height = height + "px";

    var svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("class", "docmap-lines");
    svg.setAttribute("width", width);
    svg.setAttribute("height", height);
    var defs = document.createElementNS(SVG_NS, "defs");
    var marker = document.createElementNS(SVG_NS, "marker");
    marker.setAttribute("id", "docmap-arrow");
    marker.setAttribute("viewBox", "0 0 8 8");
    marker.setAttribute("refX", "7");
    marker.setAttribute("refY", "4");
    marker.setAttribute("markerWidth", "7");
    marker.setAttribute("markerHeight", "7");
    marker.setAttribute("orient", "auto-start-reverse");
    var arrowPath = document.createElementNS(SVG_NS, "path");
    arrowPath.setAttribute("d", "M0,0 L8,4 L0,8 z");
    marker.appendChild(arrowPath);
    defs.appendChild(marker);
    svg.appendChild(defs);

    docs.forEach(function (d) {
      if (!d.parent || !pos[d.parent]) return;
      var c = pos[d.slug], p = pos[d.parent];
      var line = document.createElementNS(SVG_NS, "line");
      line.setAttribute("x1", p.x + boxW / 2);
      line.setAttribute("y1", p.y + boxH);
      line.setAttribute("x2", c.x + boxW / 2);
      line.setAttribute("y2", c.y);
      line.setAttribute("marker-end", "url(#docmap-arrow)");
      svg.appendChild(line);
    });
    canvas.appendChild(svg);

    var info = document.getElementById("docmap-info");
    docs.forEach(function (d) {
      var p = pos[d.slug];
      var box = document.createElement("div");
      box.className = "doc-box" + (d.has_drift ? " drift" : "") + (!d.baseline ? " no-baseline" : "");
      box.style.left = p.x + "px";
      box.style.top = p.y + "px";
      box.style.width = boxW + "px";
      box.style.height = boxH + "px";

      var a = document.createElement("a");
      a.href = "#docs/" + encodeURIComponent(d.slug);
      a.textContent = d.title;
      box.appendChild(a);

      var sub = document.createElement("div");
      sub.className = "doc-box-sub";
      sub.textContent = d.baseline ? "v" + d.baseline : "no approved version";
      box.appendChild(sub);

      var n = counts[d.slug] || 0;
      box.addEventListener("click", function (e) {
        if (e.target.tagName === "A") return; // let the title link navigate
        if (info) info.textContent = n + (n === 1 ? " doc sits" : " docs sit") + " below " + d.slug + ".";
      });

      canvas.appendChild(box);
    });

    map.appendChild(canvas);
    root.appendChild(map);
  }

  function loadDocMap() {
    api("/api/docs").then(function (r) { return r.json(); }).then(function (docs) {
      setView(
        '<div class="today-header"><h1>Doc map</h1></div>' +
        '<p id="docmap-info" class="subtitle">Click a doc to see how many docs sit below it.</p>' +
        '<div id="docmap-root"></div>'
      );
      renderDocMap(document.getElementById("docmap-root"), docs);
    }).catch(function (e) {
      setView('<div class="empty-state">Could not load the doc map: ' + esc(e.message) + "</div>");
    });
  }

  // ---- Doc detail ----

  // highlightSource wraps each requirement's quote, found verbatim in
  // source (SpecPin never saves a requirement whose quote doesn't
  // appear in the doc exactly), in a <mark> with its ID shown just
  // before it. A quote SpecPin can't find (should not happen) is
  // silently skipped rather than breaking the whole page.
  function highlightSource(source, reqs) {
    var spans = [];
    reqs.forEach(function (r) {
      if (!r.quote) return;
      var at = source.indexOf(r.quote);
      if (at < 0) return;
      spans.push({ start: at, end: at + r.quote.length, id: r.id });
    });
    spans.sort(function (a, b) { return a.start - b.start; });

    var out = [];
    var pos = 0;
    spans.forEach(function (s) {
      if (s.start < pos) return; // overlapping quote; keep the earlier one
      out.push(esc(source.slice(pos, s.start)));
      out.push('<span class="req-id">' + esc(s.id) + "</span>");
      out.push("<mark>" + esc(source.slice(s.start, s.end)) + "</mark>");
      pos = s.end;
    });
    out.push(esc(source.slice(pos)));
    return out.join("");
  }

  function versionList(slug, versions, current) {
    var items = versions.slice().reverse().map(function (v) {
      var sub = v.status === "approved"
        ? "Approved" + (v.approved_by ? " by " + esc(v.approved_by) : "") + (v.approved_at ? " on " + esc(relDate(v.approved_at)) : "")
        : v.status === "tagged" ? "Tagged, waiting for approval"
        : "Imported, not tagged yet";
      var cls = v.v === current ? ' class="active"' : "";
      return (
        '<li><a href="#docs/' + esc(slug) + "?v=" + v.v + '"' + cls + '>v' + v.v + " &mdash; " + sub + "</a></li>"
      );
    }).join("");
    return '<ul class="version-list">' + items + "</ul>";
  }

  function wireDocActions(slug) {
    var approveBtn = document.getElementById("doc-approve");
    if (approveBtn) {
      approveBtn.addEventListener("click", function () {
        approveBtn.disabled = true;
        postJSON("/api/docs/" + encodeURIComponent(slug) + "/approve", { accept_renumbers: false })
          .then(function (r) {
            if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
            return loadDocDetail(slug, {});
          })
          .catch(function (e) { window.alert("Could not approve: " + e.message); approveBtn.disabled = false; });
      });
    }
    var tagBtn = document.getElementById("doc-tag");
    if (tagBtn) {
      tagBtn.addEventListener("click", function () { runAgentJob(tagBtn, "tag", slug, "", function () { loadDocDetail(slug, {}); }); });
    }
    var linkApproveBtn = document.getElementById("doc-approve-links");
    if (linkApproveBtn) {
      linkApproveBtn.addEventListener("click", function () {
        linkApproveBtn.disabled = true;
        postJSON("/api/docs/" + encodeURIComponent(slug) + "/links/approve", {})
          .then(function (r) {
            if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
            return loadDocDetail(slug, {});
          })
          .catch(function (e) { window.alert("Could not approve links: " + e.message); linkApproveBtn.disabled = false; });
      });
    }
  }

  // readSSE consumes a GET /api/.../events stream via fetch rather
  // than the built-in EventSource, which cannot send a custom header
  // at all -- and the token is a header, on every /api/ request, with
  // no query-string fallback, so EventSource simply can't authenticate
  // against this API. onEvent(type, parsedData) runs per SSE message.
  function readSSE(url, onEvent) {
    return api(url).then(function (r) {
      if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
      var reader = r.body.getReader();
      var decoder = new TextDecoder();
      var buf = "";
      function pump() {
        return reader.read().then(function (res) {
          if (res.done) return;
          buf += decoder.decode(res.value, { stream: true });
          var chunks = buf.split("\n\n");
          buf = chunks.pop();
          chunks.forEach(function (chunk) {
            var type = "message", data = "";
            chunk.split("\n").forEach(function (line) {
              if (line.indexOf("event:") === 0) type = line.slice(6).trim();
              else if (line.indexOf("data:") === 0) data = line.slice(5).trim();
            });
            if (data) {
              var parsed = {};
              try { parsed = JSON.parse(data); } catch (e) {}
              onEvent(type, parsed);
            }
          });
          return pump();
        });
      }
      return pump();
    });
  }

  // runAgentJob starts a job, streams its progress into btn's own
  // label, and calls done() once it finishes either way.
  function runAgentJob(btn, kind, doc, id, done) {
    btn.disabled = true;
    var original = btn.textContent;
    postJSON("/api/jobs", { kind: kind, doc: doc, id: id || undefined })
      .then(function (r) {
        if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
        return r.json();
      })
      .then(function (j) {
        return readSSE("/api/jobs/" + encodeURIComponent(j.job) + "/events", function (type, data) {
          if (type === "progress") {
            btn.textContent = data.message || "Working…";
          } else if (type === "error") {
            window.alert(kind + " failed: " + (data.message || "unknown error"));
          }
        });
      })
      .then(function () { done(); })
      .catch(function (e) { window.alert("Could not run " + kind + ": " + e.message); })
      .finally(function () { btn.disabled = false; btn.textContent = original; });
  }

  function changeKindLabel(k) {
    return { added: "Added", changed: "Changed", removed: "Removed", same: "Unchanged" }[k] || k;
  }

  function changesList(changes) {
    var interesting = (changes || []).filter(function (c) { return c.kind !== "same"; });
    if (!interesting.length) {
      return '<div class="empty-state">No changes between these two versions.</div>';
    }
    return (
      '<ul class="change-list">' +
      interesting.map(function (c) {
        var req = c.new || c.old;
        var text = c.kind === "removed" ? esc(c.old.text) : esc(c.new.text);
        return (
          '<li><span class="tag">' + changeKindLabel(c.kind) + "</span> <b>" + esc(req.id) + "</b>: " + text + "</li>"
        );
      }).join("") +
      "</ul>"
    );
  }

  function loadDocDetail(slug, opts) {
    Promise.all([
      api("/api/docs/" + encodeURIComponent(slug)).then(function (r) {
        if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
        return r.json();
      }),
    ]).then(function (results) {
      var doc = results[0];
      var versions = doc.versions || [];
      if (!versions.length) {
        setView(
          '<div class="crumbs"><a href="#docs">Docs</a> / ' + esc(doc.title) + "</div>" +
          "<h1>" + esc(doc.title) + "</h1>" +
          '<div class="empty-state">This doc has been imported but never tagged. Run <code>specpin tag ' + esc(slug) + '</code>.</div>'
        );
        return;
      }
      var current = opts.v || versions[versions.length - 1].v;
      var v = versions.find(function (x) { return x.v === current; }) || versions[versions.length - 1];
      var vIndex = versions.indexOf(v);
      var prev = vIndex > 0 ? versions[vIndex - 1] : null;

      var mainContent = opts.cmp && prev
        ? api("/api/docs/" + encodeURIComponent(slug) + "/diff?from=" + prev.v + "&to=" + v.v)
            .then(function (r) { return r.json(); })
            .then(function (changes) {
              return '<h2>Changes from v' + prev.v + " to v" + v.v + "</h2>" + changesList(changes);
            })
        : api("/api/docs/" + encodeURIComponent(slug) + "/v/" + v.v).then(function (r) { return r.json(); }).then(function (vd) {
            return "<h2>v" + v.v + " source</h2><pre>" + highlightSource(vd.source || "", vd.requirements || []) + "</pre>";
          });

      return mainContent.then(function (bodyHTML) {
        var baselineLine = "";
        var baseline = versions.find(function (x) { return x.status === "approved"; });
        if (baseline) {
          baselineLine = '<div class="base-bar">Baseline is v' + baseline.v + (baseline.approved_by ? " by " + esc(baseline.approved_by) : "") + ".</div>";
        } else {
          baselineLine = '<div class="empty-state">No approved version yet. Tag it, then run <code>specpin approve ' + esc(slug) + '</code>.</div>';
        }
        if (baseline && !(doc.linksets || []).length) {
          baselineLine += '<div class="empty-state">Not linked to code yet. Run <code>specpin link ' + esc(slug) + '</code>.</div>';
        }

        var actions = "";
        if (v.status === "imported") {
          actions = '<button id="doc-tag" class="primary">Tag with the agent</button>';
        } else if (v.status === "tagged") {
          actions = '<button id="doc-approve" class="primary">Approve v' + v.v + "</button>";
        }
        var latestLS = (doc.linksets || [])[((doc.linksets || []).length - 1)];
        if (latestLS && latestLS.status === "proposed") {
          actions += ' <button id="doc-approve-links">Approve link set l' + latestLS.k + "</button>";
        }

        var cmpToggle = prev
          ? '<label class="toggle"><input type="checkbox" id="cmp-toggle"' + (opts.cmp ? " checked" : "") + '> Compare with the version before</label>'
          : "";

        var specLink = baseline
          ? ' <a class="btn" href="#spec/' + encodeURIComponent(slug) + '">Implementation spec</a>'
          : "";

        setView(
          '<div class="crumbs"><a href="#docs">Docs</a> / ' + esc(doc.title) + "</div>" +
          '<div class="today-header"><h1>' + esc(doc.title) + "</h1>" + (actions || specLink ? '<div class="card-actions">' + actions + specLink + "</div>" : "") + "</div>" +
          baselineLine +
          '<div class="doc-layout">' +
            '<div class="card doc-source">' + cmpToggle + bodyHTML + "</div>" +
            '<div class="card doc-versions">' +
              "<h2>Versions</h2>" +
              versionList(slug, versions, v.v) +
            "</div>" +
          "</div>"
        );
        wireDocActions(slug);
        var cmpBox = document.getElementById("cmp-toggle");
        if (cmpBox) {
          cmpBox.addEventListener("change", function () {
            window.location.hash = "#docs/" + encodeURIComponent(slug) + "?v=" + v.v + (cmpBox.checked ? "&cmp=1" : "");
          });
        }
      });
    }).catch(function (e) {
      setView('<div class="empty-state">Could not load this doc: ' + esc(e.message) + "</div>");
    });
  }

  // ---- Drift proof ----

  // diffLines is a small line-level LCS diff (the same idea `diff`
  // uses): good enough for a single symbol's code, which is never
  // more than a few dozen lines.
  function diffLines(oldLines, newLines) {
    var n = oldLines.length, m = newLines.length;
    var dp = [];
    for (var i = 0; i <= n; i++) dp.push(new Array(m + 1).fill(0));
    for (i = n - 1; i >= 0; i--) {
      for (var j = m - 1; j >= 0; j--) {
        dp[i][j] = oldLines[i] === newLines[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
      }
    }
    var oldOut = [], newOut = [];
    i = 0;
    var jj = 0;
    while (i < n && jj < m) {
      if (oldLines[i] === newLines[jj]) {
        oldOut.push({ text: oldLines[i], kind: "same" });
        newOut.push({ text: newLines[jj], kind: "same" });
        i++; jj++;
      } else if (dp[i + 1][jj] >= dp[i][jj + 1]) {
        oldOut.push({ text: oldLines[i], kind: "del" });
        i++;
      } else {
        newOut.push({ text: newLines[jj], kind: "add" });
        jj++;
      }
    }
    while (i < n) { oldOut.push({ text: oldLines[i], kind: "del" }); i++; }
    while (jj < m) { newOut.push({ text: newLines[jj], kind: "add" }); jj++; }
    return { old: oldOut, new: newOut };
  }

  function codeDiffHTML(oldCode, newCode) {
    var d = diffLines((oldCode || "").split("\n"), (newCode || "").split("\n"));
    function col(lines) {
      return lines.map(function (l) {
        var cls = l.kind === "same" ? "" : ' class="diff-' + l.kind + '"';
        return "<div" + cls + ">" + (esc(l.text) || "&nbsp;") + "</div>";
      }).join("");
    }
    return (
      '<div class="code-diff">' +
        '<div class="code-col mono">' + col(d.old) + "</div>" +
        '<div class="code-col mono">' + col(d.new) + "</div>" +
      "</div>"
    );
  }

  function loadDriftProof(slug, reqID) {
    api("/api/verify").then(function (r) {
      if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
      return r.json();
    }).then(function (rep) {
      var docRep = (rep.docs || []).find(function (d) { return d.doc === slug; });
      var req = docRep && (docRep.requirements || []).find(function (r) { return r.id === reqID; });
      if (!docRep || !req) throw new Error("no drift record for " + slug + " " + reqID + " -- run Run check first");
      renderDriftProof(slug, docRep, req);
    }).catch(function (e) {
      setView('<div class="empty-state">Could not load this: ' + esc(e.message) + "</div>");
    });
  }

  function renderDriftProof(slug, docRep, req) {
    var decideHTML;
    if (req.explanation) {
      var ex = req.explanation;
      decideHTML = (
        '<div class="compare">' +
          '<div class="compare-col agreed"><div class="label">Agreed</div><div class="text">' + esc(ex.agreed) + "</div></div>" +
          '<div class="compare-col built"><div class="label">Built</div><div class="text">' + esc(ex.built) + "</div></div>" +
        "</div>" +
        '<p class="why"><b>' + esc(ex.verdict) + ":</b> " + esc(ex.why) + (ex.cached ? ' <span class="tag">cached</span>' : "") + "</p>"
      );
    } else if ((req.state === "partial" || req.state === "not_implemented") && req.how) {
      // A partial or not_implemented requirement's own link already
      // says how (or how little) the code carries it, and -- unlike
      // changed/moved, where the link's "how" describes the code as it
      // was at link time, not the drift since -- nothing has to have
      // changed since linking for this gap to still be exactly true.
      // No agent call is needed just to show it.
      decideHTML = (
        '<div class="compare">' +
          '<div class="compare-col agreed"><div class="label">Agreed</div><div class="text">' + esc(req.text) + "</div></div>" +
          '<div class="compare-col built"><div class="label">Built</div><div class="text">' + esc(req.how) + "</div></div>" +
        "</div>" +
        '<button id="pf-explain">Explain this</button>'
      );
    } else {
      decideHTML = (
        '<div class="compare">' +
          '<div class="compare-col agreed"><div class="label">Agreed</div><div class="text">' + esc(req.text) + "</div></div>" +
          '<div class="compare-col built"><div class="label">Built</div><div class="text">Explanation not run yet.</div></div>' +
        "</div>" +
        '<button id="pf-explain">Explain this</button>'
      );
    }

    var commitItems = [];
    (req.symbols || []).forEach(function (s) {
      (s.commits || []).forEach(function (c) {
        commitItems.push(
          '<li><span class="mono">' + esc(s.file) + "</span> " +
          (c.sha
            ? '<span class="mono">' + esc(c.sha.slice(0, 7)) + "</span> by " + esc(c.author) + ": " + esc(c.subject)
            : "uncommitted changes") +
          (s.changed_refs && s.changed_refs.length
            ? " &mdash; " + esc(s.changed_refs.map(bareName).join(", ")) + " changed, not " + esc(bareName(s.id)) + " itself"
            : "") +
          "</li>"
        );
      });
    });

    setView(
      '<div class="crumbs"><a href="#docs/' + esc(slug) + '">' + esc(docRep.title) + "</a> / " + esc(req.id) + "</div>" +
      "<h1>" + esc(req.id) + " &middot; " + esc(req.state) + "</h1>" +
      (req.relink_hint
        ? '<p class="subtitle">Code near this changed since it was linked; run <code>specpin relink ' + esc(slug) + ' ' + esc(req.id) + '</code> to check if it’s done now.</p>'
        : "") +
      '<div class="card">' + decideHTML + "</div>" +
      "<h2>Commits</h2><ul class=\"commit-list\">" + (commitItems.join("") || "<li>No commits recorded.</li>") + "</ul>" +
      '<h2>Code</h2><div id="code-diff" class="card">Loading…</div>' +
      "<h2>Decide</h2>" +
      '<div class="card-actions">' +
        '<button id="pf-ack">Ack, it still matches</button>' +
        '<button id="pf-fix">Mark fix needed</button>' +
        '<button id="pf-plan">Change the plan</button>' +
      "</div>"
    );

    api("/api/drift/" + encodeURIComponent(slug) + "/" + encodeURIComponent(req.id) + "/code").then(function (r) {
      if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
      return r.json();
    }).then(function (code) {
      document.getElementById("code-diff").innerHTML = codeDiffHTML(code.old, code.new);
    }).catch(function (e) {
      document.getElementById("code-diff").innerHTML = '<div class="empty-state">Could not load code: ' + esc(e.message) + "</div>";
    });

    var explainBtn = document.getElementById("pf-explain");
    if (explainBtn) {
      explainBtn.addEventListener("click", function () {
        runAgentJob(explainBtn, "explain", slug, req.id, function () { loadDriftProof(slug, req.id); });
      });
    }
    document.getElementById("pf-ack").addEventListener("click", function () {
      var note = window.prompt("Note for this ack (optional):", "") || "";
      postJSON("/api/drift/" + encodeURIComponent(slug) + "/" + encodeURIComponent(req.id) + "/ack", { note: note })
        .then(function (r) {
          if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
          window.location.hash = "#today";
        })
        .catch(function (e) { window.alert("Could not ack: " + e.message); });
    });
    document.getElementById("pf-fix").addEventListener("click", function () {
      var note = window.prompt("What needs to change back?", "") || "";
      postJSON("/api/drift/" + encodeURIComponent(slug) + "/" + encodeURIComponent(req.id) + "/fix", { note: note })
        .then(function (r) {
          if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
          window.location.hash = "#today";
        })
        .catch(function (e) { window.alert("Could not mark fix needed: " + e.message); });
    });
    document.getElementById("pf-plan").addEventListener("click", function () {
      if (slug === "project-rules") {
        window.alert("This repo's rules are approved on the dashboard. Change the rule there, then run specpin pull.");
        return;
      }
      window.alert(
        "To change the plan, edit the doc and bring the new version in:\n\n" +
        "specpin import <file> --doc " + slug + "\n" +
        "specpin tag " + slug + "\n" +
        "specpin approve " + slug
      );
    });
  }

  // ---- Implementation spec view ----

  var SPEC_STATUS_LABELS = {
    implemented: "Implemented",
    partial: "Partial",
    not_implemented: "Not implemented",
    not_applicable: "Not applicable",
    unlinked: "Not linked yet",
  };

  // specSymbolLines returns the lines worth showing for s: its own
  // sub-range's lines (already resolved and stored, same as s.lines
  // is) when it named one, otherwise its whole lines -- mirrors
  // cmd/specpin's symbolRefLines so the UI and CLI never disagree
  // about which lines a link actually names.
  function specSymbolLines(s) {
    return s.sub_lines || s.lines;
  }

  function specSymbolHTML(s) {
    var lines = specSymbolLines(s);
    var loc = s.file ? s.file + ":" + lines[0] + "-" + lines[1] : s.id;
    return (
      '<li><button class="btn-copy-path" data-path="' + esc(s.file ? s.file + ":" + lines[0] : s.id) + '">' +
      esc(loc) + "</button> &mdash; " + esc(s.role) + "</li>"
    );
  }

  function specItemHTML(it) {
    var symbolsHTML = (it.symbols && it.symbols.length)
      ? '<ul class="commit-list">' + it.symbols.map(specSymbolHTML).join("") + "</ul>"
      : '<p class="why">No symbols linked.</p>';
    return (
      '<li>' +
      '<div class="card-head"><span class="card-title">' + esc(it.id) + "</span>" +
      '<span class="tag">' + esc(SPEC_STATUS_LABELS[it.status] || it.status) + "</span></div>" +
      '<div class="text">' + esc(it.text) + "</div>" +
      (it.how ? '<p class="why">' + esc(it.how) + "</p>" : "") +
      symbolsHTML +
      "</li>"
    );
  }

  function wireSpecActions() {
    document.querySelectorAll(".btn-copy-path").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var path = btn.dataset.path;
        var original = btn.textContent;
        var reset = function () { btn.textContent = original; };
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(path).then(function () {
            btn.textContent = "Copied!";
            window.setTimeout(reset, 1200);
          }, reset);
        }
      });
    });
  }

  function loadSpecView(slug) {
    api("/api/docs/" + encodeURIComponent(slug) + "/export").then(function (r) {
      if (!r.ok) return r.json().then(function (e) { throw new Error(e.error); });
      return r.json();
    }).then(function (ex) {
      var linkSetLine = ex.link_set_k
        ? "Link set l" + ex.link_set_k + " (" + esc(ex.link_set_status) + ")"
        : "No approved link set yet. Run <code>specpin link " + esc(ex.doc) + "</code>.";
      setView(
        '<div class="crumbs"><a href="#docs">Docs</a> / <a href="#docs/' + encodeURIComponent(slug) + '">' + esc(ex.title) + "</a> / Implementation spec</div>" +
        '<div class="today-header"><h1>' + esc(ex.title) + "</h1></div>" +
        '<p class="subtitle">v' + ex.doc_version + " &mdash; " + linkSetLine + "</p>" +
        '<ul class="change-list">' + (ex.items || []).map(specItemHTML).join("") + "</ul>"
      );
      wireSpecActions();
    }).catch(function (e) {
      setView('<div class="empty-state">Could not load the implementation spec: ' + esc(e.message) + "</div>");
    });
  }

  // ---- router ----

  function parseHash() {
    var h = window.location.hash.replace(/^#/, "");
    var q = "";
    var qi = h.indexOf("?");
    if (qi >= 0) { q = h.slice(qi + 1); h = h.slice(0, qi); }
    var parts = h.split("/").filter(Boolean);
    var params = new URLSearchParams(q);
    return { parts: parts, params: params };
  }

  function setActiveNav(route) {
    document.querySelectorAll(".nav-item[data-route]").forEach(function (a) {
      a.classList.toggle("active", a.dataset.route === route);
    });
  }

  function route() {
    var r = parseHash();
    if (r.parts[0] === "drift" && r.parts[1] && r.parts[2]) {
      setActiveNav("today");
      loadDriftProof(r.parts[1], r.parts[2]);
    } else if (r.parts[0] === "spec" && r.parts[1]) {
      setActiveNav("docs");
      loadSpecView(r.parts[1]);
    } else if (r.parts[0] === "docs" && r.parts[1]) {
      setActiveNav("docs");
      var vParam = r.params.get("v");
      loadDocDetail(r.parts[1], { v: vParam ? parseInt(vParam, 10) : null, cmp: r.params.get("cmp") === "1" });
    } else if (r.parts[0] === "docs") {
      setActiveNav("docs");
      loadDocsList();
    } else if (r.parts[0] === "map") {
      setActiveNav("map");
      loadDocMap();
    } else {
      setActiveNav("today");
      loadToday();
    }
  }

  window.addEventListener("hashchange", route);
  window.specpin = { api: api, postJSON: postJSON };
  route();
})();
