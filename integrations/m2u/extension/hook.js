// Runs in the Maybank2u page. Copies the responses that carry balances and
// transactions as the page itself receives them. It sends nothing, changes
// nothing, and does nothing at all on the login page: it starts only once the
// address has left login.do, so it is never present while you log in.
(() => {
  const ENDPOINTS = ["/home/m2u/m1000/m2uDashboardNavigation.do", "/home/m2u/m1000/m2uAccountInfoTransHistory2.do"];
  // The only request fields kept. Session fields (BV_SessionID, SECONDARY_TOKEN, ...) never leave the page.
  const KEEP = ["dashboardType", "accountNumber", "displayNumber", "accountCode", "accountType", "type",
    "transactionType", "timeSpan", "reqInfo[retrievalReference]", "FDName"];

  const pathOf = (u) => { try { return new URL(u, location.href).pathname; } catch { return ""; } };
  const keep = (body) => {
    const out = {};
    let p;
    try { p = new URLSearchParams(typeof body === "string" ? body : body instanceof URLSearchParams ? body.toString() : ""); } catch { return out; }
    for (const k of KEEP) { const v = p.get(k); if (v) out[k] = v.trim(); }
    return out;
  };
  const hand = (endpoint, params, text) => {
    let body;
    try { body = typeof text === "string" ? JSON.parse(text) : text; } catch { return; }
    if (!body || typeof body !== "object") return;
    window.postMessage({ kwgnM2U: { at: new Date().toISOString(), endpoint, params, body } }, location.origin);
  };

  let on = false;
  const start = () => {
    if (on) return;
    on = true;
    const open = XMLHttpRequest.prototype.open, send = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.open = function (method, url) { this.__kwgn = url; return open.apply(this, arguments); };
    XMLHttpRequest.prototype.send = function (body) {
      const ep = pathOf(this.__kwgn);
      if (ENDPOINTS.includes(ep)) {
        const params = keep(body);
        this.addEventListener("load", () => {
          try {
            if (this.status !== 200) return;
            hand(ep, params, this.responseType === "" || this.responseType === "text" ? this.responseText : this.response);
          } catch {}
        });
      }
      return send.apply(this, arguments);
    };
    const f = window.fetch;
    window.fetch = function (input, init) {
      const ep = pathOf(typeof input === "string" ? input : input && input.url);
      const p = f.apply(this, arguments);
      if (ENDPOINTS.includes(ep)) {
        const params = keep(init && init.body);
        p.then((r) => r.ok && r.clone().text().then((t) => hand(ep, params, t))).catch(() => {});
      }
      return p;
    };
  };
  const onLogin = () => /\/login\.do$/.test(location.pathname);
  if (!onLogin()) start();
  else {
    const t = setInterval(() => { if (!onLogin()) { clearInterval(t); start(); } }, 250);
  }
})();
