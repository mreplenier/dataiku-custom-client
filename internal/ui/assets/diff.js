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
// Everything is computed in Go, including the line-by-line comparison of a
// recipe's code. This file renders.

import { api, escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  pill: $("diff-pill"),
  panel: $("diff-panel"),
  title: $("diff-title"),
  note: $("diff-note"),
  list: $("diff-list"),
  close: $("diff-close"),
  codeBar: $("diff-code-bar"),
  codeNote: $("diff-code-note"),
  codeAll: $("diff-code-all"),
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
let expanded = null; // the recipe whose code is open, by ref
// The code comparison is a second pass, asked for rather than implied: two
// reads per recipe is the one thing here that counts in hundreds of calls on a
// real project. Until it is asked for, these stay null and the panel says so.
let codeByRef = null; // ref → verdict, for the recipes that differ or could not be read
let codeSummary = null; // how many were read and how many matched
let codeRunning = false;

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
    if (o.status !== "same") {
      out.set(o.ref, o.status);
      continue;
    }
    // A recipe the code pass found different: the listings agreed, the code did
    // not, and the card has to say so. One that could not be *read* is left
    // alone — it is in the list with its reason, and painting it as different
    // would be claiming a difference nobody established.
    if (paintedStatus(o) === "changed") out.set(o.ref, "changed");
  }
  return out;
}

export function clearDiff() {
  current = null;
  expanded = null;
  codeByRef = null;
  codeSummary = null;
  codeRunning = false;
  el.pill.hidden = true;
  el.panel.hidden = true;
  onPainted();
}

// compareWith runs the comparison against one instance.
export async function compareWith(instance) {
  if (!ctx.project) return;
  el.pill.hidden = false;
  el.pill.textContent = `Comparaison à ${instance}…`;
  el.pill.dataset.state = "";
  try {
    const diff = await api("/api/diff", {
      instance: ctx.instance,
      project: ctx.project,
      against: instance,
    });
    current = diff;
    expanded = null;
    // A code comparison is about one pair of instances and one project. It does
    // not survive a new comparison any more than the diff it was read against.
    codeByRef = null;
    codeSummary = null;
    render();
    onPainted();
  } catch (err) {
    current = null;
    el.pill.textContent = `Comparaison impossible`;
    el.pill.dataset.state = "failed";
    el.pill.title = err.message;
    onPainted();
    throw err;
  }
}

function render() {
  const c = current.counts;
  // A recipe whose only difference is its code is an écart too, and it is not in
  // the server's counts: the snapshot never read a line of code.
  const total = c.changed + c.onlyHere + c.onlyThere + codeOnlyCount();
  el.pill.dataset.state = total ? "failed" : "";
  el.pill.textContent = total
    ? `${current.here} → ${current.there} · ${total} écart${total > 1 ? "s" : ""}`
    : `${current.here} → ${current.there} · identiques`;
  el.pill.title = `${c.same} identiques, ${c.changed} modifiés, ${c.onlyHere} seulement ici, ${c.onlyThere} seulement sur ${current.there}`;

  el.title.textContent = `${current.here} → ${current.there}`;
  el.note.hidden = !current.note;
  el.note.textContent = current.note || "";

  renderCodeBar();

  // Re-ranked here rather than left in the server's order: it sorted by the
  // status it knew, and a recipe that became *modifié* on the code pass belongs
  // with the other differences instead of after the list of what is missing.
  const rank = { changed: 0, only_here: 1, only_there: 2, same: 3 };
  const rows = current.objects
    .filter((o) => o.status !== "same" || hasCode(o.ref))
    .map((o, i) => ({ o, i }))
    .sort((a, b) => {
      const d = rank[paintedStatus(a.o)] - rank[paintedStatus(b.o)];
      return d !== 0 ? d : a.i - b.i;
    })
    .map((entry) => entry.o);
  if (!rows.length) {
    el.list.innerHTML = codeByRef
      ? `<li class="diff-empty">Les deux instances portent le même projet, code des recipes compris.</li>`
      : `<li class="diff-empty">Les deux instances portent le même projet, au détail près de ce que deux listings peuvent voir.</li>`;
    return;
  }
  el.list.innerHTML = rows.map(row).join("");
}

// ---- the code of every recipe ----

function hasCode(ref) {
  return !!(codeByRef && codeByRef.get(ref));
}

// paintedStatus is the verdict as the reader should see it, which is not always
// the one the snapshot gave: a recipe the listings called identical and whose
// code differs is *modifié*. One whose code could not be read keeps its status —
// nothing was established about it, and its row says so in its own line.
function paintedStatus(o) {
  const verdict = codeByRef && codeByRef.get(o.ref);
  if (o.status === "same" && verdict && !verdict.reason) return "changed";
  return o.status;
}

// codeOnlyCount is how many recipes the code pass found that the snapshot had
// called identical — the ones this whole second pass exists for.
function codeOnlyCount() {
  if (!codeByRef) return 0;
  let n = 0;
  for (const o of current.objects) {
    if (o.status === "same" && codeByRef.has(o.ref)) n++;
  }
  return n;
}

// sharedRecipes is how many recipes both instances hold, which is how many reads
// the button is about to cost. Said in the button itself: this is the one action
// in the panel whose price is worth knowing before clicking.
function sharedRecipes() {
  return current.objects.filter(
    (o) => o.kind === "recipe" && (o.status === "same" || o.status === "changed")
  ).length;
}

