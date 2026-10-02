// A dataset's settings.
//
// The flow view answers what a project is made of and how it fits together. This
// answers what one object of it actually *is*: which connection it lives on,
// which table it writes, what it is called — the questions that used to mean
// leaving for DSS and finding the same object again there.
//
// Two rules shape it.
//
//   It saves on demand. The recipe editor saves by itself, and that is right for
//   code: a keystroke is small, a version is cheap, and the undo is another
//   keystroke. A connection is not small. Half a connection name is a dataset
//   pointing at nothing, so nothing here leaves the window until someone says so.
//
//   Renaming is its own action, with its own button. DSS rewrites every recipe
//   that reads or writes the dataset when a name changes; a text field that did
//   that on blur would be a text field that reorganises a project.

import { addressOf } from "./flow.js";
import { api, apiPost, apiPut, escapeHTML, softBreak } from "./api.js";
import { morph } from "./motion.js";
import { sampleHTML, wireSample } from "./sample.js";
import { showHistory } from "./history.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("dsettings"),
  type: $("ds-type"),
  title: $("ds-title"),
  status: $("ds-status"),
  close: $("ds-close"),
  name: $("ds-name"),
  rename: $("ds-rename"),
  connections: $("ds-connections"),
  storage: $("ds-storage"),
  managed: $("ds-managed"),
  desc: $("ds-desc"),
  tags: $("ds-tags"),
  chips: $("ds-tag-chips"),
  columns: $("ds-columns"),
  body: $("ds-body"),
  compare: $("ds-compare"),
  modeSettings: $("ds-mode-settings"),
  modeDiff: $("ds-mode-diff"),
  modeData: $("ds-mode-data"),
  data: $("ds-data"),
  modeHistory: $("ds-mode-history"),
  history: $("ds-history"),
  diff: $("ds-diff"),
  diffHead: $("ds-diff-head"),
  colCount: $("ds-col-count"),
  note: $("ds-note"),
  save: $("ds-save"),
};

let ctx = { instance: null, project: null };
let current = null; // the settings as the server last confirmed them
// The project this panel is talking to. Usually the window's, but in the
// instance view every object on screen belongs to some other one, so it is
// read off the node and kept for as long as the panel is open.
let owner = null;
let onRenamed = () => {};
let onSaved = () => {};
// Closing with the panel's own cross, which app.js answers by giving the seat
// back to what the panel was opened from.
let onDismissed = () => {};
// The comparison, when one has been asked for on this dataset: which instance it
// was read against and what came back. Dropped whenever the panel changes
// dataset — it is an answer about one schema on one pair of instances.
let compare = null;
// Supplied by app.js, which owns the instance list and the menu primitive — the
// same arrangement as the recipe editor's, and for the same reason: this panel
// knows a dataset, not a configuration.
let instancesToCompare = () => [];
let openInstanceMenu = null;
// The first rows, once asked for: kept while the panel stays on this dataset,
// dropped with it. Asked for, never read ahead — a dataset is streamed whole
// unless the reader hangs up, and nobody should pay for rows they did not ask
// to see.
let sample = null;
// The filter the rows are read through: terms, in the shape the server turns
// into a DSS formula. Kept while the panel stays on this dataset, so that
// going to Réglages and back finds the same rows.
let terms = [];
// The columns and operators of the last read that came back — what the filter
// form offers. Kept apart from the sample because a filtered read that fails
// still needs a form to fix the filter with.
let shape = null;
// The sort on screen, and the column the filter form is open on — null when
// it is closed.
let dataSort = null;
let composing = null;
// Which dataset the history view was read for; see the editor's.
let historyOf = null;

export function initDatasetPanel(options = {}) {
  onRenamed = options.onRenamed || onRenamed;
  onSaved = options.onSaved || onSaved;
  instancesToCompare = options.instancesToCompare || instancesToCompare;
  openInstanceMenu = options.openInstanceMenu || openInstanceMenu;
  onDismissed = options.onDismissed || onDismissed;
}

export function setDatasetContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isDatasetPanelOpen() {
  return !el.panel.hidden;
}

