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
    var clean = window.location.pathname + (params.toString() ? "?" + params.toString() : "");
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
    return { changed: "Changed", moved: "Moved", missing: "Missing" }[s] || s;
  }

  function driftCard(doc, req) {
    var built = req.explanation ? esc(req.explanation.built) : "Not explained yet.";
    var sym = (req.symbols || []).find(function (s) { return s.state !== "ok"; }) || (req.symbols || [])[0];
    var commit = sym && sym.commits && sym.commits.length ? sym.commits[0] : null;
    var meta = sym
      ? '<span class="mono">' + esc(sym.file) + ":" + (sym.lines ? sym.lines[0] : "") + "</span>" +
        (commit && commit.sha ? ", changed in <span class=\"mono\">" + esc(commit.sha.slice(0, 7)) + "</span> by " + esc(commit.author) : "")
      : "no linked symbol";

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
          '<button class="btn-proof" title="Coming in a future update" disabled>See the proof</button>' +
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
        "<tr><td>" + esc(d.title) + "</td><td>" + baseline + "</td><td>" + d.requirement_count +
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
    if (verifyMissing) {
      cardsHTML = '<div class="empty-state">Verify has never been run. Click "Run check" to see where things stand.</div>';
    } else if (verify) {
      var cards = [];
      (verify.docs || []).forEach(function (d) {
        (d.requirements || []).forEach(function (r) {
          if (r.state === "changed" || r.state === "moved" || r.state === "missing") {
            cards.push(driftCard(d, r));
          }
        });
      });
      cardsHTML = cards.length ? cards.join("") : '<div class="empty-state">Everything checked matches what was agreed.</div>';
    }

    setView(
      '<div class="today-header"><h1>Today</h1><button id="run-check" class="primary">Run check</button></div>' +
      '<p class="subtitle">' + esc(headline) +
        (summary.last_verify_at ? " Last checked " + esc(relDate(summary.last_verify_at)) + "." : "") +
      "</p>" +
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

  window.specpin = { api: api, postJSON: postJSON };
  loadToday();
})();
