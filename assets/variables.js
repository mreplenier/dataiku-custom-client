// A project's variables.
//
// Two scopes edited as JSON, the way DSS shows them, and above them the answer
// the JSON does not give: for each name, the value a recipe will actually see
// and the scope it comes from. A local variable quietly hiding a standard one
// is how an automation node ends up closing its books on a different date from
// the design node, and it only shows once both are read together — which is
// done in Go, like every other lookup here.
//
// It saves on demand, like a dataset's settings and for the same reason: a
// variable changes what every SQL recipe of the project runs, and half a JSON
// object is not a state to leave in DSS because someone paused.

import { api, apiPut, escapeHTML } from "./api.js";
import { highlight } from "./highlight.js";
import { syncGutter, moveGutter, markActive } from "./gutter.js";
import { morph } from "./motion.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("variables"),
  title: $("vars-title"),
  status: $("vars-status"),
  close: $("vars-close"),
  count: $("vars-count"),
  rows: $("vars-rows"),
  instance: $("vars-instance"),
  note: $("vars-note"),
  save: $("vars-save"),
};

// The two code areas, each a text area over its coloured copy.
const areas = {
  local: { code: $("vars-local"), hl: $("vars-local-hl"), gutter: $("vars-local-gutter") },
  standard: { code: $("vars-std"), hl: $("vars-std-hl"), gutter: $("vars-std-gutter") },
};

let ctx = { instance: null, project: null };
let current = null; // the variables as the server last read them
let back = null; // what closing gives the seat back to
let onDismissed = () => {};
let onSaved = () => {};

export function initVariables(options = {}) {
  onDismissed = options.onDismissed || onDismissed;
  onSaved = options.onSaved || onSaved;
}

export function setVariablesContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isVariablesOpen() {
  return !el.panel.hidden;
}

export function closeVariablesPanel() {
  el.panel.hidden = true;
  current = null;
  back = null;
}

// dismissVariablesPanel closes and hands the seat back: to the recipe it was
// opened from, when it was, or to the inspector.
export function dismissVariablesPanel() {
  const to = back;
  closeVariablesPanel();
  if (to) to();
  else onDismissed();
}

// openVariablesPanel shows the project's variables. `from` is what closing
// returns to — the recipe editor, when the panel was opened from its band.
export async function openVariablesPanel({ from = null } = {}) {
  if (!ctx.project) return;
  const project = ctx.project;
  el.panel.hidden = false;
  back = from;
  current = null;
  el.title.textContent = project;
  el.rows.innerHTML = "";
  el.count.textContent = "";
  el.instance.hidden = true;
  for (const a of Object.values(areas)) {
    a.code.value = "";
    a.code.readOnly = true;
    paint(a);
  }
  el.save.disabled = true;
  setStatus("", "Chargement…");
  setNote("", "");
  try {
    const res = await api("/api/variables", { instance: ctx.instance, project });
    if (el.panel.hidden || ctx.project !== project) return;
    fill(res, { resetText: true });
  } catch (err) {
    setStatus("error", "Échec");
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, "warn");
  }
}

function fill(res, { resetText }) {
  current = res;
  const rows = res.rows || [];
  el.count.textContent = rows.length ? String(rows.length) : "";
  el.rows.innerHTML = rows.length
    ? rows.map(varRowHTML).join("")
    : `<li class="ds-empty">Aucune variable définie.</li>`;
  el.instance.hidden = !res.instanceUnread;
  el.instance.textContent = res.instanceUnread
    ? `Les variables de l'instance n'ont pas pu être lues (${res.instanceUnread}) : une variable qui n'est ni ici ni là peut en être une.`
    : "";
  if (resetText) {
    areas.local.code.value = res.local;
    areas.standard.code.value = res.standard;
  }
  areas.local.code.readOnly = !res.localEditable;
  areas.standard.code.readOnly = !res.standardEditable;
  for (const a of Object.values(areas)) {
    a.code.setSelectionRange(0, 0);
    paint(a);
  }
  refresh();
  if (res.reason) setNote(res.reason, "warn");
}