export function closeDatasetPanel() {
  el.panel.hidden = true;
  current = null;
  compare = null;
  resetData();
  showSettings();
}

function resetData() {
  sample = null;
  terms = [];
  shape = null;
  dataSort = null;
  composing = null;
}

// openDatasetPanel shows one dataset's settings. Only a dataset this project
// owns: a foreign one is another project's object, and the place to change it is
// there — the same rule the build and the editor already follow.
export async function openDatasetPanel(node, { data = false, history = false } = {}) {
  if (!node || node.kind !== "dataset") return;
  if (node.foreign) {
    setNote(`${node.name} appartient au projet ${node.foreign} : à modifier depuis là.`, "warn");
    return;
  }

  const address = addressOf(node, ctx.project);
  owner = address.project;

  el.panel.hidden = false;
  el.title.innerHTML = softBreak(node.name);
  el.type.textContent = node.subType || "dataset";
  current = null;
  compare = null;
  resetData();
  historyOf = null;
  showSettings();
  setStatus("", "Chargement…");
  setNote("", "");
  el.save.disabled = true;
  el.rename.disabled = true;

  try {
    const res = await api("/api/dataset", {
      instance: ctx.instance,
      project: owner,
      name: address.name,
    });
    if (el.panel.hidden || el.title.textContent !== node.name) return;
    fill(res);
    if (data) readSample();
    else if (history) showHistoryView();
  } catch (err) {
    setStatus("error", "Échec");
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, "warn");
  }
}

function fill(res) {
  // A read or a save: either way, a history read before is not to be reused.
  historyOf = null;
  const s = res.settings || {};
  current = { ...s, editable: res.editable, savedName: s.name };

  el.type.textContent = s.type || "dataset";
  el.title.innerHTML = softBreak(s.name || "");
  el.name.value = s.name || "";
  renderStorage(s.storage || []);
  el.desc.value = s.shortDesc || "";
  el.tags.value = (s.tags || []).join(", ");
  renderChips();

  el.managed.hidden = !s.managed;
  el.managed.textContent = s.managed
    ? "Dataset managé : DSS possède les données autant que la définition. Changer sa connexion ne déplace pas ce qui est déjà écrit."
    : "";

  el.connections.innerHTML = (res.connections || [])
    .map((c) => `<option value="${escapeHTML(c)}"></option>`)
    .join("");

  renderCompareControl();

  const columns = s.columns || [];
  el.colCount.textContent = columns.length ? String(columns.length) : "";
  el.columns.innerHTML = columns.length
    ? columns
        .map(
          (c) =>
            `<li><span>${escapeHTML(c.name)}</span>` +
            `<span class="ds-col-type">${escapeHTML(c.type || "")}</span></li>`,
        )
        .join("")
    : `<li class="ds-empty">Aucune colonne déclarée.</li>`;

  for (const input of [el.name, el.desc, el.tags, ...storageInputs()]) {
    input.disabled = !res.editable;
  }
  if (res.editable) {
    setStatus("saved", "À jour");
    setNote("", "");
  } else {
    setStatus("", "Lecture seule");
    setNote(res.reason || "Lecture seule.", "warn");
  }
  el.save.disabled = true;
  el.rename.disabled = true;
}

// renderStorage writes the address fields the dataset actually has, in the order
// the server put them: the widest container first, the object itself last. A
// field with no value still appears — it is part of this dataset's address and
// leaving it out would hide that it is empty — but one the dataset does not have
// at all never does.
function renderStorage(fields) {
  el.storage.innerHTML = fields
    .map((f) => {
      // The connection is the only field with suggestions: they are the
      // connections this project's own datasets already sit on.
      const list = f.key === "connection" ? ` list="ds-connections"` : "";
      return `<div class="field${f.wide ? " field-wide" : ""}">
        <label class="field-label" for="ds-p-${escapeHTML(f.key)}">${escapeHTML(f.label)}</label>
        <input id="ds-p-${escapeHTML(f.key)}" class="input mono" data-key="${escapeHTML(f.key)}"${list}
               spellcheck="false" autocomplete="off" value="${escapeHTML(f.value || "")}">
      </div>`;
    })
    .join("");
  for (const input of storageInputs()) input.addEventListener("input", refreshButtons);
}

