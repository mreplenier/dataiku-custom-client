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

import { api, apiPost, apiPut, escapeHTML } from "./api.js";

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
  colCount: $("ds-col-count"),
  note: $("ds-note"),
  save: $("ds-save"),
};

let ctx = { instance: null, project: null };
let current = null; // the settings as the server last confirmed them
let onRenamed = () => {};
let onSaved = () => {};

export function initDatasetPanel(options = {}) {
  onRenamed = options.onRenamed || onRenamed;
  onSaved = options.onSaved || onSaved;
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
}

// openDatasetPanel shows one dataset's settings. Only a dataset this project
// owns: a foreign one is another project's object, and the place to change it is
// there — the same rule the build and the editor already follow.
export async function openDatasetPanel(node) {
  if (!node || node.kind !== "dataset") return;
  if (node.foreign) {
    setNote(`${node.name} appartient au projet ${node.foreign} : à modifier depuis là.`, "warn");
    return;
  }

  el.panel.hidden = false;
  el.title.textContent = node.name;
  el.type.textContent = node.subType || "dataset";
  current = null;
  setStatus("", "Chargement…");
  setNote("", "");
  el.save.disabled = true;
  el.rename.disabled = true;

  try {
    const res = await api("/api/dataset", {
      instance: ctx.instance,
      project: ctx.project,
      name: node.id,
    });
    if (el.panel.hidden || el.title.textContent !== node.name) return;
    fill(res);
  } catch (err) {
    setStatus("error", "Échec");
    setNote(err.hint ? `${err.message} — ${err.hint}` : err.message, "warn");
  }
}

function fill(res) {
  const s = res.settings || {};
  current = { ...s, editable: res.editable, savedName: s.name };

  el.type.textContent = s.type || "dataset";
  el.title.textContent = s.name || "";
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
      project: ctx.project,
      name: current.savedName,
      settings: {
        name: current.savedName,
        storage: readStorage(),
        shortDesc: el.desc.value,
        tags: readTags(),
      },
    });
    fill(res);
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
      project: ctx.project,
      name: oldName,
      newName,
    });
    fill(res);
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

el.close.addEventListener("click", () => closeDatasetPanel());
