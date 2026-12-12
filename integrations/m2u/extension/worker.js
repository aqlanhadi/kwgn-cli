// Keeps the capture of this visit (in session storage: gone when Chrome
// closes) and talks to kwgn-ledger: by default the main copy on the hub, reachable through Tailscale (change
// it under "kwgn-ledger address"). The hub's address isn't committed: it comes from local.js (untracked; copy
// local.example.js), and without one the default is a kwgn-ledger on this machine.
try { importScripts("local.js"); } catch (_) { /* no local.js */ }
const DEFAULT_SERVER = self.KWGN_SERVER || "http://127.0.0.1:8484";
const STALE_MS = 30 * 60 * 1000; // a capture untouched this long is a previous visit
let queue = Promise.resolve();

const server = async () => (await chrome.storage.local.get("server")).server || DEFAULT_SERVER;

// Since 2026-11-25 the ledger lives on the hub, and the Mac's copy is frozen. An address saved before that (this
// Mac's own kwgn-ledger) would keep sending there, so it is dropped and the hub is used again.
const MAC = /^https?:\/\/(127\.0\.0\.1|localhost)(:\d+)?(\/|$)/;
async function backToHub() {
  const { server: saved } = await chrome.storage.local.get("server");
  if (saved && MAC.test(saved)) await chrome.storage.local.remove("server");
}
backToHub();
chrome.runtime.onStartup.addListener(backToHub);
chrome.runtime.onInstalled.addListener(backToHub);
const getCapture = async () => (await chrome.storage.session.get("capture")).capture || null;
const badge = (n) => {
  chrome.action.setBadgeText({ text: n ? String(n) : "" });
  chrome.action.setBadgeBackgroundColor({ color: "#0a66ff" });
  chrome.action.setBadgeTextColor?.({ color: "#ffffff" });
};

// The toolbar icon, drawn here so the extension ships no images: kwgn's mark (an ink tile with a k) and Maybank's
// yellow corner, the same as the web app's favicon.
function drawIcon(size) {
  const c = new OffscreenCanvas(size, size);
  const g = c.getContext("2d");
  const k = size / 32;
  g.fillStyle = "#151515";
  g.beginPath();
  g.roundRect(0, 0, size, size, 8 * k);
  g.fill();
  g.strokeStyle = "#f6f6f4";
  g.lineWidth = 3.2 * k;
  g.lineCap = "round";
  g.lineJoin = "round";
  g.beginPath();
  g.moveTo(9 * k, 25 * k); g.lineTo(9 * k, 7 * k);
  g.moveTo(9 * k, 18 * k); g.lineTo(18 * k, 11 * k);
  g.moveTo(12.5 * k, 15.5 * k); g.lineTo(20 * k, 25 * k);
  g.stroke();
  g.fillStyle = "#ffc83d";
  g.beginPath();
  g.arc(24 * k, 8 * k, 3.4 * k, 0, Math.PI * 2);
  g.fill();
  return g.getImageData(0, 0, size, size);
}
const setIcon = () => {
  try {
    chrome.action.setIcon({ imageData: { 16: drawIcon(16), 32: drawIcon(32), 48: drawIcon(48) } });
  } catch {}
};
setIcon();
chrome.runtime.onStartup.addListener(setIcon);
chrome.runtime.onInstalled.addListener(setIcon);

// One exchange is kept once, even if two relays in a tab both pass it on.
const same = (a, b) => a.at === b.at && a.endpoint === b.endpoint && JSON.stringify(a.params) === JSON.stringify(b.params);

function add(ex) {
  queue = queue
    .then(async () => {
      let c = await getCapture();
      const now = new Date().toISOString();
      if (!c || Date.now() - Date.parse(c.touched) > STALE_MS) c = { source: "m2u", version: 1, started_at: now, exchanges: [] };
      if (c.exchanges.some((e) => same(e, ex))) return;
      c.exchanges.push(ex);
      c.touched = now;
      await chrome.storage.session.set({ capture: c });
      badge(c.exchanges.length);
    })
    // One page that fails to keep must not stop every page after it: a rejected queue would never run again.
    .catch((e) => console.warn("kwgn: a page wasn't kept:", e));
  return queue;
}