function storageInputs() {
  return [...el.storage.querySelectorAll("input[data-key]")];
}

// readStorage is what the panel would save, in the shape the server reads: the
// same fields it was given, with whatever was typed into them.
function readStorage() {
  return storageInputs().map((input) => ({
    key: input.dataset.key,
    label: "",
    value: input.value.trim(),
  }));
}

function storageChanged() {
  const was = new Map((current.storage || []).map((f) => [f.key, f.value || ""]));
  return readStorage().some((f) => f.value !== (was.get(f.key) ?? ""));
}

function setStatus(kind, text) {
  el.status.className = "save-state" + (kind ? " " + kind : "");
  el.status.textContent = text;
}

function setNote(text, kind) {
  el.note.textContent = text;
  el.note.className = "editor-note" + (kind ? " " + kind : "");
}

function renderChips() {
  el.chips.innerHTML = readTags()
    .map((t) => `<span class="ds-chip">${escapeHTML(t)}</span>`)
    .join("");
}

function readTags() {
  return el.tags.value
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);
}

// dirty is what the two buttons are enabled by, and they are not enabled by the
// same thing: the name belongs to the rename, everything else to the save.
function refreshButtons() {
  if (!current || !current.editable) return;
  const renamed = el.name.value.trim() !== current.savedName;
  el.rename.disabled = !renamed || !el.name.value.trim();
  el.save.disabled = !(
    storageChanged() ||
    el.desc.value !== (current.shortDesc || "") ||
    readTags().join(",") !== (current.tags || []).join(",")
  );
  setStatus(el.save.disabled && el.rename.disabled ? "saved" : "dirty",
    el.save.disabled && el.rename.disabled ? "À jour" : "Modifié");
}

el.desc.addEventListener("input", refreshButtons);
el.name.addEventListener("input", refreshButtons);
el.tags.addEventListener("input", () => {
  renderChips();
  refreshButtons();
});

el.save.addEventListener("click", async () => {
  if (!current) return;
  el.save.disabled = true;
  setStatus("saving", "Enregistrement…");
  try {
    const res = await apiPut("/api/dataset", {
      instance: ctx.instance,
      project: owner,
      name: current.savedName,
      settings: {
        name: current.savedName,
        storage: readStorage(),
        shortDesc: el.desc.value,
        tags: readTags(),
      },
    });
    fill(res);
    // The comparison on hand was about the schema as it was: the next click
    // reads again rather than showing an answer about a dataset that has since
    // moved connection.
    if (compare) compare = { ...compare, stale: true };
    setStatus("saved", "Enregistré");
    // The connection is what a dataset's card is drawn from, so the flow has to
    // be told rather than left showing what it was.
    onSaved(current.savedName);
  } catch (err) {
    setStatus("error", "Échec");
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, "warn");
    el.save.disabled = false;
  }
});

el.rename.addEventListener("click", async () => {
  if (!current) return;
  const newName = el.name.value.trim();
  const oldName = current.savedName;
  el.rename.disabled = true;
  setStatus("saving", "Renommage…");
  try {
    const res = await apiPost("/api/dataset/rename", {
      instance: ctx.instance,
      project: owner,
      name: oldName,
      newName,
    });
    fill(res);
    if (compare) compare = { ...compare, stale: true };
    setStatus("saved", "Renommé");
    setNote(`${oldName} est désormais ${newName}. Les recipes qui le lisent ont suivi.`, "");
    // Every id in the flow that named this dataset has just changed, so the
    // view is reloaded rather than patched: a graph half-renamed is worse than
    // one second of reloading.
    onRenamed(oldName, newName);
  } catch (err) {
    setStatus("error", "Échec");
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, "warn");
    el.rename.disabled = false;
  }
});

// ---- the same schema, on another instance ----
//
// What a recipe's editor does for code, on what a dataset has that is worth
// comparing: its columns, their types, their order, and the table they live in.
// Asked here rather than in the flow comparison for the same three reasons — the
// question is about the object on screen, it costs two reads, and it needs no
// comparison to be running.

