// Moving between the panels of the right-hand seat.
//
// The inspector, the recipe editor, the dataset settings, the composer and the
// removal panel all sit in the same place and take it from each other. Swapped
// by toggling `hidden`, one vanished and another appeared: the eye lost the
// object it was reading. Morphed, the inspector *becomes* the editor — the box
// grows to its new width and the object's name travels to where the editor
// writes it — so what changed is the view of the object, not the object.
//
// This is the View Transitions API, same-document. The browser captures the
// seat before and after the update and animates between the two; the CSS in
// app.css (search `seat`) decides how. Nothing here knows which panel is which:
// a call site says "this change moves the seat", and that is all.

// SEAT lists every panel that can occupy the right-hand seat. Only the visible
// ones are captured, and at most one is visible on either side of a change.
const SEAT = "#inspector, #editor, #dsettings, #compose, #remove";

// The transition in flight, so that one ending does not tear down the class a
// newer one still needs: a click that lands while a morph runs skips the old
// one, whose `finished` then resolves under the new one.
let running = null;

// morph runs update() — a synchronous DOM change — as a transition of the seat.
//
// Where the API is missing, or the user asked for less motion, it is a plain
// call: the change is the point, the animation is decoration.
//
// update may return a promise (closeEditor does, when it flushes a pending
// save), and it is deliberately not handed to the browser: a transition waiting
// on a promise freezes the page's rendering until it resolves, and a save to a
// real instance takes seconds. What update did synchronously is animated; what
// it does after its first await lands without one.
export function morph(update) {
  if (!document.startViewTransition ||
      matchMedia("(prefers-reduced-motion: reduce)").matches) {
    update();
    return;
  }
  const root = document.documentElement;
  root.classList.add("morphing");
  const vt = document.startViewTransition(() => {
    update();
    // A panel shown by the update starts its own entrance animation (the
    // slide-in every panel has when it opens from nothing), and inside a morph
    // it would play a second fade on top of the transition's.
    for (const p of document.querySelectorAll(SEAT)) {
      for (const a of p.getAnimations()) a.finish();
    }
  });
  running = vt;
  // A skipped transition (two panels visible at once, a newer morph) rejects
  // `ready`; the update has run regardless, so there is nothing to report.
  vt.ready.catch(() => {});
  vt.finished.finally(() => {
    if (running === vt) {
      root.classList.remove("morphing");
      running = null;
    }
  });
}
