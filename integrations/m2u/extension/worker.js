// Keeps the capture of this visit (in session storage: gone when Chrome
// closes) and talks to kwgn-ledger: by default the main copy on hub.local,
// reachable through Tailscale (change it under "kwgn-ledger address").
const DEFAULT_SERVER = "https://your-hub.your-tailnet.ts.net";
const STALE_MS = 30 * 60 * 1000; // a capture untouched this long is a previous visit
let queue = Promise.resolve();

const server = async () => (await chrome.storage.local.get("server")).server || DEFAULT_SERVER;
const getCapture = async () => (await chrome.storage.session.get("capture")).capture || null;
const badge = (n) => {
  chrome.action.setBadgeText({ text: n ? String(n) : "" });
  chrome.action.setBadgeBackgroundColor({ color: "#2f6f4f" });
};

function add(ex) {
  queue = queue.then(async () => {
    let c = await getCapture();
    const now = new Date().toISOString();
    if (!c || Date.now() - Date.parse(c.touched) > STALE_MS) c = { source: "m2u", version: 1, started_at: now, exchanges: [] };
    c.exchanges.push(ex);
    c.touched = now;
    await chrome.storage.session.set({ capture: c });
    badge(c.exchanges.length);
  });
  return queue;
}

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

async function status() {
  await queue;
  const c = await getCapture();
  const out = { server: await server(), exchanges: c ? c.exchanges.length : 0, started: c && c.started_at };
  if (!c) return out;
  try {
    out.preview = await post("/api/m2u/preview", c);
  } catch (e) {
    out.offline = String(e.message || e);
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
    setServer: async () => { await chrome.storage.local.set({ server: (msg.server || DEFAULT_SERVER).replace(/\/+$/, "") }); return {}; } }[msg.type];
  if (!run) return;
  run().then(reply, (e) => reply({ error: String(e.message || e) }));
  return true;
});