function renderCompareControl() {
  const targets = current ? instancesToCompare() : [];
  // Réglages and Données are always there once the dataset is read; Comparer
  // only where there is another instance to compare to.
  el.compare.hidden = !current;
  el.modeDiff.hidden = !targets.length;
  if (!current) return;
  const diffOn = !el.diff.hidden;
  const dataOn = !el.data.hidden;
  const historyOn = !el.history.hidden;
  el.modeHistory.setAttribute("aria-pressed", String(historyOn));
  el.modeSettings.setAttribute("aria-pressed", String(!diffOn && !dataOn && !historyOn));
  el.modeDiff.setAttribute("aria-pressed", String(diffOn));
  el.modeData.setAttribute("aria-pressed", String(dataOn));
  el.modeDiff.textContent = compare ? compare.instance : "Comparer";
}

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
      { head: "Comparer ce schéma à" },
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
  const name = current.savedName;
  compare = { instance, loading: true };
  el.diffHead.innerHTML = "";
  showDiff();
  renderCompareControl();
  el.diff.innerHTML = `<div class="ed-note">Lecture de ${escapeHTML(name)} sur ${escapeHTML(instance)}…</div>`;
  try {
    const answer = await api("/api/diff/dataset", {
      instance: ctx.instance,
      project: owner,
      name,
      against: instance,
    });
    if (!current || current.savedName !== name || !compare || compare.instance !== instance) return;
    compare = { instance, ...answer };
  } catch (err) {
    if (!current || current.savedName !== name || !compare || compare.instance !== instance) return;
    compare = { instance, error: err.hint ? `${err.message} — ${err.hint}` : err.message };
  }
  renderDiff();
}

const COL_KIND = { "+": "ed-add", "-": "ed-del", "~": "ed-changed" };

function renderDiff() {
  if (!compare) return;
  el.diffHead.innerHTML = "";
  el.diffHead.hidden = true;
  if (compare.error) {
    el.diff.innerHTML = `<div class="ed-note warn">${escapeHTML(compare.error)}</div>`;
    setNote(`Comparaison à ${compare.instance} impossible.`, "warn");
    return;
  }

  // What is true of the dataset as a whole goes above the columns: a schema that
  // matches on a table that is not the same table is not a match, and reading
  // the columns alone would say it was.
  const head = [];
  if (compare.hereType !== compare.thereType) {
    head.push(`type ${compare.hereType || "?"} ici, ${compare.thereType || "?"} sur ${compare.instance}`);
  }
  if (compare.hereAddress !== compare.thereAddress) {
    head.push(`adresse ${compare.hereAddress || "?"} ici, ${compare.thereAddress || "?"} sur ${compare.instance}`);
  }
  if (compare.note) head.push(compare.note);

  const columns = compare.columns || [];
  const widest = columns.reduce((n, c) => Math.max(n, c.herePos || 0, c.therePos || 0), 0);
  el.diff.style.setProperty("--gut-w", String(Math.max(widest, 1)).length + "ch");

  const rows = columns
    .map((c) => {
      const kind = COL_KIND[c.kind] || "ed-keep";
      const mark = c.kind.trim() || (c.moved ? "" : "");
      const type =
        c.kind === "~"
          ? `<span class="ds-diff-type">${escapeHTML(c.hereType || "?")} → ${escapeHTML(c.thereType || "?")}</span>`
          : `<span class="ds-diff-type">${escapeHTML(c.hereType || c.thereType || "")}</span>`;
      // A column both sides have, somewhere else: not an addition, not a
      // removal, and the difference a reader is least likely to spot alone.
      const moved = c.moved ? `<span class="ds-diff-moved">déplacée</span>` : "";
      return (
        `<div class="ed-line ${kind}">` +
        `<span class="ed-side">` +
        `<span class="ed-num ed-num-here">${c.herePos || ""}</span>` +
        `<span class="ed-num ed-num-there">${c.therePos || ""}</span>` +
        `<span class="ed-mark">${escapeHTML(mark)}</span></span>` +
        `<span class="ds-diff-name">${escapeHTML(c.name)}</span>${moved}${type}</div>`
      );
    })
    .join("");

  el.diff.innerHTML =
    (head.length
      ? `<div class="ed-note warn">${head.map(escapeHTML).join("<br>")}</div>`
      : "") +
    (columns.length
      ? `<div class="ed-rows">${rows}</div>`
      : `<div class="ed-note">Aucune colonne déclarée d'un côté comme de l'autre.</div>`);

  if (columns.length) {
    el.diffHead.innerHTML =
      `Position de la colonne : <b>${escapeHTML(compare.here || ctx.instance)}</b>, puis <b>${escapeHTML(compare.there || compare.instance)}</b>`;
    el.diffHead.hidden = el.diff.hidden;
  }
  setNote(`${compare.summary} · lecture seule.`, compare.identical ? "" : "warn");
}

