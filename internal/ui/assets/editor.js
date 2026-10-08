// The recipe editor.
//
// A save is a decision, not a pause. Every save DSS accepts is a commit in the
// project's Git history, so one per pause in typing drowned the history of a
// recipe in "mise à jour par DSS" lines — thirty of them in a few minutes of
// editing one query. The buffer is sent when asked (Ctrl+S, a click on the
// pill), and at the three moments where DSS has to hold what is on screen:
// before a run, before a comparison, and when the panel closes.
//
// Two rules keep that from losing work:
//
//   A save that would change nothing is dropped by the server, so a keystroke
//   and its undo leave no trace at all.
//
//   The state pill never goes quiet, and an unsent buffer is said to be unsent
//   ("Non enregistré"), in the warning colour; leaving the page with one asks
//   first. An editor that does not save by itself has to say what is not in DSS.
//
// Only code recipes are editable. The visual ones carry a JSON settings blob in
// the same payload field, and a text box over that is a way to corrupt a recipe
// with a stray comma; they open read-only, with the reason on screen.
//
// The panel also answers the question the flow comparison cannot: *is this
// recipe the same on the other instance?* Two listings see a recipe's name, type
// and schema, never a line of its code — so a query edited here and never
// deployed reads as identical over there. It is asked here rather than in the
// comparison panel because that is where the recipe is being read, it costs two
// requests instead of two per recipe of the project, and it needs no comparison
// running: the panel knows the project and the name, which is all it takes.

import { addressOf } from "./flow.js";
import { getPref, setPref } from "./prefs.js";
import { api, apiPost, apiPut, escapeHTML, softBreak } from "./api.js";
import { highlight, isHighlightable } from "./highlight.js";
import { wireCodeKeys } from "./codekeys.js";
import { wireCompletion } from "./complete.js";
import { syncGutter, moveGutter, markActive } from "./gutter.js";
import { morph, guardMorph } from "./motion.js";
import { varRowHTML } from "./variables.js";
import { sampleHTML, wireSample } from "./sample.js";
import { showHistory } from "./history.js";

const UNSAVED = "Non enregistré";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("editor"),
  type: $("editor-type"),
  name: $("editor-name"),
  status: $("editor-status"),
  close: $("editor-close"),
  code: $("editor-code"),
  hl: $("editor-highlight"),
  gutter: $("editor-gutter"),
  compare: $("editor-compare"),
  modeCode: $("editor-mode-code"),
  modeDiff: $("editor-mode-diff"),
  modeResult: $("editor-mode-result"),
  modeHistory: $("editor-mode-history"),
  history: $("editor-history"),
  result: $("editor-result"),
  dock: $("run-dock"),
  dockClose: $("run-close"),
  dockGrip: $("run-grip"),
  run: $("editor-run"),
  diff: $("editor-diff"),
  diffHead: $("editor-diff-head"),
  note: $("editor-note"),
  open: $("editor-open"),
  schema: $("editor-schema"),
  schemaBody: $("schema-ask-body"),
  schemaNote: $("schema-ask-note"),
  schemaApply: $("schema-apply"),
  schemaRecreate: $("schema-recreate"),
  schemaDismiss: $("schema-dismiss"),
  vars: $("editor-vars"),
  lint: $("editor-lint"),
  lintList: $("editor-lint-list"),
  format: $("editor-format"),
  varsList: $("editor-vars-list"),
  varsOpen: $("editor-vars-open"),
};

