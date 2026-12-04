// A recipe laid beside the editor, to read and to copy from.
//
// It is not a second editor. Two editors would be two buffers, two saves that
// can cross and two conflicts to explain, and what a person asks of the second
// recipe is to *read* it: compare, find a clause, copy it over. So this pane
// holds code that cannot be typed in — coloured, numbered, searchable, with a
// selection that copies — and the editor stays the one place where DSS is
// written to.
//
// It lives apart from the seat (motion.js): the seat's occupant changes as one
// walks the flow, and the reference is the one thing that is meant to stay put
// while it does. Choosing the recipe to compare means clicking the canvas, which
// closes the editor; the reference outlasts that click, and is there when the
// next recipe opens. It sits to the left of whatever occupies the seat, and
// slot.js counts it in what the canvas has to keep clear of.

import { tr } from "./i18n.js";
import { api, softBreak } from "./api.js";
import { addressOf } from "./flow.js";
import { wireCodeField } from "./codefield.js";
import { wireFind } from "./find.js";
import { watchSlot } from "./slot.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("reference"),
  type: $("reference-type"),
  name: $("reference-name"),
  swap: $("reference-swap"),
  refresh: $("reference-refresh"),
  close: $("reference-close"),
  code: $("reference-code"),
  hl: $("reference-highlight"),
  gutter: $("reference-gutter"),
  note: $("reference-note"),
};

// What is on screen: where the recipe is, and what was read of it.
let shown = null;
let onClosed = () => {};
let onSwap = () => {};
// The window's own instance and project, asked for when needed: they change
// under an open reference, which is why it keeps the address it was read from.
let where = { instance: () => null, project: () => "" };
// A read that is not the latest one is dropped when it lands: the person may
// have asked for another recipe while this one was on its way.
let reading = 0;

const field = wireCodeField({
  code: el.code,
  hl: el.hl,
  gutter: el.gutter,
  type: () => shown?.type || "",
});
wireFind({ code: el.code, hl: el.hl });

export function initReference(options = {}) {
  onClosed = options.onClosed || onClosed;
  onSwap = options.onSwap || onSwap;
  where = { ...where, ...options.where };
  // Its right edge is the seat's left edge: wherever the occupant is, and as
  // wide as it is, the reference stays against it.
  watchSlot((_, seat) => el.panel.style.setProperty("--ref-r", `${Math.max(10, seat)}px`));
}

export function isReferenceOpen() {
  return !el.panel.hidden;
}

// shownReference is where the recipe on screen lives, or null.
export function shownReference() {
  return shown ? { instance: shown.instance, project: shown.project, name: shown.name } : null;
}

// openReference reads a flow node's recipe and shows it. A node of another
// project is read from that one, as the editor does.
export async function openReference(node) {
  if (!node || node.kind !== "recipe") return;
  const instance = where.instance();
  const { project, name } = addressOf(node, where.project());
  const ticket = ++reading;
  el.panel.hidden = false;
  el.name.innerHTML = softBreak(node.name || name);
  el.type.textContent = node.subType || "…";
  el.swap.disabled = true;
  setNote("Lecture…");
  // The previous recipe is on screen until the next arrives: an empty pane in
  // between would flash on every swap.
  try {
    const recipe = await api("/api/recipe", { instance, project, name });
    if (ticket !== reading) return;
    show({ ...recipe, instance, project, name, readAt: new Date() });
  } catch (err) {
    if (ticket !== reading) return;
    shown = null;
    el.code.value = "";
    field.paint();
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, true);
  }
}

// refreshReference reads the same recipe again, for when it changed since.
export function refreshReference() {
  if (!shown) return;
  const { instance, project, name } = shown;
  const ticket = ++reading;
  setNote("Lecture…");
  api("/api/recipe", { instance, project, name }).then((recipe) => {
    if (ticket !== reading) return;
    show({ ...recipe, instance, project, name, readAt: new Date() });
  }, (err) => {
    if (ticket !== reading) return;
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, true);
  });
}

export function closeReference() {
  if (el.panel.hidden) return;
  reading++;
  el.panel.hidden = true;
  shown = null;
  el.code.value = "";
  onClosed();
}

function show(recipe) {
  shown = recipe;
  el.name.innerHTML = softBreak(recipe.name);
  el.type.textContent = recipe.type || "recipe";
  el.code.value = recipe.payload || "";
  // A recipe is read from the top, like the editor's.
  el.code.setSelectionRange(0, 0);
  el.code.scrollTop = 0;
  el.code.scrollLeft = 0;
  field.paint();
  el.swap.disabled = false;
  // Another project's recipe says where it is from: the code reads the same,
  // and it is the one thing that would otherwise pass for a recipe of this flow.
  const from = recipe.project !== where.project() ? `${recipe.project} · ` : "";
  const at = recipe.readAt.toLocaleTimeString("fr-FR", { hour: "2-digit", minute: "2-digit" });
  setNote(tr(`${from}read at ${at} · read-only`, `${from}lue à ${at} · lecture seule`));
}

function setNote(text, warn = false) {
  el.note.textContent = text;
  el.note.className = "editor-note" + (warn ? " warn" : "");
}

el.close.addEventListener("click", () => closeReference());
el.refresh.addEventListener("click", () => refreshReference());
el.swap.addEventListener("click", () => onSwap());
