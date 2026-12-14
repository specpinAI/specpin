// SpecPin local UI. Plain JS, no build step, no external requests --
// everything this page needs is served by the same Go process.
//
// The server hands this page a one-time token in the URL (?t=...);
// it's stashed in sessionStorage and sent back as X-SpecPin-Token on
// every API call, since static files need no token but API calls do.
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

  window.specpin = { api: api };
})();