function showDiff() {
  el.data.hidden = true;
  el.history.hidden = true;
  el.diff.hidden = false;
  el.body.hidden = true;
  el.save.hidden = true;
  el.diffHead.hidden = !el.diffHead.innerHTML;
  setStatus("", "Comparaison");
  renderCompareControl();
}

function showSettings() {
  el.diff.hidden = true;
  el.data.hidden = true;
  el.history.hidden = true;
  el.diffHead.hidden = true;
  el.body.hidden = false;
  el.save.hidden = false;
  if (!current) return;
  setNote("", "");
  setStatus("", current.editable ? "" : "Lecture seule");
  renderCompareControl();
}

el.modeSettings.addEventListener("click", () => morph(showSettings));
el.modeDiff.addEventListener("click", () => morph(() => {
  // Already read against this instance, and nothing has been saved since: show
  // it again rather than read it twice.
  if (compare && !compare.loading && !compare.stale && instancesToCompare().length === 1) {
    showDiff();
    renderDiff();
    return;
  }
  askForComparison();
}));

el.close.addEventListener("click", () => morph(() => {
  closeDatasetPanel();
  onDismissed();
}));

// ---- the first rows ----

function showData() {
  el.history.hidden = true;
  el.diff.hidden = true;
  el.diffHead.hidden = true;
  el.body.hidden = true;
  el.save.hidden = true;
  el.data.hidden = false;
  // The pressed segment already says which view this is; the room goes to
  // the name.
  setStatus("", "");
  renderCompareControl();
}

async function readSample() {
  if (!current) return;
  const name = current.savedName;
  const key = JSON.stringify(terms);
  showData();
  if (sample && sample.name === name && sample.key === key && !sample.error && !sample.loading) {
    renderSample();
    return;
  }
  sample = { name, key, loading: true };
  renderSample();
  try {
    const res = await api("/api/dataset/data", {
      instance: ctx.instance,
      project: owner,
      name,
      filter: terms.length ? key : "",
    });
    if (!current || current.savedName !== name || sample.key !== key) return;
    sample = { name, key, res };
    shape = { columns: res.columns || [], profiles: res.profiles || [], operators: res.operators || {} };
  } catch (err) {
    if (!current || current.savedName !== name || sample.key !== key) return;
    sample = { name, key, error: err.hint ? `${err.message} — ${err.hint}` : err.message };
  }
  renderSample();
}

