// Passes what hook.js copied on to the extension; the page's own world cannot
// reach the extension directly.
window.addEventListener("message", (e) => {
  if (e.source !== window || e.origin !== location.origin || !e.data || !e.data.kwgnM2U) return;
  const x = e.data.kwgnM2U;
  if (typeof x.endpoint !== "string" || typeof x.body !== "object") return;
  chrome.runtime.sendMessage({ type: "exchange", exchange: x }).catch(() => {});
});