const leave = {
  root: $("editor-leave"),
  note: $("leave-note"),
  stay: $("leave-stay"),
  discard: $("leave-discard"),
  save: $("leave-save"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let current = null; // the recipe on screen, as the server last knew it
let dirty = false;
let saving = false;
let onClosed = () => {};
let pendingSchema = null; // the outputs DSS says no longer match the code
// The comparison, when one has been asked for on this recipe: which instance it
// was read against and what came back. Dropped whenever the panel changes
// recipe — it is an answer about one recipe on one pair of instances.
let compare = null;
// Supplied by app.js, which owns the instance list and the menu primitive. The
// editor knows neither, and should not: it knows a recipe.
let instancesToCompare = () => [];
let openInstanceMenu = null;
let onOpenVariables = () => {};
// The last run of this recipe's query: what came back, or why nothing did, and
// the text it was run on — so that a result about code that has since changed
// says so. Dropped with the recipe.
let result = null;
// Which recipe the history view was read for: it is read once per recipe, on
// the first press, and kept while the recipe stays open.
let historyOf = null;

export function initEditor(options = {}) {
  ctx = { ...ctx, ...options };
  onClosed = options.onClosed || onClosed;
  onOpenVariables = options.onOpenVariables || onOpenVariables;
  instancesToCompare = options.instancesToCompare || instancesToCompare;
  openInstanceMenu = options.openInstanceMenu || openInstanceMenu;
}

export function setEditorContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isEditorOpen() {
  return !el.panel.hidden;
}

export async function openEditor(node, { history = false } = {}) {
  if (!node || node.kind !== "recipe") return;
  // Opening another recipe replaces the buffer, which is leaving this one.
  if (!el.panel.hidden && dirty && !(await settleUnsaved(false))) return;
  // A recipe in another project is read from that project, not this one — and
  // in the instance view that is every recipe on screen.
  const { project, name } = addressOf(node, ctx.project);

  el.panel.hidden = false;
  result = null;
  historyOf = null;
  el.dock.hidden = true;
  completion.close();
  disarmRun();
  showCode();
  compare = null;
  renderCompareControl();
  el.name.innerHTML = softBreak(node.name || name);
  el.type.textContent = "…";
  el.code.value = "";
  el.code.readOnly = true;
  paint();
  el.note.textContent = "";
  el.note.className = "editor-note";
  el.open.href = ctx.dssURL(node);
  el.run.hidden = true;
  renderVariables(null);
  renderLint(null);
  setStatus("", "Chargement…");

  try {
    const recipe = await api("/api/recipe", { instance: ctx.instance, project, name });
    // A second recipe opened while the first was loading wins; drop this one.
    if (el.panel.hidden || el.name.textContent !== (node.name || name)) return;

    current = { ...recipe, project, instance: ctx.instance };
    el.run.hidden = recipe.type !== "sql_query";
    el.format.hidden = !recipe.editable || !/sql|hive|impala/i.test(recipe.type || "");
    renderCompareControl();
    clearSchemaAsk();
    renderVariables(recipe.variables);
    renderLint(recipe.lint);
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
      el.note.textContent = "Ctrl+S enregistre. : colonnes · :: tables.";
      el.note.className = "editor-note";
      setStatus("saved", "À jour");
      el.code.focus();
      // A recipe someone left with the question unanswered still has it: the
      // schema is out of step whether or not this window was open when it
      // happened, and only DSS knows.
      askSchema(recipe.name, project);
      if (history) showHistoryView();
    } else {
      if (history) showHistoryView();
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

// closeEditor asks first: the buffer holds keystrokes that are not in DSS yet,
// and a save is a commit, so whether to make one is not for the panel to decide
// by closing. Whatever closes it comes through here — Escape, the cross, a
// click on the canvas, another panel, another project.
//
// Changes of the seat that go through morph() are asked by guardMorph before
// they start, and can be called off. What reaches this point unasked — a
// reload, another project — has already started on what comes next, so
// "stay" is only offered when `cancellable`.
export async function closeEditor({ cancellable = false } = {}) {
  if (el.panel.hidden) return;
  if (dirty && !(await settleUnsaved(cancellable))) return;
  // A second close that was waiting on the same answer finds it done.
  if (el.panel.hidden) return;
  el.panel.hidden = true;
  current = null;
  dirty = false;
  compare = null;
  result = null;
  historyOf = null;
  disarmRun();
  showCode();
  clearSchemaAsk();
  renderVariables(null);
  onClosed();
}

// currentRecipe is the recipe on screen, for whoever has to come back to it.
export function currentRecipe() {
  return current ? { project: current.project, name: current.name } : null;
}

// ---- bands that fold ----
//
// Variables, remarks and the schema question share the strip under the code, and
// together they crowd it. Each folds to its header, remembered per kind — not
// per recipe, so that shutting one stays shut from one recipe to the next, and
// across the changes of variables and schema that re-render them. What the
// header says (a count, in warn colour when something is a dead end) is how a
// folded band still cannot hide what needs a decision.

const FOLD_KEY = "editor.fold.";

// glide eases a band from the height it had to the one it has now. The folded
// state is display:none, which CSS cannot transition, so the height is
// animated by hand and clipped for the duration.
function glide(band, from) {
  const to = band.offsetHeight;
  if (from === to || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const css = getComputedStyle(document.documentElement);
  band.style.overflow = "hidden";
  band.animate([{ height: from + "px" }, { height: to + "px" }], {
    duration: parseFloat(css.getPropertyValue("--dur")) * 1.6 || 200,
    easing: css.getPropertyValue("--ease").trim() || "ease",
  }).finished.catch(() => {}).finally(() => { band.style.overflow = ""; });
}

function wireFold(band) {
  const key = FOLD_KEY + band.dataset.fold;
  const toggle = band.querySelector(".fold-toggle");
  const apply = (folded) => {
    band.classList.toggle("folded", folded);
    toggle.setAttribute("aria-expanded", String(!folded));
  };
  apply(getPref(key) === "1");
  toggle.addEventListener("click", () => {
    const folded = !band.classList.contains("folded");
    const from = band.offsetHeight;
    apply(folded);
    glide(band, from);
    setPref(key, folded ? "1" : null);
  });
}

function setChip(band, text, warn) {
  const chip = band.querySelector(".fold-chip");
  chip.textContent = text;
  chip.classList.toggle("warn", !!warn);
}

[el.vars, el.lint, el.schema].forEach(wireFold);

// ---- the variables the code uses ----

// renderVariables lists each `${…}` of the code with what DSS will put there.
// The list comes from the server with each read and each save, so it describes
// the text DSS holds, never a half-typed one.
function renderVariables(vars) {
  const list = vars || [];
  el.vars.hidden = !list.length;
  const unknown = list.filter((v) => v.unknown).length;
  setChip(el.vars, unknown ? `${list.length} · ${unknown} inconnue${unknown > 1 ? "s" : ""}` : String(list.length), unknown);
  el.varsList.innerHTML = list.map(varRowHTML).join("");
}

// refreshVariables asks again after the variables themselves were edited: the
// code has not changed, what it resolves to has.
export async function refreshVariables() {
  if (!current) return;
  const recipe = current;
  try {
    const res = await api("/api/recipe", { instance: ctx.instance, project: recipe.project, name: recipe.name });
    if (current === recipe) renderVariables(res.variables);
  } catch {
    // The band keeps what it had: the recipe is still open and editable.
  }
}

el.varsOpen.addEventListener("click", () => onOpenVariables());

// ---- remarks and formatting ----
//
// Both computed in Go (dss/sqlformat.go). The remarks follow the saves; the
// formatting is put in the field as typing would be — through insertText, so
// Ctrl+Z takes it back — and saved like typing.

function renderLint(notes) {
  const list = notes || [];
  el.lint.hidden = !list.length;
  setChip(el.lint, String(list.length), list.some((n) => n.level === "warn"));
  el.lintList.innerHTML = list.map((n) => `
    <li class="lint-${n.level}" data-line="${n.line}">
      <span class="lint-line">${n.line ? `L${n.line}` : ""}</span>
      <span class="lint-msg">${escapeHTML(n.message)}</span>
    </li>`).join("");
}

el.lintList.addEventListener("click", (e) => {
  const li = e.target.closest("li[data-line]");
  const line = Number(li?.dataset.line);
  if (!line) return;
  const lines = el.code.value.split("\n");
  const at = lines.slice(0, line - 1).reduce((n, l) => n + l.length + 1, 0);
  el.code.focus();
  el.code.setSelectionRange(at, at + (lines[line - 1] || "").length);
  const lh = parseFloat(getComputedStyle(el.code).lineHeight) || 18;
  el.code.scrollTop = Math.max(0, (line - 4) * lh);
});

async function formatCode() {
  if (!current || !current.editable || el.format.hidden) return;
  const recipe = current;
  const before = el.code.value;
  try {
    const res = await apiPost("/api/recipe/format", { type: recipe.type, code: before });
    if (current !== recipe || el.code.value !== before) return; // typed meanwhile
    if (!res.changes) {
      setDiffNote("Déjà formaté : rien à changer.", "");
      return;
    }
    const { selectionStart } = el.code;
    el.code.focus();
    el.code.setSelectionRange(0, before.length);
    if (!document.execCommand("insertText", false, res.code)) {
      el.code.value = res.code;
      el.code.dispatchEvent(new Event("input"));
    }
    const at = Math.min(selectionStart, res.code.length);
    el.code.setSelectionRange(at, at);
    setDiffNote(`${res.changes} changement${res.changes > 1 ? "s" : ""} de forme. Ctrl+Z pour revenir.`, "");
  } catch (err) {
    setDiffNote(err.message, "warn");
  }
}

el.format.addEventListener("click", () => formatCode());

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
  el.hl.firstElementChild.innerHTML = coloured ? highlight(code, current.type, pairsAt()) + "\n" : "";
  syncGutter(el.gutter, el.code);
  syncScroll();
}

// pairsAt is what the highlight needs to light the caret's bracket pair: the
// caret, when the field has it and nothing is selected.
let litCaret = null;
function pairsAt() {
  const focused = document.activeElement === el.code && el.code.selectionStart === el.code.selectionEnd;
  litCaret = focused ? el.code.selectionStart : null;
  return { pairs: true, caret: litCaret };
}

// The caret moved without the text changing: the pair it lights may have. Only
// the colours are redrawn, and only when a bracket is near either caret.
function repaintPairs() {
  if (!current || !isHighlightable(el.code.value)) return;
  const v = el.code.value;
  const near = (at) => at !== null && /[()[\]{}]/.test((v[at - 1] || "") + (v[at] || ""));
  const caret = document.activeElement === el.code && el.code.selectionStart === el.code.selectionEnd
    ? el.code.selectionStart : null;
  if (caret === litCaret || (!near(caret) && !near(litCaret))) {
    litCaret = caret;
    return;
  }
  el.hl.firstElementChild.innerHTML = highlight(v, current.type, pairsAt()) + "\n";
}

// syncScroll puts the coloured copy where the text is.
//
// It moves the copy rather than scrolling it, and the difference is the whole
// bug: the text area carries scrollbars and the <pre> behind it does not, so the
// two have different client heights — ten pixels, the width this page gives a
// scrollbar — and therefore different maximum scroll offsets. At the bottom of a
// long recipe the browser clamped the copy ten pixels short of the text, and
// every glyph sat on the colour of the line above it. Nothing clamps a
// transform.
function syncScroll() {
  el.hl.firstElementChild.style.transform =
    `translate(${-el.code.scrollLeft}px, ${-el.code.scrollTop}px)`;
  // The numbers follow the lines up and down and stay put sideways: a gutter
  // that scrolled with the text would leave the window on a long line.
  moveGutter(el.gutter, el.code);
}

// One question at a time: a close that arrives while the answer is awaited
// shares it instead of asking again.
let leaving = null;

// Any change of the seat asks first while there is unsent code, and can be
// called off: that is why the question has its third button for all of them.
guardMorph(() => (!el.panel.hidden && dirty ? settleUnsaved(true) : null));

export function isLeaving() {
  return leaving !== null;
}

function settleUnsaved(cancellable) {
  leaving ??= askLeave(cancellable).finally(() => { leaving = null; });
  return leaving;
}

// askLeave resolves to whether the buffer is settled: saved, or given up on.
// A save that fails leaves the panel open with the error on its pill.
async function askLeave(cancellable) {
  const choice = await promptLeave(cancellable);
  if (choice === "stay") return false;
  if (choice === "discard") {
    dirty = false;
    return true;
  }
  while (saving) await new Promise((r) => setTimeout(r, 50));
  if (dirty) await save();
  return !dirty;
}

function promptLeave(cancellable) {
  return new Promise((resolve) => {
    const { root, note, stay, discard, save: saveBtn } = leave;
    note.textContent = `Le code de ${current?.name || "cette recipe"} n'est pas enregistré dans DSS. ` +
      "Enregistrer crée une version dans l'historique du projet.";
    stay.hidden = !cancellable;
    root.hidden = false;
    saveBtn.focus();

    const done = (choice) => {
      root.hidden = true;
      stay.onclick = discard.onclick = saveBtn.onclick = null;
      window.removeEventListener("keydown", onKey, true);
      resolve(choice);
    };
    // The shortcuts behind the sheet must not fire while it is up: Escape here
    // is "stay", or nothing when staying would leave the panel under its
    // replacement.
    const onKey = (e) => {
      if (e.key === "Tab" || e.key === "Enter" || e.key === " ") return;
      e.stopImmediatePropagation();
      if (e.key === "Escape") {
        e.preventDefault();
        if (cancellable) done("stay");
      }
    };
    window.addEventListener("keydown", onKey, true);
    stay.onclick = () => done("stay");
    discard.onclick = () => done("discard");
    saveBtn.onclick = () => done("save");
  });
}

function setStatus(kind, text) {
  el.status.className = "save-state" + (kind ? " " + kind : "");
  el.status.textContent = text;
}

async function save() {
  if (!current || !current.editable || !dirty) return;
  // A save is already in flight. The keystrokes since stay marked dirty, and
  // the pill says so when it lands.
  if (saving) return;

  const sent = el.code.value;
  const recipe = current;
  saving = true;
  setStatus("saving", "Enregistrement…");
  try {
    const res = await apiPut("/api/recipe", {
      // The instance the recipe was read from, not the one on screen now: a
      // save that is asked for while the panel is being left may land after the
      // instance has changed.
      instance: recipe.instance,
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
      setStatus("dirty", UNSAVED);
      return;
    }
    setStatus("saved", res.savedAt ? `Enregistré à ${timeOf(res.savedAt)}` : "À jour");
    renderVariables(res.variables);
    renderLint(res.lint);
    // The save is a new commit: the history read before it is one short.
    historyOf = null;
    // The other half of what a save changes: a comparison open on this recipe
    // is now about a text that no longer exists.
    refreshComparison();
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
  setStatus(dirty ? "dirty" : "saved", dirty ? UNSAVED : "À jour");
});

// The pill is the save button when there is something to save.
el.status.addEventListener("click", () => {
  if (dirty) save();
});

// The one way to lose work now: the tab closes with a buffer DSS has not seen.
window.addEventListener("beforeunload", (e) => {
  if (dirty) e.preventDefault();
});

el.code.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
    e.preventDefault();
    save();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyF") {
    e.preventDefault();
    formatCode();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && !el.run.hidden) {
    e.preventDefault();
    runQuery();
  }
});

el.code.addEventListener("scroll", syncScroll);

// The caret moves for more reasons than typing — a click, an arrow key, a drag —
// and only the document hears about all of them.
document.addEventListener("selectionchange", () => {
  if (document.activeElement === el.code) {
    markActive(el.gutter, el.code);
    repaintPairs();
  }
});
el.code.addEventListener("blur", repaintPairs);
// Completion first: its keys are taken before the field's own.
const completion = wireCompletion(el.code, {
  sources: () => current?.inputs || [],
  variables: () => current?.known || [],
  type: () => current?.type || "",
});
wireCodeKeys(el.code);
el.code.addEventListener("click", () => markActive(el.gutter, el.code));

el.close.addEventListener("click", () => morph(() => closeEditor({ cancellable: true })));

// ---- the same recipe, on another instance ----

// renderCompareControl shows the toggle only where it means something: a recipe
// is loaded, and there is another instance with a usable key to compare it to.
function renderCompareControl() {
  const targets = current ? instancesToCompare() : [];
  // The same control carries the result once there is one: three views of one
  // recipe, of which the code is always one.
  // History is always there for a loaded recipe; the comparison only where
  // there is another instance.
  el.compare.hidden = !current;
  el.modeDiff.hidden = !targets.length;
  // The result has its own sheet at the bottom; the button brings it back once
  // closed.
  el.modeResult.hidden = !result || !el.dock.hidden;
  if (el.compare.hidden) return;
  const diffOn = !el.diff.hidden;
  const resultOn = false;
  const historyOn = !el.history.hidden;
  el.modeHistory.setAttribute("aria-pressed", String(historyOn));
  el.modeCode.setAttribute("aria-pressed", String(!diffOn && !historyOn));
  el.modeDiff.setAttribute("aria-pressed", String(diffOn));
  el.modeResult.setAttribute("aria-pressed", String(resultOn));
  // The second segment names the instance once one is chosen, because from then
  // on "Comparer" is no longer what it does — it shows a comparison to prod.
  el.modeDiff.textContent = compare ? compare.instance : "Comparer";
}

// askForComparison: one other instance is not a choice, and a menu to make it
// would be a click in the way. More than one and the menu is the control.
function askForComparison() {
  const targets = instancesToCompare();
  if (!targets.length) return;
  if (targets.length === 1) {
    compareAgainst(targets[0].name);
    return;
  }
  if (!openInstanceMenu) return;
  const box = el.modeDiff.getBoundingClientRect();
  openInstanceMenu({
    x: box.left,
    y: box.bottom + 6,
    items: [
      { head: "Comparer ce code à" },
      ...targets.map((inst) => ({
        label: inst.name,
        title: inst.url,
        run: () => compareAgainst(inst.name),
      })),
    ],
  });
}

async function compareAgainst(instance) {
  if (!current) return;
  const recipe = current;
  // Against what DSS holds, not against a buffer: a pending keystroke would
  // otherwise show up as a difference with the other instance, which it is not.
  if (dirty) await save();
  if (current !== recipe) return;

  compare = { instance, loading: true };
  // Cleared before the read rather than after it: the band names the instance
  // the numbers belong to, and it must not name the previous one while the next
  // is being read.
  el.diffHead.innerHTML = "";
  showDiff();
  renderCompareControl();
  el.diff.innerHTML = `<div class="ed-note">Lecture de ${escapeHTML(recipe.name)} sur ${escapeHTML(instance)}…</div>`;
  await readComparison(recipe, instance);
  renderDiff();
}

// readComparison reads the recipe on both sides and keeps the answer, together
// with **the text it is an answer about**.
//
// That last part is what makes the comparison re-readable rather than a
// snapshot: `of` is compared to what is in the field, and a diff computed
// against a version of the code that no longer exists is never shown as though
// it were current.
async function readComparison(recipe, instance, { keepOnError = false } = {}) {
  const of = el.code.value;
  try {
    const answer = await api("/api/diff/recipe", {
      instance: ctx.instance,
      project: recipe.project,
      name: recipe.name,
      against: instance,
    });
    if (current !== recipe || !compare || compare.instance !== instance) return;
    compare = { instance, of, ...answer };
  } catch (err) {
    if (current !== recipe || !compare || compare.instance !== instance) return;
    // A read nobody asked for keeps the answer it already had rather than
    // replacing it with an error: that answer is still an answer, about an older
    // text, and its `of` is what makes the next click read again.
    if (keepOnError) return;
    compare = { instance, of, error: err.hint ? `${err.message} — ${err.hint}` : err.message };
  }
}

// refreshComparison re-reads the comparison after a save, when one is open on
// this recipe.
//
// The code that was compared is not the code that is there any more, and the
// panel used to keep showing the old answer until the recipe was closed and
// opened again. Read at the save rather than at the next click because the save
// is the moment the two texts stopped matching, and because the answer is then
// already there when the comparison is asked for.
//
// Quiet on purpose: nothing switches view, and a failure leaves the last answer
// alone rather than replacing a diff with an error under a panel nobody is
// looking at. The next click reads again anyway.
async function refreshComparison() {
  if (!compare || compare.loading || !current) return;
  const recipe = current;
  const instance = compare.instance;
  const wasShowing = !el.diff.hidden;
  await readComparison(recipe, instance, { keepOnError: true });
  if (current !== recipe || !compare || compare.instance !== instance) return;
  if (wasShowing && !el.diff.hidden) renderDiff();
}

function renderDiff() {
  if (!compare) return;
  // Nothing to head when there is no two-column gutter under it.
  el.diffHead.innerHTML = "";
  el.diffHead.hidden = true;
  const other = escapeHTML(compare.instance);
  if (compare.error) {
    el.diff.innerHTML = `<div class="ed-note warn">${escapeHTML(compare.error)}</div>`;
    setDiffNote(`Comparaison à ${compare.instance} impossible.`, "warn");
    return;
  }
  if (compare.identical) {
    el.diff.innerHTML = `<div class="ed-note">Ce code est le même sur ${other}, ligne pour ligne.</div>`;
    setDiffNote(`Identique à ${compare.instance}.`, "");
    return;
  }
  if (compare.tooLong) {
    el.diff.innerHTML =
      `<div class="ed-note warn">Le code diffère de celui de ${other}, mais les deux sont trop longs
       pour être comparés ligne à ligne.</div>`;
    setDiffNote(`Différent de ${compare.instance}.`, "warn");
    return;
  }
  // Each side's own language: a line that only exists over there is written in
  // the recipe that is over there, and painting it with this one's syntax is
  // painting Python as SQL. They are usually the same and the difference is
  // exactly the case worth getting right.
  const hereType = compare.hereType || (current ? current.type : "");
  const thereType = compare.thereType || hereType;
  const lines = compare.lines || [];
  let added = 0;
  let removed = 0;
  // The gutter is as wide as the highest line number on either side, in
  // characters of the code's own font — the same rule and the same custom
  // property as the editor's own gutter, so the two views read as one thing.
  let widest = 0;
  for (const l of lines) widest = Math.max(widest, l.here || 0, l.there || 0);
  el.diff.style.setProperty("--gut-w", String(Math.max(widest, 1)).length + "ch");

  // Two columns: this file first, the other instance second. That order is the
  // point — the first column is the very column that was under the code a click
  // ago, so a line number read in the editor is in the same place here, and the
  // second says where the same line sits over there. A line only one side has is
  // numbered on that side alone, which is what makes the drift readable.
  // The numbers and the mark travel together, in one box that stays against the
  // left edge while the code scrolls sideways under it. Three sticky cells would
  // each need to know the width of the ones before it; one does not.
  const gutter = (l, mark) =>
    `<span class="ed-side">` +
    `<span class="ed-num ed-num-here">${l.here || ""}</span>` +
    `<span class="ed-num ed-num-there">${l.there || ""}</span>` +
    `<span class="ed-mark">${mark}</span></span>`;

  // Which column is which, in the panel's own chrome rather than on the code:
  // an opaque label floating over the text is a sticker, and it covered the line
  // it sat on.
  el.diffHead.innerHTML =
    `Numéros de ligne : <b>${escapeHTML(ctx.instance)}</b>, puis <b>${escapeHTML(compare.instance)}</b>`;
  el.diffHead.hidden = el.diff.hidden;

  // The rows live in a box as wide as the widest of them, so that every tint
  // runs the full width of the scroll rather than stopping where its own line
  // happens to end.
  el.diff.innerHTML = `<div class="ed-rows">` + lines
    .map((l) => {
      if (l.kind === "@") {
        return `<div class="ed-line ed-fold">${gutter(l, "")}<span>${escapeHTML(l.text)}</span></div>`;
      }
      const kind = l.kind === "+" ? "ed-add" : l.kind === "-" ? "ed-del" : "ed-keep";
      if (l.kind === "+") added++;
      if (l.kind === "-") removed++;
      // Coloured line by line rather than as one block: a diff is not a text, its
      // lines come from two files, and highlighting the concatenation would leak
      // an unterminated string from one side onto the other.
      const type = l.kind === "-" ? thereType : hereType;
      const code = isHighlightable(l.text) ? highlight(l.text, type) : escapeHTML(l.text);
      return `<div class="ed-line ${kind}">${gutter(l, escapeHTML(l.kind.trim()))}<code>${code}</code></div>`;
    })
    .join("") + `</div>`;
  setDiffNote(
    `${ctx.instance} → ${compare.instance} · +${added} ici, −${removed} là-bas · lecture seule.`,
    ""
  );
}

// setDiffNote writes in the footer where the save hint goes. What it replaced is
// put back by showCode, so leaving the comparison leaves the panel as it was.
function setDiffNote(text, kind) {
  el.note.textContent = text;
  el.note.className = "editor-note" + (kind ? " " + kind : "");
}

function showDiff() {
  el.history.hidden = true;
  el.diff.hidden = false;
  el.diffHead.hidden = !el.diffHead.innerHTML;
  el.code.hidden = true;
  el.hl.hidden = true;
  el.gutter.hidden = true;
  setStatus("", "Comparaison");
  renderCompareControl();
}

function showCode() {
  el.diff.hidden = true;
  el.history.hidden = true;
  el.diffHead.hidden = true;
  el.code.hidden = false;
  el.hl.hidden = false;
  el.gutter.hidden = false;
  if (!current) return;
  if (current.editable) {
    el.note.textContent = "Ctrl+S enregistre. : colonnes · :: tables.";
    el.note.className = "editor-note";
    setStatus(dirty ? "dirty" : "saved", dirty ? UNSAVED : "À jour");
    el.code.focus();
  } else {
    el.note.textContent = current.reason || "Lecture seule.";
    el.note.className = "editor-note warn";
    setStatus("", "Lecture seule");
  }
  renderCompareControl();
}

el.modeCode.addEventListener("click", () => morph(showCode, { inPlace: true }));
el.modeDiff.addEventListener("click", () => morph(() => {
  // Already read against this instance, about the text that is still in the
  // field: show it again rather than read it twice. Anything else — the code
  // has changed since, or there are several instances and the menu is the
  // control — goes and reads.
  if (compare && !compare.loading && compare.of === el.code.value && instancesToCompare().length === 1) {
    showDiff();
    renderDiff();
    return;
  }
  askForComparison();
}, { inPlace: true }));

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
  const n = (k) => updates.reduce((t, u) => t + (u[k] || []).length, 0);
  setChip(el.schema, [n("added") && `+${n("added")}`, n("removed") && `−${n("removed")}`, n("changed") && `~${n("changed")}`].filter(Boolean).join(" "), true);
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

// ---- running the query ----
//
// What the recipe returns, without building it: the query DSS holds, with its
// variables replaced, sent to the connection its inputs share and limited in
// that database's own dialect. All of that is decided in Go; this asks, draws
// the rows, and arms the button when the database cannot be told to stop.

const RUN_ARM_MS = 6000;
let runArm = null;
// What the armed press stands for: "whole" (the query cannot be limited) or
// "writes" (the script changes more than its session). Writes accepted stay
// accepted across the second question, so that one choice is not asked twice.
let runArmKind = "";
let writesOk = false;

function disarmRun() {
  clearTimeout(runArm);
  runArm = null;
  runArmKind = "";
  el.run.classList.remove("armed");
  el.run.textContent = "Exécuter";
}

async function runQuery(statement = 0) {
  if (!current || el.run.hidden) return;
  const recipe = current;
  const unbounded = runArmKind === "whole";
  writesOk = runArmKind === "writes" || (writesOk && !!runArm);
  disarmRun();
  // What DSS holds is what runs: a pending keystroke is saved first, so the
  // rows are those of the code on screen.
  if (dirty) await save();
  if (current !== recipe) return;

  result = { loading: true, of: el.code.value };
  showResult();
  el.result.innerHTML = `<div class="ed-note">Exécution de ${escapeHTML(recipe.name)}…</div>`;
  try {
    const res = await apiPost("/api/recipe/run", {
      instance: ctx.instance,
      project: recipe.project,
      name: recipe.name,
      unbounded,
      writes: writesOk,
      statement,
    });
    if (current !== recipe) return;
    if (res.statements) {
      result = { statements: res.statements, why: res.why, variables: res.variables, of: el.code.value };
    } else if (res.willWrite) {
      // A script that changes more than its session is not a read, and what
      // it would do is said before anything is sent: the button arms, the
      // statements are on screen, and the second press is the choice.
      result = { willWrite: res.willWrite, sql: res.pending, variables: res.variables, of: el.code.value };
      el.run.classList.add("armed");
      el.run.textContent = "Exécuter et écrire";
      runArmKind = "writes";
      runArm = setTimeout(disarmRun, RUN_ARM_MS);
    } else if (res.needsConfirm) {
      // The database cannot be told to stop after a hundred rows, so the whole
      // query would run for them. That is a cost someone chooses, not one a
      // click incurs: the button arms, the reason is on screen, and the second
      // press is the choice.
      result = { confirm: res, of: el.code.value };
      el.run.classList.add("armed");
      el.run.textContent = "Exécuter en entier";
      runArmKind = "whole";
      runArm = setTimeout(disarmRun, RUN_ARM_MS);
    } else {
      result = { data: res, of: el.code.value };
    }
  } catch (err) {
    if (current !== recipe) return;
    result = { error: err.hint ? `${err.message} — ${err.hint}` : err.message, of: el.code.value };
  }
  renderResult();
}

// showResult raises the sheet; the code stays where it is, above it.
function showResult() {
  el.dock.hidden = false;
  renderCompareControl();
}

function hideResult() {
  el.dock.hidden = true;
  renderCompareControl();
}

el.dockClose.addEventListener("click", () => {
  hideResult();
  el.code.focus();
});

// The sheet's height is pulled from its top edge and remembered for the next
// one; a double click puts it back.
const DOCK_KEY = "dku.runDockH";
function setDockHeight(px) {
  if (px) document.documentElement.style.setProperty("--run-h", `${px}px`);
  else document.documentElement.style.removeProperty("--run-h");
}
setDockHeight(Number(getPref(DOCK_KEY)) || 0);
el.dockGrip.addEventListener("pointerdown", (e) => {
  e.preventDefault();
  el.dockGrip.setPointerCapture(e.pointerId);
  const bottom = el.dock.getBoundingClientRect().bottom;
  const move = (ev) => setDockHeight(Math.max(120, Math.min(el.panel.offsetHeight - 220, bottom - ev.clientY)));
  const up = () => {
    el.dockGrip.removeEventListener("pointermove", move);
    setPref(DOCK_KEY, el.dock.offsetHeight);
  };
  el.dockGrip.addEventListener("pointermove", move);
  el.dockGrip.addEventListener("pointerup", up, { once: true });
});
el.dockGrip.addEventListener("dblclick", () => {
  setDockHeight(0);
  setPref(DOCK_KEY, null);
});

function renderResult() {
  if (!result || result.loading) return;
  const stale = result.of !== el.code.value
    ? `<div class="ed-note warn">Résultat du code tel qu'il était à l'exécution : il a changé depuis.</div>`
    : "";
  if (result.error) {
    el.result.innerHTML = stale + `<div class="ed-note warn">${escapeHTML(result.error)}</div>`;
    setDiffNote("Exécution impossible.", "warn");
    return;
  }
  if (result.statements) {
    const list = result.statements;
    el.result.innerHTML = stale +
      `<div class="ed-note warn">Ce texte contient ${list.length} instructions. ${escapeHTML(result.why || "")}
       Une seule s'exécute ici, et les autres ne sont pas lancées : si l'une dépend d'une instruction qui crée ou règle quelque chose,
       son résultat ne sera pas celui de la recipe. Choisissez laquelle lire.</div>` +
      `<div class="ed-stmts">` + list.map((st) =>
        `<button class="btn" data-stmt="${st.index}"${st.read ? "" : " disabled"}>` +
        `<b>${st.index}${st.index === list.length ? " · dernière" : ""}</b> ` +
        `<code>${escapeHTML(st.preview)}</code>${st.read ? "" : " <i>(n'est pas une lecture)</i>"}</button>`).join("") + `</div>`;
    el.result.querySelectorAll("[data-stmt]").forEach((b) =>
      b.addEventListener("click", () => runQuery(Number(b.dataset.stmt))));
    setDiffNote("Rien n'a été exécuté.", "warn");
    return;
  }
  if (result.willWrite) {
    el.result.innerHTML = stale +
      `<div class="ed-note warn">Ce texte change plus que sa session : ${result.willWrite.length > 1 ? "ces instructions peuvent" : "cette instruction peut"} modifier des données qui lui survivent.
       Appuyez de nouveau sur « Exécuter et écrire » pour le lancer tel quel.</div>` +
      `<ol class="smp-steps ed-writes">` + result.willWrite.map((st) =>
        `<li><b>${st.index}</b> <code>${escapeHTML(st.preview)}</code></li>`).join("") + `</ol>` +
      sentHTML(result.sql, result.variables);
    setDiffNote("Rien n'a été exécuté.", "warn");
    return;
  }
  if (result.confirm) {
    const c = result.confirm;
    el.result.innerHTML = stale +
      `<div class="ed-note warn">Cette requête ne peut pas être limitée côté base (${escapeHTML(c.why || "")}) :
       elle s'exécuterait en entier, pour n'en lire que les premières lignes.
       Appuyez de nouveau sur « Exécuter en entier » pour la lancer quand même.</div>` +
      sentHTML(c.pending, c.variables);
    setDiffNote("Rien n'a été exécuté.", "warn");
    return;
  }
  const r = result.data;
  // Said when DSS was bypassed: the rows came with the token's rights, not
  // with the connection's.
  const where = r.target.direct
    ? `${r.target.direct}, pour ${r.target.connection}`
    : `${r.target.connection} (${r.target.type})`;
  const head = `${where} · ${humanMS(r.elapsedMs)}` +
    (r.steps && r.steps.length > 1 ? ` · ${r.steps.length} instructions, une session` : "");
  const notes = [...(r.notes || [])];
  if (!r.sent.bounded) notes.unshift(`Requête exécutée en entier : ${r.sent.why}.`);
  const shown = { ...r, notes };
  el.result.innerHTML = stale + sampleHTML(shown, { head }) + sentHTML(r.sent, r.variables, r.steps);
  // Sorting only: a query's result is read again by running it, not through
  // a filter.
  wireSample(el.result, shown, { openMenu: openInstanceMenu, notify: setDiffNote });
  // A script's temporary tables live as long as its session and no longer.
  setDiffNote(r.wrote
    ? `Exécuté tel quel : ce texte pouvait modifier des données dans ${r.target.connection}.`
    : r.steps
    ? `Rien n'a été écrit durablement dans ${r.target.connection} : la session n'a laissé que des tables temporaires.`
    : `Lecture seule : rien n'a été écrit dans ${r.target.connection}.`, "");
}

// sentHTML is the query exactly as it went to the database — variables
// replaced, limit added — folded under the rows: it is what to read when the
// rows are not the ones expected.
function sentHTML(sent, variables, steps) {
  if (!sent || !sent.sql) return "";
  const vars = (variables || []).filter((v) => !v.unknown)
    .map((v) => `\${${v.name}} = ${v.value}`).join(" · ");
  // A script: the order they ran in, and which one the rows are from.
  const script = steps && steps.length > 1;
  const order = (script ? steps : []).map((st) =>
    `<li><b>${st.index}</b> <code>${escapeHTML(st.preview)}</code>${st.index === steps.length ? " <i>(le résultat)</i>" : ""}</li>`).join("");
  return `<details class="smp-sent"><summary>${script ? `Session de ${steps.length} instructions, exécutées dans l'ordre` : "Requête envoyée"}${vars ? ` · ${escapeHTML(vars)}` : ""}</summary>` +
    (order ? `<ol class="smp-steps">${order}</ol>` : "") +
    `<pre>${escapeHTML(sent.sql)}</pre></details>`;
}

function humanMS(ms) {
  if (!ms || ms < 1000) return `${ms || 0} ms`;
  return `${(ms / 1000).toFixed(1)} s`;
}

el.run.addEventListener("click", () => runQuery());
el.modeResult.addEventListener("click", () => {
  if (!result) return;
  showResult();
  renderResult();
});

// ---- the recipe's history ----

function showHistoryView() {
  if (!current) return;
  el.diff.hidden = true;
  el.diffHead.hidden = true;
  el.code.hidden = true;
  el.hl.hidden = true;
  el.gutter.hidden = true;
  el.history.hidden = false;
  setStatus("", "");
  setDiffNote("Lu dans l'historique Git du projet · lecture seule.", "");
  renderCompareControl();
  const key = current.project + "/" + current.name;
  if (historyOf === key) return;
  historyOf = key;
  showHistory(el.history, {
    instance: ctx.instance,
    project: current.project,
    kind: "recipe",
    name: current.name,
    type: current.type,
  });
}

el.modeHistory.addEventListener("click", () => morph(showHistoryView, { inPlace: true }));