function renderSample() {
  if (!sample || el.data.hidden) return;
  const bar = filterBarHTML();
  if (sample.loading) {
    el.data.innerHTML = bar + `<div class="ed-note">${escapeHTML(terms.length
      ? `Lecture des premières lignes de ${sample.name} qui passent le filtre…`
      : `Lecture des premières lignes de ${sample.name}…`)}</div>`;
    focusComposer();
    return;
  }
  if (sample.error) {
    el.data.innerHTML = bar + `<div class="ed-note warn">${escapeHTML(sample.error)}</div>`;
    setNote(terms.length ? "Lecture filtrée impossible : retirer ou corriger le filtre." : "Lecture impossible.", "warn");
    focusComposer();
    return;
  }
  const res = sample.res;
  const f = res.filter;
  // A filter DSS did not apply is said above the rows, not in the notes under
  // them: these rows are not the ones the chips above describe.
  const ignored = f && f.ignored ? `<div class="ed-note warn">${escapeHTML(res.notes[0])}</div>` : "";
  const shown = ignored ? { ...res, notes: res.notes.slice(1) } : res;
  const head = f ? (f.ignored ? "Non filtrées" : "Filtrées par DSS") : "";
  const tools = shape ? `<button class="btn btn-tiny smp-add" type="button" data-filter-act="compose"
    title="Lire les premières lignes qui passent un filtre, évalué par DSS sur tout le dataset">+ Filtre</button>` : "";
  el.data.innerHTML = bar + ignored + sampleHTML(shown, head, dataSort, tools);
  wireSample(el.data, shown, {
    openMenu: openInstanceMenu,
    sort: dataSort,
    onSort: (sort) => { dataSort = sort; },
    onFilter: addTerm,
    onCompose: (column) => openComposer(column),
    notify: setNote,
  });
  if (!f) setNote("Lecture seule.", "");
  else if (f.ignored) setNote("Filtre non appliqué par cette instance.", "warn");
  else setNote("Lecture seule · filtre évalué par DSS sur tout le dataset.", "");
  focusComposer();
}

// ---- the filter ----
//
// Terms are added from the table — a cell's value, a column's frequent ones —
// or from the form, and each one is a new read: the rows are the first that
// pass, found by DSS in the whole dataset, never the ones already on screen
// with some hidden.

function opsFor(column) {
  const c = (shape?.columns || []).find((x) => x.name === column);
  return (shape?.operators || {})[c && c.numeric ? "num" : "text"] || [];
}

function termLabel(t) {
  const op = opsFor(t.column).find((o) => o.op === t.op);
  return `${t.column} ${op ? op.label : t.op}${op && op.noValue ? "" : ` ${t.value ?? ""}`}`;
}

// filterBarHTML is the bar's box, always there — empty while there is no
// filter and no form — so that it can be redrawn alone.
function filterBarHTML() {
  if (!shape) return `<div class="smp-filter"></div>`;
  const chips = terms
    .map((t, i) => `<span class="smp-chip"><span class="smp-chip-text">${escapeHTML(termLabel(t))}</span>` +
      `<button class="smp-chip-x" type="button" data-filter-remove="${i}" aria-label="Retirer ce filtre">×</button></span>`)
    .join("");
  const actions = terms.length > 1
    ? `<button class="btn btn-tiny btn-quiet" type="button" data-filter-act="clear">Tout retirer</button>`
    : "";
  const formula = sample && sample.res && sample.res.filter
    ? `<div class="smp-formula" title="Ce que DSS évalue, écrit par dku à partir des filtres ci-dessus">Formule DSS · <code>${escapeHTML(sample.res.filter.formula)}</code></div>`
    : "";
  if (!terms.length && composing === null) return `<div class="smp-filter"></div>`;
  return `<div class="smp-filter">` +
    (terms.length ? `<div class="smp-chips">${chips}${actions}</div>` : "") +
    (composing !== null ? composerHTML() : "") +
    formula +
    `</div>`;
}

function composerHTML() {
  const cols = shape.columns;
  const column = composing || cols[0]?.name || "";
  const ops = opsFor(column);
  const j = cols.findIndex((c) => c.name === column);
  // The column's frequent values, from the rows read, as suggestions: the
  // value most likely to be typed is one already seen.
  const top = ((shape.profiles || [])[j]?.top || [])
    .map((t) => `<option value="${escapeHTML(t.value)}"></option>`).join("");
  return `<form class="smp-compose" data-filter-form>` +
    `<select class="input smp-compose-col" data-filter-col aria-label="Colonne">` +
    cols.map((c) => `<option value="${escapeHTML(c.name)}"${c.name === column ? " selected" : ""}>${escapeHTML(c.name)}</option>`).join("") +
    `</select>` +
    `<select class="input smp-compose-op" data-filter-op aria-label="Opérateur">` +
    ops.map((o) => `<option value="${escapeHTML(o.op)}" data-novalue="${o.noValue ? 1 : ""}">${escapeHTML(o.label)}</option>`).join("") +
    `</select>` +
    `<input class="input mono smp-compose-val" data-filter-val list="smp-compose-top" spellcheck="false" autocomplete="off" placeholder="valeur">` +
    `<datalist id="smp-compose-top">${top}</datalist>` +
    `<button class="btn btn-tiny btn-primary" type="submit">Filtrer</button>` +
    `<button class="btn btn-tiny btn-quiet" type="button" data-filter-act="cancel">Annuler</button>` +
    `</form>`;
}

