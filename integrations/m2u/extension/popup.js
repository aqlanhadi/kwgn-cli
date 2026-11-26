// The popup: what this visit has read, what each account still needs, what was copied, and Send.
const $ = (id) => document.getElementById(id);
const send = (msg) => chrome.runtime.sendMessage(msg);
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

// Ringgit from integer sen, exactly.
function rm(sen) {
  const neg = sen < 0;
  const a = Math.abs(sen);
  return `${neg ? "−" : ""}RM ${Math.floor(a / 100).toLocaleString("en-MY")}.${String(a % 100).padStart(2, "0")}`;
}
const day = (d) => (d ? new Date(d + "T00:00:00").toLocaleDateString("en-MY", { day: "numeric", month: "short" }) : "");
const time = (iso) => (iso ? new Date(iso).toLocaleTimeString("en-MY", { hour: "2-digit", minute: "2-digit", hour12: false }) : "");
const plural = (n, one, many) => `${n.toLocaleString("en-MY")} ${n === 1 ? one : many}`;

// The Maybank mark: Chrome's own copy of the site's icon (the favicon permission), on Maybank's yellow.
(() => {
  const img = new Image();
  img.alt = "";
  img.onload = () => {
    // Chrome answers with a grey globe when it has no icon for the site yet; keep the letter then.
    if (img.naturalWidth >= 16) $("mbb").replaceChildren(img);
  };
  img.src = chrome.runtime.getURL("/_favicon/") + "?pageUrl=" + encodeURIComponent("https://www.maybank2u.com.my/") + "&size=32";
})();

let sent = false;
let aboutTouched = false;
$("about").addEventListener("toggle", () => (aboutTouched = true));

function setConn(s) {
  const c = $("conn");
  c.className = "conn " + (s.reachable ? "ok" : "bad");
  c.lastElementChild.textContent = s.reachable ? "Ledger connected" : "Ledger offline";
  c.title = s.reachable ? `kwgn-ledger answers at ${s.server}` : `kwgn-ledger isn't answering at ${s.server}${s.offline ? ` (${s.offline})` : ""}. Is Tailscale on?`;
}

async function render() {
  if (sent) return;
  const s = await send({ type: "status" });
  $("server").value = s.server || "";
  $("hubRow").classList.toggle("hidden", !!s.hub);
  setConn(s);
  $("pages").textContent = (s.exchanges || 0).toLocaleString("en-MY");
  const fresh = s.last_at && Date.now() - Date.parse(s.last_at) < 120000;
  $("live").classList.toggle("idle", !fresh);
  $("save").disabled = !s.exchanges || !s.reachable;
  if (!aboutTouched) $("about").open = !s.exchanges;

  if (!s.exchanges) {
    $("heroLabel").textContent = "Waiting for Maybank2u";
    $("heroLine").textContent = "Log in to Maybank2u, then open each account's history and each card's Pending Transactions.";
    $("bar").classList.add("hidden");
    $("acctCard").classList.add("hidden");
    $("feedCard").classList.add("hidden");
    return;
  }

  const p = s.preview;
  const accounts = p ? p.accounts : [];
  const tracked = accounts.filter((a) => a.last_statement);
  const done = tracked.filter((a) => a.done).length;
  $("heroLabel").textContent = fresh ? "Reading now" : "This visit";
  if (!p) {
    $("heroLine").textContent = `Reading since ${time(s.started)}. kwgn-ledger isn't answering, so account details can't show yet. Nothing is lost.`;
  } else if (!tracked.length) {
    $("heroLine").textContent = `Reading since ${time(s.started)}. Open an account to start.`;
  } else {
    $("heroLine").innerHTML =
      done === tracked.length
        ? `<span class="ok">All done.</span> Reading since ${esc(time(s.started))}.`
        : `${done} of ${tracked.length} accounts done · since ${esc(time(s.started))}`;
  }
  $("bar").classList.toggle("hidden", !tracked.length);
  $("barFill").style.width = tracked.length ? `${(done / tracked.length) * 100}%` : "0";

  // Accounts
  const list = $("accounts");
  list.innerHTML = "";
  $("acctCard").classList.toggle("hidden", !accounts.length && !(p && p.warnings && p.warnings.length));
  $("acctLabel").textContent = accounts.length ? `${plural(accounts.length, "account", "accounts")} seen` : "Accounts";
  for (const a of accounts) {
    const card = a.kind === "card";
    const facts = [];
    if (a.rows || a.from) facts.push(plural(a.rows, "row", "rows") + (a.from ? ` back to ${day(a.from)}` : ""));
    if (a.last_statement && a.since) facts.push(`<b class="num" style="font-weight:500;color:var(--ink)">${a.since}</b> new since the ${esc(day(a.last_statement))} statement`);
    const bal =
      a.balance == null
        ? `<span class="faint" style="font-size:12px">no balance yet</span>`
        : `<span class="num">${esc(rm(a.balance))}</span>${card ? `<div class="faint" style="font-size:10.5px">owed</div>` : ""}`;
    const state = !a.last_statement
      ? `<span class="faint">·</span><span class="faint">${esc(a.hint)}</span>`
      : a.done
        ? `<span class="ok">✓</span><span class="ok">${esc(a.hint.replace(/✓ /g, ""))}</span>`
        : `<span class="todo">→</span><span class="todo">${esc(a.hint.replace(/✓ /g, ""))}</span>`;
    const li = document.createElement("li");
    li.innerHTML = `<div class="acct">
      <div class="head"><span class="name" title="${esc(a.name)}">${esc(a.name)}</span><span class="faint mono">··${esc(a.last4)}</span><span class="kind">${card ? "card" : "account"}</span></div>
      <div class="bal">${bal}</div>
      ${facts.length ? `<div class="facts">${facts.join(" · ")}</div>` : ""}
      <div class="state">${state}</div>
    </div>`;
    list.appendChild(li);
  }
  for (const w of (p && p.warnings) || []) {
    const li = document.createElement("li");
    li.innerHTML = `<div class="state"><span class="bad">!</span><span class="bad">${esc(w)}</span></div>`;
    list.appendChild(li);
  }

  // What it copied
  const names = Object.fromEntries(accounts.map((a) => [a.last4, a.name]));
  const feed = $("feed");
  feed.innerHTML = "";
  $("feedCard").classList.toggle("hidden", !(s.recent && s.recent.length));
  for (const r of s.recent || []) {
    const who = r.last4 ? `${names[r.last4] || r.name || "Account"} ··${r.last4}` : "";
    const what =
      r.kind === "balances" ? "Balances of every account" : r.kind === "pending" ? `Pending transactions · ${who}` : `Transaction history · ${who}`;
    const li = document.createElement("li");
    li.innerHTML = `<span class="t">${esc(time(r.at))}</span><span class="what">${esc(what)}</span><span class="faint">${r.pages > 1 ? `${r.pages} pages` : ""}</span>`;
    feed.appendChild(li);
  }
}