// varRowHTML is one variable as both this panel and the recipe editor list it:
// its name, the value that wins, where it comes from, and what it hides or why
// it has no value. Exported so the two lists cannot disagree on the wording.
export function varRowHTML(v) {
  const sub = [];
  for (const s of v.shadows || []) {
    sub.push(`masque la ${SCOPE_WORDS[s.scope] || s.scope} : ${s.value === "" ? "(vide)" : s.value}`);
  }
  if (v.note) sub.push(v.note);
  if (v.lines && v.lines.length) {
    sub.push((v.lines.length > 1 ? "lignes " : "ligne ") + v.lines.join(", "));
  }
  const value = v.unknown
    ? "inconnue"
    : v.scope === "partition"
    ? "selon la partition"
    : v.value === ""
    ? "(vide)"
    : v.value;
  return `<li class="${v.unknown ? "vars-unknown" : ""}">
      <span class="vars-name">\${${escapeHTML(v.name)}}</span>
      <span class="vars-value">${escapeHTML(value)}</span>
      <span class="vars-scope">${escapeHTML(SCOPE_WORDS[v.scope] || "")}</span>
      ${sub.length ? `<span class="vars-sub">${escapeHTML(sub.join(" · "))}</span>` : ""}
    </li>`;
}

const SCOPE_WORDS = {
  local: "locale",
  standard: "standard",
  instance: "instance",
  declared: "déclarée",
  builtin: "intégrée",
  partition: "partition",
};

function paint(a) {
  a.hl.firstElementChild.innerHTML = highlight(a.code.value, "json") + "\n";
  a.code.classList.add("coloured");
  syncGutter(a.gutter, a.code);
  syncScroll(a);
}

function syncScroll(a) {
  a.hl.firstElementChild.style.transform =
    `translate(${-a.code.scrollLeft}px, ${-a.code.scrollTop}px)`;
  moveGutter(a.gutter, a.code);
}

// changed is the scopes whose text differs from what was read. The server
// compares values, not text, and drops a save that changes none.
function changed() {
  if (!current) return {};
  const out = {};
  if (current.localEditable && areas.local.code.value !== current.local) out.local = areas.local.code.value;
  if (current.standardEditable && areas.standard.code.value !== current.standard) {
    out.standard = areas.standard.code.value;
  }
  return out;
}

function refresh() {
  const edits = changed();
  const dirty = Object.keys(edits).length > 0;
  el.save.disabled = !dirty;
  if (!current) return;
  const editable = current.localEditable || current.standardEditable;
  setStatus(dirty ? "dirty" : editable ? "saved" : "", dirty ? "Modifié" : editable ? "À jour" : "Lecture seule");
}

function setStatus(kind, text) {
  el.status.className = "save-state" + (kind ? " " + kind : "");
  el.status.textContent = text;
}

function setNote(text, kind) {
  el.note.textContent = text;
  el.note.className = "editor-note" + (kind ? " " + kind : "");
}

async function save() {
  const edits = changed();
  if (!current || !Object.keys(edits).length) return;
  const base = {};
  for (const scope of Object.keys(edits)) base[scope] = current[scope];
  el.save.disabled = true;
  setStatus("saving", "Enregistrement…");
  setNote("", "");
  try {
    const res = await apiPut("/api/variables", {
      instance: ctx.instance,
      project: current.project,
      ...edits,
      base,
    });
    fill(res, { resetText: true });
    setStatus("saved", res.savedAt ? "Enregistré" : "À jour");
    if (!res.savedAt) setNote("Mêmes valeurs que dans DSS : rien n'a été écrit.", "");
    onSaved();
  } catch (err) {
    setStatus("error", "Échec");
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, "warn");
    el.save.disabled = false;
  }
}

for (const a of Object.values(areas)) {
  a.code.addEventListener("input", () => {
    paint(a);
    refresh();
  });
  a.code.addEventListener("scroll", () => syncScroll(a));
  a.code.addEventListener("click", () => markActive(a.gutter, a.code));
  a.code.addEventListener("keydown", (e) => {
    if (e.key === "Tab") {
      e.preventDefault();
      const { selectionStart: start, selectionEnd: end, value } = a.code;
      a.code.value = value.slice(0, start) + "  " + value.slice(end);
      a.code.selectionStart = a.code.selectionEnd = start + 2;
      a.code.dispatchEvent(new Event("input"));
      return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      save();
    }
  });
}
document.addEventListener("selectionchange", () => {
  for (const a of Object.values(areas)) {
    if (document.activeElement === a.code) markActive(a.gutter, a.code);
  }
});

el.save.addEventListener("click", save);
el.close.addEventListener("click", () => morph(dismissVariablesPanel));
