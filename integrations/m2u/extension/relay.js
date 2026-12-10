// Passes what hook.js copied on to the extension; the page's own world cannot
// reach the extension directly.
//
// When the extension restarts (reloaded, updated), Chrome cuts this copy off
// from it and every send throws "Extension context invalidated". It then stops
// listening; worker.js puts a fresh copy into each open Maybank2u tab, so the
// visit keeps being read without reloading the page.
(() => {
  const pass = (e) => {
    if (e.source !== window || e.origin !== location.origin || !e.data || !e.data.kwgnM2U) return;
    const x = e.data.kwgnM2U;
    if (typeof x.endpoint !== "string" || typeof x.body !== "object") return;
    try {
      if (!chrome.runtime?.id) throw new Error("cut off");
      chrome.runtime.sendMessage({ type: "exchange", exchange: x }).catch(() => {});
    } catch {
      window.removeEventListener("message", pass);
    }
  };
  window.addEventListener("message", pass);
})();
