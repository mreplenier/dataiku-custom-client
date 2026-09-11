// Theme switching.
//
// Three states rather than two: "system" follows the OS — which is what WebView2
// reports from the Windows app theme — and stays in force until someone picks a
// side, after which the explicit choice survives an OS change. A tool you leave
// open all day should match the desktop it sits on by default, and stop doing so
// the moment you say otherwise.
//
// The first stamping happens in the inline script in index.html, before the page
// paints. This module owns everything after that.

const KEY = "dku.theme";

// Matching on "light" rather than on "dark" keeps dark as the fallback: a
// browser that answers neither is the one whose defaults we already ship.
const media = window.matchMedia("(prefers-color-scheme: light)");

const listeners = [];

// mode is what the user chose; theme is what is on screen. They differ exactly
// when the mode is "system".
export function mode() {
  try {
    const v = localStorage.getItem(KEY);
    return v === "dark" || v === "light" ? v : "system";
  } catch {
    // Private modes and locked-down profiles throw here rather than returning
    // null. The OS preference is a better answer than an error.
    return "system";
  }
}

export function theme() {
  const m = mode();
  if (m !== "system") return m;
  return media.matches ? "light" : "dark";
}

export function setMode(next) {
  try {
    if (next === "system") localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, next);
  } catch {
    // The choice still applies to this session; it just will not be remembered.
  }
  apply();
}

// toggleTheme switches to the opposite of what is currently on screen, which is
// also how it escapes "system": you see what you get, and one click changes it.
export function toggleTheme() {
  setMode(theme() === "dark" ? "light" : "dark");
}

export function onThemeChange(fn) {
  listeners.push(fn);
}

export function initTheme() {
  apply();
  return theme();
}

function apply() {
  const next = theme();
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

// An OS theme change moves the page only while no explicit choice is in force.
media.addEventListener("change", () => {
  if (mode() === "system") apply();
});