function openComposer(column = null) {
  composing = column || "";
  focusWanted = true;
  renderBar();
}

// renderBar redraws the filter bar alone: opening the form, or choosing its
// column, must not throw away the table's scroll and the sort on it.
function renderBar() {
  const bar = el.data.querySelector(".smp-filter");
  if (!bar) return renderSample();
  bar.outerHTML = filterBarHTML();
  focusComposer();
}

let focusWanted = false;
function focusComposer() {
  if (!focusWanted) return;
  focusWanted = false;
  const val = el.data.querySelector("[data-filter-val]");
  const op = el.data.querySelector("[data-filter-op]");
  if (val && !val.hidden) val.focus();
  else if (op) op.focus();
}

function syncValueField(form) {
  const op = form.querySelector("[data-filter-op]");
  const val = form.querySelector("[data-filter-val]");
  val.hidden = !!op.selectedOptions[0]?.dataset.novalue;
}

function addTerm(term) {
  const same = (t) => t.column === term.column && t.op === term.op && (t.value ?? "") === (term.value ?? "");
  if (!terms.some(same)) terms = [...terms, term];
  composing = null;
  dataSort = null;
  readSample();
}

el.data.addEventListener("click", (e) => {
  if (!(e.target instanceof Element)) return;
  const remove = e.target.closest("[data-filter-remove]");
  if (remove) {
    terms = terms.filter((_, i) => i !== Number(remove.dataset.filterRemove));
    readSample();
    return;
  }
  const act = e.target.closest("[data-filter-act]")?.dataset.filterAct;
  if (act === "compose") {
    openComposer();
  } else if (act === "cancel") {
    composing = null;
    renderBar();
  } else if (act === "clear") {
    terms = [];
    readSample();
  }
});

el.data.addEventListener("change", (e) => {
  const form = e.target.closest?.("[data-filter-form]");
  if (!form) return;
  if (e.target.matches("[data-filter-col]")) {
    composing = e.target.value;
    focusWanted = true;
    renderBar();
  } else if (e.target.matches("[data-filter-op]")) {
    syncValueField(form);
  }
});

el.data.addEventListener("submit", (e) => {
  const form = e.target.closest("[data-filter-form]");
  if (!form) return;
  e.preventDefault();
  const column = form.querySelector("[data-filter-col]").value;
  const op = form.querySelector("[data-filter-op]");
  const val = form.querySelector("[data-filter-val]");
  const noValue = !!op.selectedOptions[0]?.dataset.novalue;
  if (!noValue && val.value === "") {
    val.focus();
    return;
  }
  addTerm(noValue ? { column, op: op.value } : { column, op: op.value, value: val.value });
});

el.data.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && composing !== null && e.target.closest?.("[data-filter-form]")) {
    // The form's own Escape: the panel stays open.
    e.stopPropagation();
    composing = null;
    renderBar();
  }
});

// showDatasetData opens the rows of the dataset already on screen.
export function showDatasetData() {
  if (current) readSample();
}

el.modeData.addEventListener("click", () => morph(readSample));

// ---- the dataset's history ----

function showHistoryView() {
  if (!current) return;
  el.diff.hidden = true;
  el.diffHead.hidden = true;
  el.data.hidden = true;
  el.body.hidden = true;
  el.save.hidden = true;
  el.history.hidden = false;
  setStatus("", "");
  setNote("Lu dans l'historique Git du projet · lecture seule.", "");
  renderCompareControl();
  const key = owner + "/" + current.savedName;
  if (historyOf === key) return;
  historyOf = key;
  showHistory(el.history, { instance: ctx.instance, project: owner, kind: "dataset", name: current.savedName });
}

el.modeHistory.addEventListener("click", () => morph(showHistoryView));