$("save").onclick = async () => {
  $("save").disabled = true;
  $("msg").innerHTML = `<span class="muted">Sending…</span>`;
  const r = await send({ type: "save" });
  if (r.error) {
    $("msg").innerHTML = `<span class="bad">${esc(r.error)}</span>`;
    $("save").disabled = false;
    return;
  }
  sent = true;
  const s = await send({ type: "status" });
  $("live").classList.add("idle");
  $("heroLabel").textContent = "Sent to kwgn-ledger";
  const bridges = r.bridges || [];
  const ok = bridges.filter((b) => b.state === "adds_up").length;
  $("heroLine").innerHTML = bridges.length
    ? `${ok} of ${bridges.length} accounts add up with what Maybank2u showed.`
    : "Saved.";
  $("bar").classList.add("hidden");
  $("feedCard").classList.add("hidden");
  $("acctLabel").textContent = "Does it add up?";
  const list = $("accounts");
  list.innerHTML = "";
  $("acctCard").classList.toggle("hidden", !bridges.length);
  for (const b of bridges) {
    const bad = b.state === "off" || b.state === "statement_differs";
    const mark = b.state === "adds_up" ? `<span class="ok">✓</span>` : bad ? `<span class="bad">✗</span>` : `<span class="faint">·</span>`;
    const li = document.createElement("li");
    li.innerHTML = `<div class="acct"><div class="head">${mark}<span class="name">${esc(b.name)}</span></div><div></div><div class="facts">${esc(b.detail)}</div></div>`;
    list.appendChild(li);
  }
  const base = (s && s.server) || "";
  $("msg").innerHTML = `<span class="muted">Kept as <span class="mono">${esc(r.file)}</span>. </span><a href="${esc(base)}/pending" target="_blank">Open “Not on a statement yet” →</a>`;
  $("save").textContent = "Sent";
};
$("reset").onclick = async () => {
  await send({ type: "reset" });
  sent = false;
  $("msg").textContent = "";
  $("save").textContent = "Send to kwgn-ledger";
  render();
};
$("toHub").onclick = async () => {
  await send({ type: "hub" });
  render();
};
$("setServer").onclick = async () => {
  await send({ type: "setServer", server: $("server").value.trim() });
  render();
};
render();
setInterval(render, 3000);
