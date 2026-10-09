// A sheet whose height is pulled from its top edge.
//
// The recipe editor's result and the console's both rise from the bottom of
// their panel, and both are pulled the same way: by a grip along the top edge,
// remembered for the next opening, put back by a double click. The height is a
// custom property on the root and never a style on the sheet, so that the
// stylesheet keeps the last word — its `min-height` and its share of the panel
// when nothing was pulled.

import { getPref, setPref } from "./prefs.js";
import { morphLayout } from "./motion.js";

// pullHeight wires `grip` to resize `sheet`.
//
//   cssVar   the root property the height is written to
//   key      the pref it is remembered under
//   max      how tall it may be, asked while pulling: the room is the panel's,
//            and the panel may have been resized since
export function pullHeight({ grip, sheet, cssVar, key, max, min = 120 }) {
  const set = (px) => {
    const root = document.documentElement.style;
    if (px) root.setProperty(cssVar, `${px}px`);
    else root.removeProperty(cssVar);
  };
  set(Number(getPref(key)) || 0);

  grip.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    grip.setPointerCapture(e.pointerId);
    const bottom = sheet.getBoundingClientRect().bottom;
    const move = (ev) => set(Math.max(min, Math.min(max(), bottom - ev.clientY)));
    const up = () => {
      grip.removeEventListener("pointermove", move);
      setPref(key, sheet.offsetHeight);
    };
    grip.addEventListener("pointermove", move);
    grip.addEventListener("pointerup", up, { once: true });
  });
  grip.addEventListener("dblclick", () => {
    set(0);
    setPref(key, null);
  });
}

// wireLayout makes `button` switch `panel` between its result under the code and
// beside it, and remembers the choice. The panel's stylesheet does the rest,
// off `data-layout`: the script only says which.
//
// `moves` are the elements that change place, [element, name] — see
// morphLayout. The panel itself is among them where its width changes with the
// layout (the recipe editor), and not where it does not (the console).
export function wireLayout({ panel, button, key, moves }) {
  const set = (side) => {
    panel.dataset.layout = side ? "side" : "stack";
    button.setAttribute("aria-pressed", String(side));
  };
  set(getPref(key) === "side");
  button.addEventListener("click", () => {
    const side = panel.dataset.layout !== "side";
    morphLayout(() => set(side), moves());
    setPref(key, side ? "side" : null);
  });
}

// pullWidth is pullHeight for a sheet beside the code instead of under it: the
// grip runs along its left edge and the width is what is pulled.
export function pullWidth({ grip, sheet, cssVar, key, max, min = 240 }) {
  const set = (px) => {
    const root = document.documentElement.style;
    if (px) root.setProperty(cssVar, `${px}px`);
    else root.removeProperty(cssVar);
  };
  set(Number(getPref(key)) || 0);

  grip.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    grip.setPointerCapture(e.pointerId);
    const right = sheet.getBoundingClientRect().right;
    const move = (ev) => set(Math.max(min, Math.min(max(), right - ev.clientX)));
    const up = () => {
      grip.removeEventListener("pointermove", move);
      setPref(key, sheet.offsetWidth);
    };
    grip.addEventListener("pointermove", move);
    grip.addEventListener("pointerup", up, { once: true });
  });
  grip.addEventListener("dblclick", () => {
    set(0);
    setPref(key, null);
  });
}
