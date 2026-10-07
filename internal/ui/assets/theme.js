// Theme switching.
//
// Which theme a window opens in is a setting (Réglages → Apparence): light,
// dark, the system's, or — the default — whichever the toggle last chose. Light
// when nothing was ever chosen: it used to follow the OS, which is what
// WebView2 reports from the Windows app theme, and that made the default depend
// on a setting most people have never opened. Following the system is still on
// offer; it is just something you ask for.
//
// The toggle changes the window you are in, and is remembered as "the last
// chosen". The setting is read by the server into <html data-start-theme>, and
// the first stamping happens in the inline script in index.html, before the
// page paints. This module owns everything after that.

import { getPref, setPref } from "./prefs.js";

const KEY = "dku.theme";

const listeners = [];
const systemDark = matchMedia("(prefers-color-scheme: dark)");

// The theme a window opens in, as the setting says.
function startTheme() {
  const start = document.documentElement.dataset.startTheme;
  if (start === "light" || start === "dark") return start;
  if (start === "system") return systemDark.matches ? "dark" : "light";
  return remembered();
}

function remembered() {
  const v = getPref(KEY);
  return v === "dark" || v === "light" ? v : "light";
}

// theme is the one on screen.
export function theme() {
  return document.documentElement.dataset.theme === "dark" ? "dark" : "light";
}

// toggleTheme switches to the opposite of what is on screen: you see what you
// get, and one click changes it.
export function toggleTheme() {
  const next = theme() === "dark" ? "light" : "dark";
  setPref(KEY, next);
  toggled = true;
  apply(next);
}

// toggled says the toggle has been used in this window, after which a change
// of the system's theme no longer overrides what was chosen here.
let toggled = false;

// setStartTheme takes a newly saved setting. A fixed theme or the system's
// applies at once — that is what saving it is for; "the last chosen" leaves the
// window as it is, since what is on screen is the last chosen.
export function setStartTheme(start) {
  start = start || "";
  // Every save of the settings comes through here, and one that did not touch
  // the theme must not undo a toggle made since the window opened.
  if (start === (document.documentElement.dataset.startTheme || "")) return;
  document.documentElement.dataset.startTheme = start;
  toggled = false;
  if (start) apply(startTheme());
}

export function onThemeChange(fn) {
  listeners.push(fn);
}

export function initTheme() {
  const t = startTheme();
  apply(t);
  systemDark.addEventListener("change", () => {
    if (document.documentElement.dataset.startTheme === "system" && !toggled) apply(startTheme());
  });
  return t;
}

function apply(next) {
  // The colours of every control change on the same frame: a control that
  // eases its background (the search field, the buttons) would otherwise be
  // caught halfway while its neighbours have already switched. The class stays
  // a moment (a timer, not a frame: a hidden window runs no frames), long enough for the new styles to be computed without
  // transitions, and goes before any hover that follows.
  const root = document.documentElement;
  root.classList.add("theme-switching");
  setTimeout(() => root.classList.remove("theme-switching"), 100);
  root.dataset.theme = next;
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
