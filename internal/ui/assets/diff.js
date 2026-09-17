// Comparing this project to another instance.
//
// The question is asked before every deployment — *is what is running over there
// the project I have in front of me?* — and until now it was answered by opening
// two tabs and reading two flows side by side. That finds the missing dataset
// and misses the one whose schema quietly gained a column.
//
// Two surfaces, and the split matters. The **flow** is painted by the verdict:
// what only exists here, what only exists there, what differs, and — dimmed —
// everything that matches, which on a healthy project is almost all of it. The
// **list** is the part you act on, ordered with the differences first, and it is
// the only place the objects that exist *only on the other instance* can appear
// at all: they have no card on this flow, because they are not in it.
//
// Everything is computed in Go. This file renders.
//
// What is deliberately not here: the line-by-line comparison of a recipe's code.
// It lives in the editor, on the recipe itself, where the code it is about is —
// and it is asked for one recipe at a time, so that reading a diff never costs a
// request per recipe of the project.

import { api, escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  pill: $("diff-pill"),
  pillText: $("diff-pill-text"),
  panel: $("diff-panel"),
  title: $("diff-title"),
  note: $("diff-note"),
  list: $("diff-list"),
  close: $("diff-close"),
};

const WORDS = {
  changed: "modifié",
  only_here: "seulement ici",
  only_there: "seulement là-bas",
  same: "identique",
};

let ctx = { instance: null, project: null };
let onPainted = () => {};
let onPick = () => {};
let current = null; // the diff as the server last computed it

export function initDiff(options = {}) {
  onPainted = options.onPainted || onPainted;
  onPick = options.onPick || onPick;
}

export function setDiffContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isDiffOn() {
  return !!current;
}

// diffStates is what the flow paints itself with: ref → status, and only for the
// objects that differ. Everything else is left alone rather than marked
// "identical" — a flow where every card carries a verdict says nothing, and the
// point of the view is that the few that differ stand out.
export function diffStates() {
  if (!current) return null;
  const out = new Map();
  for (const o of current.objects) {
    if (o.status !== "same") out.set(o.ref, o.status);
  }
  return out;
}

export function clearDiff() {
  current = null;
  el.pill.hidden = true;
  el.panel.hidden = true;
  onPainted();
}

// compareWith runs the comparison against one instance.
export async function compareWith(instance) {
  if (!ctx.project) return;
  el.pill.hidden = false;
  el.pillText.textContent = `Comparaison à ${instance}…`;
  el.pill.dataset.state = "";
  try {
    const diff = await api("/api/diff", {
      instance: ctx.instance,
      project: ctx.project,
      against: instance,
    });
    current = diff;
    render();
    onPainted();
  } catch (err) {
    current = null;
    el.pillText.textContent = `Comparaison impossible`;
    el.pill.dataset.state = "failed";
    el.pill.title = err.message;
    onPainted();
    throw err;
  }
}

function render() {
  const c = current.counts;
  const total = c.changed + c.onlyHere + c.onlyThere;
  el.pill.dataset.state = total ? "failed" : "";
  el.pillText.textContent = total
    ? `${current.here} → ${current.there} · ${total} écart${total > 1 ? "s" : ""}`
    : `${current.here} → ${current.there} · identiques`;
  el.pill.title = `${c.same} identiques, ${c.changed} modifiés, ${c.onlyHere} seulement ici, ${c.onlyThere} seulement sur ${current.there}`;

  el.title.textContent = `${current.here} → ${current.there}`;
  el.note.hidden = !current.note;
  el.note.textContent = current.note || "";

  const rows = current.objects.filter((o) => o.status !== "same");
  if (!rows.length) {
    el.list.innerHTML = `<li class="diff-empty">Les deux instances portent le même projet, au détail près de ce que deux listings peuvent voir.</li>`;
    return;
  }
  el.list.innerHTML = rows.map(row).join("");
}

function row(o) {
  const reasons = (o.reasons || [])
    .map((r) => `<span class="diff-reason">${escapeHTML(r)}</span>`)
    .join("");
  return `<li class="diff-item diff-${escapeHTML(o.status)}" data-ref="${escapeHTML(o.ref)}">
      <div class="diff-row">
        <span class="diff-dot" aria-hidden="true"></span>
        <span class="diff-name">${escapeHTML(o.name)}</span>
        <span class="diff-status">${escapeHTML(WORDS[o.status] || o.status)}</span>
      </div>
      ${reasons}
    </li>`;
}

// ---- wiring ----

el.pill.addEventListener("click", () => {
  if (!current) return;
  el.panel.hidden = !el.panel.hidden;
  el.pill.setAttribute("aria-expanded", String(!el.panel.hidden));
});

el.close.addEventListener("click", () => {
  el.panel.hidden = true;
  el.pill.setAttribute("aria-expanded", "false");
});

el.list.addEventListener("click", (e) => {
  const item = e.target.closest(".diff-item");
  if (!item) return;
  // An object that only exists on the other instance has no card to go to, and
  // saying so beats a click that appears to do nothing.
  if (item.classList.contains("diff-only_there")) return;
  onPick(item.dataset.ref);
});

// A press outside closes it. Deliberately not the wheel, which is the rule the
// context menu has and which does not transfer: that menu is placed at a point
// on the canvas, so scrolling moves the world out from under it. This panel is
// anchored to its pill in the topbar, which does not move — and it has its own
// scrollbar, so closing on the wheel would close it on the one gesture someone
// makes to read the bottom of the list.
window.addEventListener("pointerdown", (e) => {
  if (el.panel.hidden) return;
  if (e.target instanceof Element && e.target.closest("#diff-panel, #diff-pill")) return;
  el.panel.hidden = true;
  el.pill.setAttribute("aria-expanded", "false");
}, true);