function renderCodeBar() {
  const n = sharedRecipes();
  el.codeBar.hidden = n === 0;
  if (!n) return;

  el.codeAll.disabled = codeRunning;
  if (codeRunning) {
    el.codeAll.textContent = "Lecture…";
    el.codeNote.textContent = `Lecture des ${n} recipes sur les deux instances.`;
    return;
  }
  if (!codeSummary) {
    el.codeAll.textContent = "Comparer le code";
    el.codeNote.textContent =
      `Le code des recipes n'est pas comparé : c'est une lecture par recipe et par instance. ` +
      `${n} recipes des deux côtés.`;
    return;
  }
  el.codeAll.textContent = "Relire";
  const parts = [`${codeSummary.read} recipes lues`, `${codeSummary.identical} identiques`];
  if (codeSummary.different) parts.push(`${codeSummary.different} différentes`);
  if (codeSummary.unreadable) parts.push(`${codeSummary.unreadable} illisibles`);
  el.codeNote.textContent = parts.join(" · ");
}

// codeReason is the line a recipe's verdict adds under its name.
function codeReason(state) {
  if (state.reason) return { text: state.reason, warn: true };
  if (state.tooLong) {
    return { text: "le code diffère, trop long pour être compté ligne à ligne", warn: false };
  }
  const what = state.code ? "code" : "paramètres";
  const bits = [];
  if (state.added) bits.push(`+${state.added}`);
  if (state.removed) bits.push(`−${state.removed}`);
  const lines = state.added + state.removed;
  return {
    text: `${what} différent : ${bits.join(" ")} ligne${lines > 1 ? "s" : ""}`,
    warn: false,
  };
}

export async function compareCode() {
  if (!current || codeRunning) return;
  codeRunning = true;
  render();
  try {
    const answer = await api("/api/diff/code", {
      instance: ctx.instance,
      project: ctx.project,
      against: current.there,
    });
    const map = new Map();
    let unreadable = 0;
    for (const recipe of answer.recipes || []) {
      map.set(recipe.name, recipe);
      if (recipe.reason) unreadable++;
    }
    codeByRef = map;
    codeSummary = {
      read: answer.read || 0,
      identical: answer.identical || 0,
      different: map.size - unreadable,
      unreadable,
    };
  } catch (err) {
    codeByRef = null;
    codeSummary = null;
    codeRunning = false;
    render();
    throw err;
  }
  codeRunning = false;
  render();
  onPainted();
}

function row(o) {
  const verdict = codeByRef && codeByRef.get(o.ref);
  const lines = (o.reasons || []).map((r) => ({ text: r, warn: false }));
  if (verdict) lines.push(codeReason(verdict));
  const reasons = lines
    .map((r) => `<span class="diff-reason${r.warn ? " warn" : ""}">${escapeHTML(r.text)}</span>`)
    .join("");
  // Only a recipe that differs has code to compare, and only one that exists on
  // both sides: there is nothing to put beside a recipe the other instance has
  // never heard of. A recipe the code pass found different gets the button even
  // when the listings called it identical — that is the case the pass is for —
  // and one that could not be read does not, because the drill-down would fail
  // the same way.
  const readable = !verdict || !verdict.reason;
  const code =
    o.kind === "recipe" && readable && (o.status === "changed" || verdict)
      ? `<button class="diff-code-btn" type="button" data-code="${escapeHTML(o.ref)}">code</button>`
      : "";
  const status = paintedStatus(o);
  const open = expanded && expanded.ref === o.ref
    ? `<div class="diff-code">${codeHTML(expanded)}</div>`
    : "";
  return `<li class="diff-item diff-${escapeHTML(status)}" data-ref="${escapeHTML(o.ref)}">
      <div class="diff-row">
        <span class="diff-dot" aria-hidden="true"></span>
        <span class="diff-name">${escapeHTML(o.name)}</span>
        <span class="diff-status">${escapeHTML(WORDS[status] || status)}</span>
        ${code}
      </div>
      ${reasons}${open}
    </li>`;
}

function codeHTML(state) {
  if (state.loading) return `<span class="diff-reason">Lecture des deux côtés…</span>`;
  if (state.error) return `<span class="diff-reason warn">${escapeHTML(state.error)}</span>`;
  if (state.identical) return `<span class="diff-reason">Le code est identique des deux côtés.</span>`;
  if (state.tooLong) {
    return `<span class="diff-reason warn">Le code diffère, mais il est trop long pour être comparé ligne à ligne.</span>`;
  }
  return (state.lines || [])
    .map((l) => {
      const kind = l.kind === "+" ? "add" : l.kind === "-" ? "del" : l.kind === "@" ? "fold" : "keep";
      const mark = l.kind === "@" ? "" : l.kind;
      return `<div class="dl dl-${kind}"><span class="dl-mark">${escapeHTML(mark)}</span>${escapeHTML(l.text)}</div>`;
    })
    .join("");
}

async function showCode(ref) {
  if (expanded && expanded.ref === ref) {
    expanded = null;
    render();
    return;
  }
  expanded = { ref, loading: true };
  render();
  try {
    const diff = await api("/api/diff/recipe", {
      instance: ctx.instance,
      project: ctx.project,
      against: current.there,
      name: ref,
    });
    if (!expanded || expanded.ref !== ref) return;
    expanded = { ref, ...diff };
  } catch (err) {
    if (!expanded || expanded.ref !== ref) return;
    expanded = { ref, error: err.message };
  }
  render();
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

el.codeAll.addEventListener("click", () => {
  compareCode().catch((err) => {
    el.codeNote.textContent = err.message;
  });
});

el.list.addEventListener("click", (e) => {
  const codeBtn = e.target.closest(".diff-code-btn");
  if (codeBtn) {
    showCode(codeBtn.dataset.code);
    return;
  }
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
