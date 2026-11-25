const $ = (id) => document.getElementById(id);
const send = (msg) => chrome.runtime.sendMessage(msg);
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

async function render() {
  const s = await send({ type: "status" });
  $("server").value = s.server || "";
  $("accounts").innerHTML = "";
  $("save").disabled = !s.exchanges || !!s.offline;
  if (!s.exchanges) {
    $("lead").textContent = "Nothing read yet. Log in to Maybank2u, then open each account's history, each card's history and its Pending Transactions.";
    return;
  }
  if (s.offline) {
    $("lead").innerHTML = `${s.exchanges} pages read, but kwgn-ledger isn't answering at ${esc(s.server)} (${esc(s.offline)}). Start it with <code>kwgn-ledger serve</code>; nothing is lost meanwhile.`;
    return;
  }
  const p = s.preview;
  const todo = p.accounts.filter((a) => !a.done).length;
  $("lead").textContent = todo ? `${s.exchanges} pages read. Still to open:` : `${s.exchanges} pages read. Everything needed is here.`;
  for (const a of p.accounts) {
    const li = document.createElement("li");
    li.innerHTML = `<b>${esc(a.name)}</b> <span class="muted small">·${esc(a.last4)}</span><br><span class="${a.done ? "ok" : "todo"}">${esc(a.hint)}</span>`;
    $("accounts").appendChild(li);
  }
  for (const w of p.warnings || []) {
    const li = document.createElement("li");
    li.innerHTML = `<span class="bad">${esc(w)}</span>`;
    $("accounts").appendChild(li);
  }
}

$("save").onclick = async () => {
  $("save").disabled = true;
  $("msg").textContent = "Sending…";
  const r = await send({ type: "save" });
  if (r.error) {
    $("msg").innerHTML = `<span class="bad">${esc(r.error)}</span>`;
    $("save").disabled = false;
    return;
  }
  $("accounts").innerHTML = "";
  $("lead").textContent = "Sent. Does it add up? (last statement + rows since = the balance Maybank showed)";
  for (const b of r.bridges || []) {
    const li = document.createElement("li");
    const mark = b.state === "adds_up" ? "✓" : b.state === "off" || b.state === "statement_differs" ? "✗" : "·";
    const cls = b.state === "adds_up" ? "ok" : b.state === "off" || b.state === "statement_differs" ? "bad" : "todo";
    li.innerHTML = `<span class="${cls}">${mark}</span> <b>${esc(b.name)}</b><br><span class="muted small">${esc(b.detail)}</span>`;
    $("accounts").appendChild(li);
  }
  $("msg").innerHTML = `<span class="muted small">Saved as ${esc(r.file)}. See “Not on a statement yet” in kwgn-ledger.</span>`;
};
$("reset").onclick = async () => { await send({ type: "reset" }); $("msg").textContent = ""; render(); };
$("setServer").onclick = async () => { await send({ type: "setServer", server: $("server").value.trim() }); render(); };
render();
setInterval(() => { if (!$("msg").textContent) render(); }, 3000);
