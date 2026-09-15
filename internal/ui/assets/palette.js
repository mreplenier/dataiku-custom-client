// The command palette.
//
// Everything this window can do is reachable from a keyboard shortcut, and that
// is exactly the problem: a shortcut is only reachable by someone who already
// knows it exists. Fourteen of them have accumulated, and the menu that could
// have listed them is deliberately short. So here is the other door — one key,
// type what you want, press Enter — and it is the door that teaches the
// shortcuts rather than replacing them, because each entry carries its own.
//
// It searches three kinds of thing at once, which is the point rather than a
// convenience: "sinistres_scores" is an object, "construire" is a command and
// "RISQUE" is a project, and someone reaching for the palette has one of the
// three in mind and no interest in saying which. `>` narrows to commands and `@`
// to objects, for when the one you want is buried under a hundred of the others.
//
// The ranking is the whole of whether this is pleasant. Typed prefixes beat word
// starts, word starts beat scattered letters, and a short label beats a long one
// on an equal match — so `sc` finds `scores` before `sinistres_collecte`.

import { escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("palette"),
  input: $("palette-input"),
  list: $("palette-list"),
};

const GROUPS = { command: "Commandes", node: "Objets", project: "Projets" };

let source = () => [];
let rows = [];
let index = 0;

export function initPalette(options = {}) {
  source = options.source || source;
}

export function isPaletteOpen() {
  return !el.panel.hidden;
}

export function openPalette(prefill = "") {
  el.panel.hidden = false;
  el.input.value = prefill;
  render(prefill);
  el.input.focus();
  el.input.select();
}

export function closePalette() {
  el.panel.hidden = true;
}

export function togglePalette() {
  if (isPaletteOpen()) closePalette();
  else openPalette();
}

// ---- ranking ----

// score returns how well an entry matches, or 0 for no match at all. Higher is
// better; the shape of the scale matters more than its numbers.
function score(text, q) {
  if (!q) return 1;
  const haystack = text.toLowerCase();
  if (haystack === q) return 1000;

  const at = haystack.indexOf(q);
  if (at === 0) return 700 - text.length;
  if (at > 0) {
    // A match at the start of a word — after a separator — is what someone
    // means far more often than one in the middle of one.
    const before = haystack[at - 1];
    const boundary = before === " " || before === "_" || before === "." || before === "-";
    return (boundary ? 500 : 300) - text.length - at;
  }

  // Scattered letters, in order. Worth having: it is how `cse` finds
  // `compute_sinistres_export`, and nobody types the underscores.
  let i = 0;
  let gaps = 0;
  let last = -1;
  for (const ch of haystack) {
    if (ch === q[i]) {
      if (last >= 0) gaps += 1;
      last = i;
      if (++i === q.length) break;
    }
  }
  if (i < q.length) return 0;
  return 120 - gaps - text.length / 10;
}

function render(query) {
  const raw = query.trim();
  let kind = null;
  let q = raw;
  if (raw.startsWith(">")) {
    kind = "command";
    q = raw.slice(1).trim();
  } else if (raw.startsWith("@")) {
    kind = "node";
    q = raw.slice(1).trim();
  }
  q = q.toLowerCase();

  const entries = source().filter((e) => !kind || e.kind === kind);
  rows = entries
    .map((e) => {
      // The subtitle is searched too, at a discount: a project is found by its
      // name as readily as by its key, and an object by its type.
      const best = Math.max(score(e.label, q), e.sub ? score(e.sub, q) * 0.6 : 0);
      return { entry: e, rank: best * (e.weight || 1) };
    })
    .filter((r) => r.rank > 0)
    .sort((a, b) => b.rank - a.rank)
    .slice(0, 200)
    .map((r) => r.entry);
  index = 0;

  if (!rows.length) {
    el.list.innerHTML = `<li class="palette-empty">Rien ne correspond</li>`;
    return;
  }

  let group = null;
  const html = [];
  for (const [i, e] of rows.entries()) {
    if (e.kind !== group) {
      group = e.kind;
      html.push(`<li class="palette-group">${escapeHTML(GROUPS[group] || "")}</li>`);
    }
    html.push(`<li role="option" aria-selected="${i === index}" data-i="${i}" data-kind="${escapeHTML(e.kind)}">
      <span class="key">${mark(e.label, q)}</span>
      <span class="name">${mark(e.sub || "", q)}</span>
      ${e.hint ? `<kbd class="kbd-hint">${escapeHTML(e.hint)}</kbd>` : ""}
    </li>`);
  }
  el.list.innerHTML = html.join("");
}

// mark underlines the part that matched, when it is a contiguous run. Scattered
// matches are left alone: marking six letters spread across a name makes it
// harder to read, not easier.
function mark(text, q) {
  if (!q) return escapeHTML(text);
  const i = text.toLowerCase().indexOf(q);
  if (i < 0) return escapeHTML(text);
  return (
    escapeHTML(text.slice(0, i)) +
    "<mark>" +
    escapeHTML(text.slice(i, i + q.length)) +
    "</mark>" +
    escapeHTML(text.slice(i + q.length))
  );
}

function move(delta) {
  if (!rows.length) return;
  index = (index + delta + rows.length) % rows.length;
  const items = el.list.querySelectorAll("li[data-i]");
  items.forEach((li, i) => li.setAttribute("aria-selected", String(i === index)));
  items[index]?.scrollIntoView({ block: "nearest" });
}

function choose() {
  const entry = rows[index];
  if (!entry) return;
  // Closed before the action runs, not after: half of these open a panel of
  // their own, and a palette still up over it would be a palette the next
  // keystroke belongs to.
  closePalette();
  entry.run();
}

// ---- wiring ----

el.input.addEventListener("input", () => render(el.input.value));
el.input.addEventListener("keydown", (e) => {
  switch (e.key) {
    case "ArrowDown": e.preventDefault(); move(1); break;
    case "ArrowUp": e.preventDefault(); move(-1); break;
    case "Enter": e.preventDefault(); choose(); break;
    case "Escape": e.preventDefault(); closePalette(); break;
  }
});
el.list.addEventListener("click", (e) => {
  const li = e.target.closest("li[data-i]");
  if (!li) return;
  index = Number(li.dataset.i);
  choose();
});
el.panel.addEventListener("click", (e) => {
  if (e.target === el.panel) closePalette();
});
