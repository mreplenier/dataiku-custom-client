// Theme switching.
//
// Light until someone says otherwise, and then whatever they said, for good.
// It used to follow the OS — which is what WebView2 reports from the Windows
// app theme — until the first click, and that made the default depend on a
// setting most people have never opened: half the desktops this lands on are
// dark because the system was, not because anyone chose it. A tool that is
// mostly read wants the light ground by default; the toggle is one key away for
// the other half.
//
// The first stamping happens in the inline script in index.html, before the page
// paints. This module owns everything after that.

const KEY = "dku.theme";

const listeners = [];

export function theme() {
  try {
    const v = localStorage.getItem(KEY);
    return v === "dark" || v === "light" ? v : "light";
  } catch {
    // Private modes and locked-down profiles throw here rather than returning
    // null. The default is a better answer than an error.
    return "light";
  }
}

function setTheme(next) {
  try {
    localStorage.setItem(KEY, next);
  } catch {
    // The choice still applies to this session; it just will not be remembered.
  }
  apply(next);
}

// toggleTheme switches to the opposite of what is on screen: you see what you
// get, and one click changes it.
export function toggleTheme() {
  setTheme(theme() === "dark" ? "light" : "dark");
}

export function onThemeChange(fn) {
  listeners.push(fn);
}

export function initTheme() {
  const t = theme();
  apply(t);
  return t;
}

function apply(next) {
  document.documentElement.dataset.theme = next;
  syncWindowChrome(next);
  for (const fn of listeners) fn(next);
}

// The title bar of the native window is painted by Windows, not by this page, so
// the Go side exposes a binding that recolours it. The binding only exists in
// the WebView2 window — in a browser tab there is no frame of ours to repaint,
// and its absence is the normal case rather than a failure.
function syncWindowChrome(next) {
  const setChrome = window.dkuSetChromeTheme;
  if (typeof setChrome !== "function") return;
  // Bound Go functions return a promise, so a rejection has to be caught rather
  // than wrapped in try/catch. A frame that keeps its old colours is a cosmetic
  // problem and must never take the page down with it.
  Promise.resolve(setChrome(next)).catch(() => {});
}
