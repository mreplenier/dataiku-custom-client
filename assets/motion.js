// Moving between the panels of the right-hand seat.
//
// The seat is one panel that changes shape. The inspector is its resting form;
// the recipe editor, the dataset settings, the composer, the removal panel,
// and the inspector's own other bodies — a scenario, a zone, a selection of
// several — are what it turns into. Swapped by toggling `hidden`, one vanished
// and another appeared and the eye lost the object it was reading. Morphed, the
// box grows to its new size and the object's name travels to where the next
// form writes it, so what changed is the view of the object, not the object.
//
// This is the View Transitions API, same-document. The browser captures the
// seat before and after the update and animates between the two; the CSS in
// app.css (search `seat`) decides how. Nothing here knows which form is which:
// a call site says "this change may reshape the seat", and that is all.

import { trackLoading } from "./loading.js";

// SEAT lists every panel that can occupy the right-hand seat. Only the visible
// ones are captured, and at most one is visible on either side of a change.
const SEAT = "#inspector, #editor, #dsettings, #variables, #docs, #compose, #remove";

// The inspector's bodies, one of which is showing, and the classes that change
// its width. Together they tell a form from another inside the same aside.
const BODIES = ["insp-scen", "insp-zone", "insp-multi"];
const WIDTHS = ["inspector-wide", "inspector-code", "inspector-multi"];

