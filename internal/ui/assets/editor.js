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

import { api, apiPost, apiPut, escapeHTML } from "./api.js";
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
  schema: $("editor-schema"),
  schemaBody: $("schema-ask-body"),
  schemaNote: $("schema-ask-note"),
  schemaApply: $("schema-apply"),
  schemaRecreate: $("schema-recreate"),
  schemaDismiss: $("schema-dismiss"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let current = null; // the recipe on screen, as the server last knew it
let dirty = false;
let saving = false;
let timer = null;
let onClosed = () => {};
let pendingSchema = null; // the outputs DSS says no longer match the code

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
    clearSchemaAsk();
    el.type.textContent = recipe.type || "recipe";
    el.code.value = recipe.payload || "";
    el.code.readOnly = !recipe.editable;
    // Setting a text area's value leaves the caret at the end of it, and
    // focusing then scrolls there — so a recipe used to open on its last line.
    // A recipe is read from the top, and that is where it opens.
    el.code.setSelectionRange(0, 0);
    el.code.scrollTop = 0;
    el.code.scrollLeft = 0;
    paint();
    dirty = false;

    if (recipe.editable) {
      el.note.textContent = "Sauvegarde automatique. Ctrl+S pour forcer.";
      el.note.className = "editor-note";
      setStatus("saved", "À jour");
      el.code.focus();
      // A recipe someone left with the question unanswered still has it: the
      // schema is out of step whether or not this window was open when it
      // happened, and only DSS knows.
      askSchema(recipe.name, project);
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
  clearSchemaAsk();
  onClosed();
}

// paint redraws the coloured copy behind the text area and lines it back up.
// Scroll has to be mirrored by hand: the two elements are stacked, not nested,
// so only one of them receives the wheel.
function paint() {
  const code = el.code.value;
  const coloured = current && isHighlightable(code);
  el.code.classList.toggle("coloured", !!coloured);
  // The trailing newline is not decoration. A text area counts a final newline
  // as one more line and a <pre> does not, so without it the coloured copy is
  // exactly one line shorter than the text it sits behind — which nothing shows
  // until the end of a long recipe, where the text area can scroll a line
  // further than the colours and every glyph lands on the wrong colour.
  el.hl.firstElementChild.innerHTML = coloured ? highlight(code, current.type) + "\n" : "";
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
      return;
    }
    setStatus("saved", res.savedAt ? `Enregistré à ${timeOf(res.savedAt)}` : "À jour");
    // What DSS's own editor puts on screen at this point: the recipe now writes
    // something its output does not declare, and someone has to say what to do
    // about it. It waits for the typing to stop — a decision put under a caret
    // that is still moving is a decision made by accident.
    showSchemaAsk(recipe, res.schema || []);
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

// ---- the output-schema question ----
//
// A SQL recipe writes whatever its SELECT returns. Change the SELECT and the
// output dataset's declared columns are out of step with it, which DSS's own
// editor raises on every save and this one used to pass over in silence — so a
// build started afterwards failed on a schema nobody had been asked about.
//
// The question is put where the code is, not in a modal: it is about what was
// just typed, and taking the keyboard away from the editor to ask it would cost
// more than it is worth. It is never answered on anyone's behalf. Updating a
// schema can drop and recreate a managed table, and that is a decision, not a
// detail — which is why the destructive form of it is a second button, spelled
// out, and never the primary one.

function clearSchemaAsk() {
  pendingSchema = null;
  el.schema.hidden = true;
  el.schemaBody.innerHTML = "";
  el.schemaRecreate.hidden = true;
  setSchemaNote("", "");
}

function setSchemaNote(text, kind) {
  el.schemaNote.textContent = text;
  el.schemaNote.className = "schema-ask-note" + (kind ? " " + kind : "");
}

// askSchema puts the question to DSS on its own, for a recipe that was opened
// rather than saved.
async function askSchema(name, project) {
  try {
    const res = await api("/api/recipe/schema", { instance: ctx.instance, project, name });
    if (!current || current.name !== name) return;
    showSchemaAsk(current, res.pending || []);
  } catch {
    // An instance that will not answer is not a problem to put on screen: the
    // recipe is open and editable either way.
  }
}

function showSchemaAsk(recipe, updates) {
  if (!updates.length) {
    clearSchemaAsk();
    return;
  }
  pendingSchema = { recipe, updates };
  el.schema.hidden = false;
  el.schemaApply.disabled = false;
  el.schemaRecreate.hidden = true;
  setSchemaNote("", "");
  el.schemaBody.innerHTML = updates.map(renderUpdate).join("");
}

// renderUpdate says what would change, column by column. A count would not be
// enough: "3 colonnes" is the same sentence whether the update adds three or
// drops three, and only one of those is worth hesitating over.
function renderUpdate(u) {
  const chips = [
    ...(u.added || []).map((c) => `<span class="schema-col add">+ ${escapeHTML(c)}</span>`),
    ...(u.removed || []).map((c) => `<span class="schema-col del">− ${escapeHTML(c)}</span>`),
    ...(u.changed || []).map((c) => `<span class="schema-col chg">${escapeHTML(c)}</span>`),
  ].join("");
  return `<div class="schema-obj"><span class="schema-obj-name">${escapeHTML(u.object)}</span>${chips}</div>`;
}

async function applySchema(dropAndRecreate) {
  if (!pendingSchema) return;
  const { recipe, updates } = pendingSchema;
  el.schemaApply.disabled = true;
  el.schemaRecreate.disabled = true;
  setSchemaNote(dropAndRecreate ? "Recréation…" : "Mise à jour…", "");
  try {
    const res = await apiPost("/api/recipe/schema", {
      instance: ctx.instance,
      project: recipe.project,
      name: recipe.name,
      objects: updates.map((u) => u.object),
      dropAndRecreate,
    });
    if (current !== recipe) return;
    clearSchemaAsk();
    if (res.updated?.length) {
      el.note.textContent = `Schéma mis à jour : ${res.updated.join(", ")}.`;
      el.note.className = "editor-note";
    }
  } catch (err) {
    // The usual refusal is a table whose columns cannot be altered where they
    // are. DSS says so in its own words, which are kept, and the way out of it
    // is offered rather than taken.
    setSchemaNote(err.message, "warn");
    el.schemaRecreate.hidden = dropAndRecreate;
  } finally {
    el.schemaApply.disabled = false;
    el.schemaRecreate.disabled = false;
  }
}

el.schemaApply.addEventListener("click", () => applySchema(false));
el.schemaRecreate.addEventListener("click", () => applySchema(true));
el.schemaDismiss.addEventListener("click", () => {
  clearSchemaAsk();
  el.code.focus();
});
