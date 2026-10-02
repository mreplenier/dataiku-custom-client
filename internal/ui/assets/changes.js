// What changed in the project lately, and who changed it.
//
// Opening a shared project, the first question is what moved since last time.
// DSS answers it in a timeline, one action per line, to be scrolled back by
// hand. The server reads it, groups it by object and places each object on the
// flow; this paints the cards — born in green, changed in amber — and lists
// them, with who and when.
//
// It shares the flow's comparison channel: the two are the same kind of
// statement about a card, and only one of them can own the picture at a time.

import { api, escapeHTML } from "./api.js";
import { closeOnOutside } from "./dismiss.js";

const $ = (id) => document.getElementById(id);

const el = {
  btn: $("changes-btn"),
  panel: $("changes-panel"),
  title: $("changes-title"),
  days: $("changes-days"),
  who: $("changes-who"),
  note: $("changes-note"),
  list: $("changes-list"),
  clear: $("changes-clear"),
};

const KIND_WORDS = { created: "créé", changed: "modifié", deleted: "supprimé" };
const TYPE_WORDS = {
  DATASET: "dataset", RECIPE: "recipe", SCENARIO: "scénario", PROJECT: "projet",
  MANAGED_FOLDER: "dossier", SAVED_MODEL: "modèle", JUPYTER_NOTEBOOK: "notebook",
};

let ctx = { instance: null, project: null };
let onPainted = () => {};
let onPick = () => {};
let onHistory = () => {};
let current = null;
// Which read is the live one: a period changed twice in a row, or a view
// cleared while its read was out, must not be repainted by the older answer.
let seq = 0;
let days = 7;
let others = false;

export function initChanges(options = {}) {
  onPainted = options.onPainted || onPainted;
  onPick = options.onPick || onPick;
  onHistory = options.onHistory || onHistory;
}

export function setChangesContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isChangesOn() {
  return !!current;
}

// changeStates is what the flow paints: ref → created | changed, for the
// objects that have a card.
export function changeStates() {
  if (!current) return null;
  const out = new Map();
  for (const o of current.objects || []) {
    if (o.ref && o.kind !== "deleted") out.set(o.ref, o.kind);
  }
  return out;
}

export function clearChanges() {
  seq++;
  const was = !!current;
  current = null;
  el.btn.setAttribute("aria-pressed", "false");
  closeChangesPanel();
  if (was) onPainted();
}

export function isChangesPanelOpen() {
  return !el.panel.hidden;
}

export function openChangesPanel() {
  el.panel.hidden = false;
  el.btn.setAttribute("aria-expanded", "true");
}

export function closeChangesPanel() {
  el.panel.hidden = true;
  el.btn.setAttribute("aria-expanded", "false");
}

// loadChanges reads the history and opens the list on it. A new period keeps
// the old picture on the flow until its answer is in, so the cards do not
// flash back to their ordinary colours between two reads.
export async function loadChanges() {
  if (!ctx.project) return;
  const project = ctx.project;
  const mine = ++seq;
  el.title.textContent = `Changements · ${period()}`;
  el.note.hidden = true;
  el.list.innerHTML = `<li class="diff-empty">Lecture de l'historique…</li>`;
  openChangesPanel();
  try {
    const res = await api("/api/changes", {
      instance: ctx.instance, project, days, others: others ? "1" : "",
    });
    if (mine !== seq || ctx.project !== project) return;
    current = res;
    el.btn.setAttribute("aria-pressed", "true");
    render();
  } catch (err) {
    if (mine !== seq) return;
    current = null;
    el.btn.setAttribute("aria-pressed", "false");
    el.list.innerHTML = `<li class="diff-empty">Historique illisible : ${escapeHTML(err.message)}</li>`;
  }
  onPainted();
}

function period() {
  return days === 1 ? "24 h" : `${days} jours`;
}