// WebKit offsets a blurred view-transition picture by the blur's outset, and
// where this class is set app.css blurs the box around the picture instead
// (search `blur-outset`). There
// is nothing to feature-test: the offset only shows in the composited frame, so
// the engine is read from the user agent — WebKit, but not Blink, whose agent
// still says AppleWebKit. Chrome on iOS is WebKit underneath, and gets it too.
const ua = navigator.userAgent;
document.documentElement.classList.toggle("vt-blur-outset",
  /AppleWebKit/.test(ua) && !/Chrom(e|ium)\//.test(ua));

// The transition in flight, so that one ending does not tear down the class a
// newer one still needs, and the form it is heading to once its update has run.
let running = null;
let target = null;
// Set while an update runs inside a transition. A morph asked for from in
// there — the canvas's click selects, and selecting closes a scenario that
// morphs on its own — is part of the one already running: starting a second
// transition from inside the first's update would skip the first.
let inside = false;
// The changes asked for between a transition's start and its update, which
// run with it; applied says that update has run.
let queued = [];
let applied = true;

// form names what the seat shows: which panel, and for the inspector which
// body at which width. null is an empty seat.
function form() {
  const panel = [...document.querySelectorAll(SEAT)].find((p) => !p.hidden);
  if (!panel) return null;
  if (panel.id !== "inspector") return panel.id;
  const body = BODIES.find((id) => !document.getElementById(id)?.hidden) || "insp-node";
  return body + ":" + WIDTHS.filter((c) => panel.classList.contains(c)).join(",");
}

// panelOf is the panel a form is drawn in: the inspector's forms are its
// bodies, the other panels have one form each.
function panelOf(f) {
  return f ? f.split(":")[0].startsWith("insp-") ? "inspector" : f : null;
}

// boxOf is the size of the panel a form is drawn in, as laid out: a panel
// still opening is scaled by its entrance, and its drawn rectangle with it.
function boxOf(f) {
  const panel = f && document.getElementById(panelOf(f));
  return panel ? { w: panel.offsetWidth, h: panel.offsetHeight } : null;
}

// morph runs update() — a synchronous DOM change — as a transition of the seat.
//
// Where the API is missing, or the user asked for less motion, it is a plain
// call: the change is the point, the animation is decoration. So it is from an
// empty seat: there is nothing to morph from, and a panel opening from nothing
// has its own entrance, which starts on the same frame instead of one later.
//
// update runs a frame later than the call, once the old seat is captured, so
// morph belongs at the edge of a gesture — a click handler, a key — and not
// before code that reads what update changed.
//
// update may return a promise (closeEditor does, when it flushes a pending
// save), and it is deliberately not handed to the browser: a transition waiting
// on a promise freezes the page's rendering until it resolves, and a save to a
// real instance takes seconds. What update did synchronously is animated; what
// it does after its first await lands without one.
//
// A panel with unsent work can ask before anything moves (guardMorph): a
// question put inside the update would sit under the transition's snapshot of
// the old seat, cut off by the very panel it is about. Asking first also lets
// "stay" cancel the whole change. `inPlace` marks a change that keeps the
// panel it is in, so there is nothing to ask about.
let guard = null;
export function guardMorph(fn) {
  guard = fn;
}

export function morph(update, { inPlace = false } = {}) {
  const ask = !inPlace && guard ? guard() : null;
  if (ask) {
    ask.then((go) => {
      if (go) morph(update, { inPlace });
    });
    return;
  }
  if (inside || !document.startViewTransition ||
      matchMedia("(prefers-reduced-motion: reduce)").matches) {
    update();
    return;
  }
  // A change that lands while a morph is animating joins it instead of
  // starting another. The case is common: a click on the canvas closes the
  // editor (a morph), and selecting follows while it plays — a second
  // transition would skip the first, and the panel would snap to its end
  // before morphing again. The new side of a transition is a live
  // rendering, so a new object's fields simply appear in the box on its way.
  // Only when the change is to another form than the one being morphed to is
  // the running one cut short, since its target is then wrong.
  if (running && target) {
    update();
    if (form() !== target) running.skipTransition();
    return;
  }
  // Started in this same tick and not yet applied: the click on the canvas
  // that closes a working panel is also the click that selects, both on the
  // release. Run after the first change, inside it, so that the two are one
  // morph — a second transition would skip the first and snap.
  if (running && !applied) {
    queued.push(update);
    return;
  }
  const before = form();
  if (!before) {
    update();
    return;
  }
  const from = boxOf(before);
  const root = document.documentElement;
  root.classList.add("morphing");
  const vt = document.startViewTransition(() => {
    inside = true;
    applied = true;
    try {
      update();
      for (const next of queued.splice(0)) next();
    } finally {
      inside = false;
    }
    // A panel shown by the update starts its own entrance animation (the
    // slide-in every panel has when it opens from nothing), and inside a morph
    // it would play a second fade on top of the transition's.
    for (const p of document.querySelectorAll(SEAT)) {
      for (const a of p.getAnimations()) a.finish();
    }
    // The same form with other contents — another object, the next scenario
    // of a chain — is a swap, not a change of shape: shorter, since it is what
    // arrow-walking a flow does many times a minute. Decided here, after the
    // update and before the animations are created, because only now is the
    // new form known.
    target = form();
    // An emptied seat is a third case: nothing to travel to, and it leaves
    // the way it came — the slide-in, backwards.
    //
    // A change of shape that keeps the box — two bodies of the inspector at
    // the same size, a card then a selection of several — is a swap too. The
    // shape's staggered trade, the old contents gone before the new arrive, is
    // hidden by a box on the move; in a box that stays put it left the panel
    // blank for a few frames, a blink on every shift-click.
    const box = boxOf(target);
    const kept = box && from && box.w === from.w && box.h === from.h;
    root.dataset.morph = !target ? "close" : target === before || kept ? "swap" : "shape";
    // A zone, a card and a selection are three bodies of the same inspector,
    // whose name sits at the same place in each: there is nowhere for it to
    // travel to, and a travelling snapshot is scaled by its width — a short
    // zone name drawn into a long recipe name's box grew for the length of the
    // morph. The head stays still, as in a swap; only the body changes shape.
    root.dataset.head = panelOf(target) === panelOf(before) ? "still" : "travel";
  });
  running = vt;
  target = null;
  applied = false;
  // A skipped transition (two panels visible at once, a newer morph) rejects
  // `ready`; the update has run regardless, so there is nothing to report.
  vt.ready.catch(() => {});
  vt.finished.finally(() => {
    if (running === vt) {
      root.classList.remove("morphing");
      delete root.dataset.morph;
      delete root.dataset.head;
      running = null;
      target = null;
    }
  });
}

// ---- the top bar's lists ----
//
// The same idea one level up: a list that hangs from a button is that button
// grown, so it opens out of it and folds back into it. Another transition, with
// its own name, because the seat's captures a pair of panels and this one a
// button and a list; they never run together — see below.
//
// The trigger is named on the old side and the list on the new one (and the
// other way round to close), which is all the browser needs to pair them. While
// the list is open its island is hidden (`pop-open`, which keeps its place in
// the layout): the list is what the island has become, and it is what comes
// back when the list closes.
let pop = null;
let popApplied = true;
let popQueue = [];

// islandOf is what a button turns into its panel *as*: the whole island it
// sits in, not the button alone — an island is the box that reads as one
// control on the bar. The builds pill's wrapper is its island; a button with
// neither (the search field) stands for itself.
export const islandOf = (button) => button.closest(".island, .jobs-wrap") || button;

const rendered = (el) => !!el && el.getClientRects().length > 0;

// name gives `el` the pop's name, and takes away what it draws outside its
// border box while it has it: the group draws the shadow in its place, and a
// focus ring was never meant to travel. WebKit puts a box's ink overflow in its
// picture and has no object-view-box to crop it back, so pinned top left, the
// island or the list sat as far right and down as its shadow reached, then
// jumped home at the end. Elsewhere the group's clip already hid it.
function name(el, on) {
  el.style.viewTransitionName = on ? "pop" : "";
  el.style.boxShadow = on ? "none" : "";
  el.style.outline = on ? "none" : "";
}

// morphPop runs update() — a synchronous DOM change that shows or hides `panel`
// — as the trigger turning into the panel (opening) or the panel into the
// trigger (closing). update runs a frame later, like morph's, and for the same
// reason is where focus and measuring belong; the promise settles once it has
// run, for the caller that has to wait for the panel before it can focus in it.
//
// It is a plain call when the seat is mid-morph (a document has one transition
// at a time and the seat's carries the object being read), when the trigger is
// not on screen — the bar folded it into its overflow menu, or the list was
// reached by a key — or when the user asked for less motion.
export function morphPop(button, panel, opening, update) {
  const trigger = islandOf(button);
  let applied;
  const done = new Promise((resolve) => { applied = resolve; });
  const run = () => {
    update();
    trigger.classList.toggle("pop-open", opening);
    applied();
  };
  start(trigger, panel, opening, run);
  return done;
}

function start(trigger, panel, opening, update) {
  if (inside || running || !document.startViewTransition ||
      matchMedia("(prefers-reduced-motion: reduce)").matches ||
      !rendered(trigger) || (!opening && !rendered(panel))) {
    update();
    return;
  }
  // Two changes in one tick — closing one list as another opens — are one
  // transition: the second joins the first's update.
  if (pop && !popApplied) {
    popQueue.push(update);
    return;
  }
  const from = opening ? trigger : panel;
  const to = opening ? panel : trigger;
  name(from, true);
  const root = document.documentElement;
  root.classList.add("popping");
  root.dataset.pop = opening ? "open" : "close";
  const vt = document.startViewTransition(() => {
    popApplied = true;
    update();
    for (const next of popQueue.splice(0)) next();
    // The panel's own entrance animation would play on top of the transition's.
    for (const a of panel.getAnimations()) a.finish();
    name(from, false);
    name(to, true);
  });
  pop = vt;
  popApplied = false;
  vt.ready.catch(() => {});
  vt.finished.finally(() => {
    // A newer transition may have taken over the names; clear only our own.
    name(trigger, false);
    name(panel, false);
    if (pop === vt) {
      root.classList.remove("popping");
      delete root.dataset.pop;
      pop = null;
    }
  });
}

// ---- scrims ----
//
// The palette, the shortcuts and the sheets dim the page behind them, and the
// dimming fades in with them. Hidden with its panel, it went in one frame
// while the panel folded back into its button: the whole page lit up at once,
// the largest change on screen and the only one without a transition — in
// the dark theme, a flash. The scrim is hidden all the same, so that what is
// closed is closed at once, and a copy of its colour, which catches nothing,
// fades out in its place. Watched rather than called from each close, since
// each of them has several ways out: Escape, a click outside, a choice made.
const SCRIMS = ".palette, .sheet";
new MutationObserver((records) => {
  for (const r of records) {
    const scrim = r.target;
    if (r.oldValue === null && scrim.hidden && scrim.matches(SCRIMS)) fadeScrim(scrim);
  }
}).observe(document.body, { subtree: true, attributes: true, attributeFilter: ["hidden"], attributeOldValue: true });

function fadeScrim(scrim) {
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const css = getComputedStyle(scrim);
  const ghost = document.createElement("div");
  ghost.style.cssText = `position: fixed; inset: 0; pointer-events: none; ` +
    `background: ${css.backgroundColor}; z-index: ${css.zIndex}`;
  document.body.append(ghost);
  const root = getComputedStyle(document.documentElement);
  ghost.animate({ opacity: [1, 0] }, {
    duration: parseFloat(root.getPropertyValue("--dur")) || 130,
    easing: root.getPropertyValue("--ease").trim() || "ease",
  }).finished.finally(() => ghost.remove());
}

// popSettled resolves once the transition in flight, if any, has ended. A list
// that opens on a placeholder and is filled when its read comes back must not be
// filled before: the box the transition is heading to was measured with the
// placeholder in it, and filling it mid-flight makes the box jump.
export function popSettled() {
  return pop ? pop.finished.catch(() => {}) : Promise.resolve();
}

// growPanel runs change() — which rewrites the panel's contents — and lets the
// panel's height travel from what it was to what it became, instead of jumping.
// A box whose height is `auto` cannot be transitioned by CSS, so it is measured
// before and after and animated between.
//
// A change that lands while the height is still travelling starts from where
// the box is on screen. Left running, the older animation also held the box's
// measured height, so the newer one saw no difference and did nothing: the box
// went on towards the older size and jumped to the right one at the end.
const growing = new WeakMap();
export function growPanel(panel, change) {
  const from = panel.offsetHeight;
  growing.get(panel)?.cancel();
  change();
  const to = panel.offsetHeight;
  if (!from || from === to || !panel.animate ||
      matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const css = getComputedStyle(document.documentElement);
  growing.set(panel, panel.animate([{ height: `${from}px` }, { height: `${to}px` }], {
    duration: parseFloat(css.getPropertyValue("--dur-morph")) || 260,
    easing: css.getPropertyValue("--ease-morph").trim() || "ease",
  }));
}

// openOnAnswer opens a list that is filled by a read, as one motion.
//
// Opened on a placeholder and filled when the answer comes, the list morphed
// to the placeholder's small box and then grew to the real one: two movements,
// first sideways, then down. So a list that is not open yet stays shut while
// the read runs — the button says it is working — and opens once, already
// holding its answer, at the size it will keep.
//
// A list already open (another period asked for) keeps what it shows, dimmed
// (`aria-busy` on the panel), and trades it for the answer in one movement of
// its height. Swapped for the placeholder, it shrank to one line and grew back
// a moment later — the whole list blinked out for the length of a read.
//
//   waiting()  writes the placeholder; fill(res) and fail(err) write the answer
//   mine()     says whether the answer is still the one wanted
//   open()     is the list's own open, which morphs
export async function openOnAnswer({ mine, reading, label, btn, panel, waiting, open, fill, fail }) {
  const wasOpen = !panel.hidden;
  if (wasOpen) panel.setAttribute("aria-busy", "true");
  else {
    panel.removeAttribute("aria-busy");
    waiting();
    btn.setAttribute("aria-busy", "true");
  }
  trackLoading(`list-${label}`, label, reading);
  let answer;
  try {
    answer = { ok: await reading };
  } catch (err) {
    answer = { err };
  }
  btn.removeAttribute("aria-busy");
  if (!mine()) return;
  // A render that throws is a read that could not be shown, said in the list.
  const write = () => {
    try {
      if (answer.err) fail(answer.err);
      else fill(answer.ok);
    } catch (err) {
      fail(err);
    }
  };
  if (wasOpen) {
    await popSettled();
    if (!mine()) return;
    growPanel(panel, () => {
      panel.removeAttribute("aria-busy");
      write();
    });
    return;
  }
  write();
  open();
}
