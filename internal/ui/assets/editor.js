// The recipe editor.
//
// It has no save button: a pause in typing is the save. That is a deliberate
// trade and worth being explicit about, because the thing being written to is a
// shared DSS project rather than a local file.
//
// Three rules make it safe enough to be worth it:
//
//   The save is debounced, so a burst of typing is one version in the project's
//   history rather than one per keystroke.
//
//   A save that would change nothing is dropped by the server, so a keystroke
//   and its undo leave no trace at all.
//
//   The state pill never goes quiet. An editor that saves by itself has to say
//   which of "not sent yet", "sending" and "in DSS" is true, or it is asking to
//   be trusted without evidence.
//
// Only code recipes are editable. The visual ones carry a JSON settings blob in
// the same payload field, and a text box over that is a way to corrupt a recipe
// with a stray comma; they open read-only, with the reason on screen.

import { api, apiPut } from "./api.js";
import { highlight, isHighlightable } from "./highlight.js";

// Long enough that a sentence of typing is one save, short enough that a glance
// away from the keyboard means the work is already gone.
const SAVE_DEBOUNCE = 900;

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("editor"),
  type: $("editor-type"),
  name: $("editor-name"),
  status: $("editor-status"),
  close: $("editor-close"),
  code: $("editor-code"),
  hl: $("editor-highlight"),
  note: $("editor-note"),
  open: $("editor-open"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let current = null; // the recipe on screen, as the server last knew it
let dirty = false;
let saving = false;
let timer = null;
let onClosed = () => {};

export function initEditor(options = {}) {
  ctx = { ...ctx, ...options };
  onClosed = options.onClosed || onClosed;
}

export function setEditorContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isEditorOpen() {
  return !el.panel.hidden;
}

export async function openEditor(node) {
  if (!node || node.kind !== "recipe") return;
  // A recipe in another project is read from that project, not this one.
  const project = node.foreign || ctx.project;
  const name = node.id.includes(".") ? node.id.split(".").pop() : node.id;

  el.panel.hidden = false;
  el.name.textContent = node.name || name;
  el.type.textContent = "…";
  el.code.value = "";
  el.code.readOnly = true;
  paint();
  el.note.textContent = "";
  el.note.className = "editor-note";
  el.open.href = ctx.dssURL(node);
  setStatus("", "Chargement…");

  try {
    const recipe = await api("/api/recipe", { instance: ctx.instance, project, name });
    // A second recipe opened while the first was loading wins; drop this one.
    if (el.panel.hidden || el.name.textContent !== (node.name || name)) return;

    current = { ...recipe, project };
    el.type.textContent = recipe.type || "recipe";
    el.code.value = recipe.payload || "";
    el.code.readOnly = !recipe.editable;
    paint();
    dirty = false;

    if (recipe.editable) {
      el.note.textContent = "Sauvegarde automatique. Ctrl+S pour forcer.";
      el.note.className = "editor-note";
      setStatus("saved", "À jour");
      el.code.focus();
    } else {
      el.note.textContent = recipe.reason || "Lecture seule.";
      el.note.className = "editor-note warn";
      setStatus("", "Lecture seule");
    }
  } catch (err) {
    current = null;
    el.code.value = "";
    paint();
    el.note.textContent = err.hint ? `${err.message} — ${err.hint}` : err.message;
    el.note.className = "editor-note warn";
    setStatus("error", "Échec");
  }
}

// closeEditor flushes first: a pending debounce holds keystrokes that are not in
// DSS yet, and closing a panel is not a reason to drop them.
export async function closeEditor() {
  if (el.panel.hidden) return;
  clearTimeout(timer);
  timer = null;
  if (dirty) await save();
  el.panel.hidden = true;
  current = null;
  dirty = false;
  onClosed();
}

// paint redraws the coloured copy behind the text area and lines it back up.
// Scroll has to be mirrored by hand: the two elements are stacked, not nested,
// so only one of them receives the wheel.
function paint() {
  const code = el.code.value;
  const coloured = current && isHighlightable(code);
  el.code.classList.toggle("coloured", !!coloured);
  el.hl.firstElementChild.innerHTML = coloured ? highlight(code, current.type) : "";
  syncScroll();
}

function syncScroll() {
  el.hl.scrollTop = el.code.scrollTop;
  el.hl.scrollLeft = el.code.scrollLeft;
}

function setStatus(kind, text) {
  el.status.className = "save-state" + (kind ? " " + kind : "");
  el.status.textContent = text;
}

function schedule() {
  clearTimeout(timer);
  timer = setTimeout(save, SAVE_DEBOUNCE);
}

async function save() {
  clearTimeout(timer);
  timer = null;
  if (!current || !current.editable || !dirty) return;
  if (saving) {
    // A save is already in flight. The keystrokes since are still marked dirty,
    // and the in-flight save reschedules itself when it lands.
    return;
  }

  const sent = el.code.value;
  const recipe = current;
  saving = true;
  setStatus("saving", "Enregistrement…");
  try {
    const res = await apiPut("/api/recipe", {
      instance: ctx.instance,
      project: recipe.project,
      name: recipe.name,
      payload: sent,
    });
    if (current !== recipe) return; // another recipe took the panel meanwhile
    current.payload = sent;
    // Typing continued while the request was in flight, so what is on screen is
    // not what DSS now holds.
    dirty = el.code.value !== sent;
    if (dirty) {
      setStatus("dirty", "Modifié");
      schedule();
    } else {
      setStatus("saved", res.savedAt ? `Enregistré à ${timeOf(res.savedAt)}` : "À jour");
    }
  } catch (err) {
    setStatus("error", "Échec — Ctrl+S pour réessayer");
    el.note.textContent = err.hint ? `${err.message} — ${err.hint}` : err.message;
    el.note.className = "editor-note warn";
  } finally {
    saving = false;
  }
}

function timeOf(iso) {
  const d = new Date(iso);
  return isNaN(d) ? "" : d.toLocaleTimeString("fr-FR");
}

el.code.addEventListener("input", () => {
  paint();
  if (!current || !current.editable) return;
  dirty = el.code.value !== current.payload;
  setStatus(dirty ? "dirty" : "saved", dirty ? "Modifié" : "À jour");
  if (dirty) schedule();
});

// Leaving the field is as good a signal as a pause: save now rather than wait
// out the rest of the debounce.
el.code.addEventListener("blur", () => {
  if (dirty) save();
});

el.code.addEventListener("keydown", (e) => {
  // Tab indents rather than leaving the editor, which is what a code field is
  // expected to do and what stops Tab from silently discarding the caret.
  if (e.key === "Tab") {
    e.preventDefault();
    const { selectionStart: start, selectionEnd: end, value } = el.code;
    el.code.value = value.slice(0, start) + "    " + value.slice(end);
    el.code.selectionStart = el.code.selectionEnd = start + 4;
    el.code.dispatchEvent(new Event("input"));
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
    e.preventDefault();
    save();
  }
});

el.code.addEventListener("scroll", syncScroll);

el.close.addEventListener("click", () => closeEditor());