function render() {
  const objs = current.objects || [];
  const onFlow = objs.filter((o) => o.ref).length;
  el.title.textContent = objs.length
    ? `Changements · ${period()} · ${objs.length} objet${objs.length > 1 ? "s" : ""}`
    : `Changements · ${period()}`;
  el.title.title = `${onFlow} sur le flow, ${current.read} actions lues`;

  for (const b of el.days.querySelectorAll(".seg-btn")) {
    b.setAttribute("aria-pressed", String(Number(b.dataset.days) === days));
  }
  for (const b of el.who.querySelectorAll(".seg-btn")) {
    b.setAttribute("aria-pressed", String((b.dataset.others === "1") === others));
    b.disabled = !current.me && b.dataset.others === "1";
  }

  const notes = [];
  if (current.note) notes.push(current.note);
  if (current.meUnread) notes.push(`« Sans les miens » indisponible : ${current.meUnread}.`);
  else if (current.me) notes.push(`Vous êtes ${who(current.me)}.`);
  if (current.skipped) {
    notes.push(`${current.skipped} action${current.skipped > 1 ? "s" : ""} sans objet nommé, non comptée${current.skipped > 1 ? "s" : ""}.`);
  }
  el.note.hidden = !notes.length;
  el.note.textContent = notes.join(" ");
  el.note.classList.toggle("warn", !!current.partial);

  if (!objs.length) {
    el.list.innerHTML = `<li class="diff-empty">${others
      ? `Personne d'autre n'a rien changé en ${period()}.`
      : `Rien n'a changé en ${period()}.`}</li>`;
    return;
  }
  el.list.innerHTML = objs.map(row).join("");
}

function row(o) {
  const clickable = o.ref || o.type === "SCENARIO";
  const where = o.ref || o.type === "SCENARIO" || o.kind === "deleted"
    ? ""
    : " · pas sur le flow";
  const type = TYPE_WORDS[o.type] || o.type.toLowerCase();
  const users = (o.users || []).map((u) => (u === current.me ? `${who(u)} (vous)` : who(u))).join(", ");
  const detail = [
    users ? `par ${users}` : "",
    ago(o.last),
    o.count > 1 ? `${o.count} actions : ${(o.actions || []).join(", ")}` : (o.actions || []).join(", "),
  ].filter(Boolean).join(" · ");
  return `<li class="diff-item diff-${escapeHTML(o.kind)}${clickable ? "" : " off-flow"}"
      data-ref="${escapeHTML(o.ref || "")}" data-type="${escapeHTML(o.type)}" data-id="${escapeHTML(o.id)}">
      <div class="diff-row">
        <span class="diff-dot" aria-hidden="true"></span>
        <span class="diff-name">${escapeHTML(o.name)}</span>
        <span class="diff-status">${escapeHTML(type)} ${escapeHTML(KIND_WORDS[o.kind] || o.kind)}</span>
      </div>
      <span class="diff-reason">${escapeHTML(detail + where)}</span>
      ${(o.ref && (o.type === "RECIPE" || o.type === "DATASET")) || (o.type === "SCENARIO" && o.kind !== "deleted")
        ? `<button class="btn btn-quiet btn-tiny diff-link" type="button" data-act="history">Voir ce qui a changé</button>`
        : ""}
    </li>`;
}

// who is a person's name where the timeline gave one, the login otherwise.
function who(login) {
  return current?.people?.[login] || login;
}

// ago says when, the way the rest of the window does: relative while it is
// recent, a date once it is not.
function ago(ms) {
  if (!ms) return "";
  const s = Math.max(0, (Date.now() - ms) / 1000);
  if (s < 90) return "à l'instant";
  if (s < 3600) return `il y a ${Math.round(s / 60)} min`;
  if (s < 86400) return `il y a ${Math.round(s / 3600)} h`;
  if (s < 7 * 86400) return `il y a ${Math.round(s / 86400)} j`;
  return new Date(ms).toLocaleDateString("fr-FR", { day: "2-digit", month: "2-digit" });
}

// ---- wiring ----

el.clear.addEventListener("click", clearChanges);

el.days.addEventListener("click", (e) => {
  const b = e.target.closest(".seg-btn");
  if (!b || Number(b.dataset.days) === days) return;
  days = Number(b.dataset.days);
  loadChanges();
});

el.who.addEventListener("click", (e) => {
  const b = e.target.closest(".seg-btn");
  if (!b || b.disabled || (b.dataset.others === "1") === others) return;
  others = b.dataset.others === "1";
  loadChanges();
});

el.list.addEventListener("click", (e) => {
  const item = e.target.closest(".diff-item");
  if (!item || item.classList.contains("off-flow")) return;
  if (e.target.closest('[data-act="history"]')) {
    onHistory({ ref: item.dataset.ref, type: item.dataset.type, id: item.dataset.id });
    return;
  }
  onPick({ ref: item.dataset.ref, type: item.dataset.type, id: item.dataset.id });
});

closeOnOutside({
  isOpen: () => !el.panel.hidden,
  inside: "#changes-panel, #changes-btn",
  close: closeChangesPanel,
});
