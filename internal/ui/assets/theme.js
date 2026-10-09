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
  reveal(() => apply(next));
}

// reveal plays the change of theme as a circle growing from the button, the new
// theme painted over the old one. Only the gesture gets it: a theme that
// follows the system or a saved setting just changes. A running panel morph is
// left alone too, since a second view transition would cut it short and the
// panel would snap to its end.
function reveal(update) {
  const root = document.documentElement;
  const btn = document.getElementById("theme-btn");
  if (!document.startViewTransition || !btn || root.classList.contains("morphing") ||
      root.classList.contains("popping") ||
      matchMedia("(prefers-reduced-motion: reduce)").matches) {
    update();
    return;
  }
  const r = btn.getBoundingClientRect();
  const x = r.left + r.width / 2, y = r.top + r.height / 2;
  const radius = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
  root.style.setProperty("--wipe-at", `${x}px ${y}px`);
  root.dataset.wipe = "";

  // The old half of a view transition is a still picture, so a lineage pulsing
  // on the canvas would freeze on the side the wipe has not reached. The canvas
  // is therefore painted live in both themes, on two canvases (flow.js): the
  // prior, in the old theme, whole, and the real one, in the new theme, wiped
  // by the circle like everything else, so that every edge of the wipe is
  // driven by the same animation. Whatever floats over the canvas is taken out
  // of the root picture too, to stay above: each gets the circle in its own box.
  for (const fn of wipeListeners) fn(true);
  const prior = document.getElementById("canvas-prior");
  const live = [document.getElementById("canvas"),
    ...document.querySelectorAll(
      ".topbar, .workspace > :not(canvas, #canvas-prior), body > :is(.palette, .sheet, .toast, .menu)")]
    .filter((el) => !el.hidden && el.getClientRects().length);
  const named = live.map((el, i) => {
    const box = el.getBoundingClientRect();
    return { el, name: `wipe-${i}`, x: x - box.left, y: y - box.top, bare: i === 0 };
  });
  if (prior) prior.style.viewTransitionName = "wipe-prior";
  for (const f of named) f.el.style.viewTransitionName = f.name;
  const sheet = document.createElement("style");
  sheet.textContent =
    "::view-transition-old(wipe-prior) { display: none; }" +
    "::view-transition-new(wipe-prior), ::view-transition-group(wipe-prior) { animation: none; }" +
    named.map((f) =>
      `::view-transition-old(${f.name}), ::view-transition-new(${f.name}) { animation: none; mix-blend-mode: normal; }` +
      (f.bare ? `::view-transition-old(${f.name}) { display: none; }` : "") +
      `::view-transition-new(${f.name}) { clip-path: circle(0px at ${f.x}px ${f.y}px); }`).join("");
  document.head.append(sheet);

  // apply() recolours the canvas through the listeners, so it has to run inside
  // the callback: the new snapshot must already show the new theme.
  const vt = document.startViewTransition(update);
  const timing = { duration: 450, easing: "cubic-bezier(0.3, 0, 0.2, 1)", fill: "forwards" };
  vt.ready.then(() => {
    root.animate(
      { clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${radius}px at ${x}px ${y}px)`] },
      { ...timing, pseudoElement: "::view-transition-new(root)" },
    );
    for (const f of named) {
      root.animate(
        { clipPath: [`circle(0px at ${f.x}px ${f.y}px)`, `circle(${radius}px at ${f.x}px ${f.y}px)`] },
        { ...timing, pseudoElement: `::view-transition-new(${f.name})` },
      );
      if (f.bare) continue;
      // The old picture of a glass panel is not opaque like the root's: left
      // whole under the new one it shows through it, and its shadow stays as a
      // second halo. It is cut by the opposite circle instead, so that each
      // pixel is shown in one theme only.
      root.animate(
        { clipPath: [outside(f, 0), outside(f, radius)] },
        { ...timing, pseudoElement: `::view-transition-old(${f.name})` },
      );
    }
  }, () => {});
  vt.finished.finally(() => {
    delete root.dataset.wipe;
    root.style.removeProperty("--wipe-at");
    if (prior) prior.style.viewTransitionName = "";
    for (const f of named) f.el.style.viewTransitionName = "";
    sheet.remove();
    for (const fn of wipeListeners) fn(false);
  });
}

// onWipe tells flow.js when a wipe starts and ends, so it can paint the old
// theme on a canvas of its own meanwhile.
const wipeListeners = [];
export function onWipe(fn) {
  wipeListeners.push(fn);
}

// outside is everything but the circle of radius r around the wipe's centre, in
// the box of a floating element, as a path that can be animated against another
// of the same shape. The rectangle is far larger than any shadow.
function outside(f, r) {
  const big = 20000;
  return `path(evenodd, "M${-big} ${-big}h${2 * big}v${2 * big}h${-2 * big}z ` +
    `M${f.x - r} ${f.y}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0z")`;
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