// A restart (Reload in chrome://extensions, an update) cuts the open Maybank2u tabs off from the extension: their
// relay can't reach it any more, and what they read is lost until each tab is reloaded. hook.js lives in the page
// and keeps copying, so a fresh relay in each open tab is all it takes. What this visit had read before the restart
// is gone either way (session storage starts empty).
async function reattach() {
  const tabs = await chrome.tabs.query({ url: "https://www.maybank2u.com.my/*" });
  for (const t of tabs) {
    try {
      await chrome.scripting.executeScript({ target: { tabId: t.id }, files: ["relay.js"] });
    } catch (e) {
      console.warn("kwgn: couldn't reconnect a Maybank2u tab:", e);
    }
  }
}
chrome.runtime.onInstalled.addListener(reattach);

async function post(path, body) {
  const r = await fetch((await server()) + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || `kwgn-ledger answered ${r.status}`);
  return j;
}

// What was copied, newest first, for the popup: one line per run of pages from the same view. Only the kind of page,
// the account's last four digits and its name; never the response itself.
function recent(c) {
  const out = [];
  for (const ex of c.exchanges) {
    const p = ex.params || {};
    let kind = "balances";
    if (ex.endpoint.endsWith("TransHistory2.do")) {
      if (p.transactionType && p.transactionType !== "unsettledTransactions") continue; // a filtered view
      kind = p.transactionType ? "pending" : "history";
    }
    const digits = String(p.displayNumber || p.accountNumber || "").replace(/\D/g, "");
    const last4 = kind === "balances" ? "" : digits.slice(-4);
    const prev = out[out.length - 1];
    if (prev && prev.kind === kind && prev.last4 === last4) {
      prev.pages++;
      prev.at = ex.at;
    } else out.push({ kind, last4, name: p.FDName || "", at: ex.at, pages: 1 });
  }
  return out.reverse().slice(0, 8);
}

async function status() {
  await queue;
  const c = await getCapture();
  const srv = await server();
  const out = { server: srv, hub: srv === DEFAULT_SERVER, exchanges: c ? c.exchanges.length : 0, started: c && c.started_at, last_at: c && c.touched };
  if (c) {
    out.recent = recent(c);
    try {
      out.preview = await post("/api/m2u/preview", c);
      out.reachable = true;
    } catch (e) {
      out.offline = String(e.message || e);
    }
  }
  if (!out.preview) {
    try {
      out.reachable = (await fetch(srv + "/api/session", { cache: "no-store" })).ok;
    } catch (e) {
      out.reachable = false;
      out.offline = out.offline || String(e.message || e);
    }
  }
  return out;
}

async function save() {
  await queue;
  const c = await getCapture();
  if (!c || !c.exchanges.length) throw new Error("nothing read yet");
  const res = await post("/api/m2u/capture", c);
  await chrome.storage.session.remove("capture");
  badge(0);
  return res;
}

chrome.runtime.onMessage.addListener((msg, sender, reply) => {
  if (msg.type === "exchange") {
    if (sender.id === chrome.runtime.id && sender.url && sender.url.startsWith("https://www.maybank2u.com.my/")) add(msg.exchange);
    return;
  }
  if (sender.id !== chrome.runtime.id || sender.tab) return; // the popup only
  const run = { status, save, reset: async () => { await chrome.storage.session.remove("capture"); badge(0); return {}; },
    setServer: async () => {
      const v = (msg.server || "").trim().replace(/\/+$/, "");
      if (!v || v === DEFAULT_SERVER) await chrome.storage.local.remove("server");
      else await chrome.storage.local.set({ server: v });
      return {};
    },
    hub: async () => { await chrome.storage.local.remove("server"); return {}; } }[msg.type];
  if (!run) return;
  run().then(reply, (e) => reply({ error: String(e.message || e) }));
  return true;
});
