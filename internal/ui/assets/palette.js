// The palette — the one search this window has.
//
// Everything this window can do is reachable from a keyboard shortcut, and that
// is exactly the problem: a shortcut is only reachable by someone who already
// knows it exists. Fourteen of them have accumulated, and the menu that could
// have listed them is deliberately short. So here is the other door — one key,
// type what you want, press Enter — and it is the door that teaches the
// shortcuts rather than replacing them, because each entry carries its own.
//
// It used to share the window with a second field, the filter in the top bar,
// and the two answered the same question — "where is sinistres_scores" — with
// different keys, different results and a mode switch for columns that only
// one of them had. There is one field now. It searches every kind of thing at
// once, which is the point rather than a convenience: `sinistres_scores` is a
// dataset, `construire` is a command and `RISQUE` is a project, and someone
// reaching for the palette has one of them in mind and no interest in saying
// which. A sigil narrows to one kind, for when the one you want is buried
// under a hundred of the others — and the row of chips under the field is what
// makes the sigils findable, since a prefix nobody has seen is a prefix nobody
// types.
//
// The ranking is the whole of whether this is pleasant. Typed prefixes beat word
// starts, word starts beat scattered letters, and a short label beats a long one
// on an equal match — so `sc` finds `scores` before `sinistres_collecte`.

import { escapeHTML } from "./api.js";
import { morph, morphPop } from "./motion.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("palette"),
  inner: $("palette").querySelector(".palette-inner"),
  input: $("palette-input"),
  kinds: $("palette-kinds"),
  list: $("palette-list"),
  foot: $("palette-foot"),
};

// One sigil per kind, and the sigils are the ones two other tools already
// taught: `>` for commands and `@` for the thing you name most (VS Code, Slack),
// `#` for the container (Slack). `!`, `:` and `*` are the three that need no
// modifier on an AZERTY keyboard.
export const KINDS = [
  { kind: "command", sigil: ">", label: "Commandes", empty: "Aucune commande ne correspond" },
  { kind: "dataset", sigil: "@", label: "Datasets", empty: "Aucun dataset ne correspond" },
  { kind: "recipe", sigil: "!", label: "Recipes", empty: "Aucune recipe ne correspond" },
  { kind: "column", sigil: ":", label: "Colonnes", empty: "Aucune colonne ne correspond" },
  { kind: "project", sigil: "#", label: "Projets", empty: "Aucun projet ne correspond" },
  { kind: "scenario", sigil: "*", label: "Scénarios", empty: "Aucun scénario ne correspond" },
  { kind: "code", sigil: "$", label: "Code", empty: "Aucune recipe ne contient ça" },
];
const BY_SIGIL = new Map(KINDS.map((k) => [k.sigil, k]));
const BY_KIND = new Map(KINDS.map((k) => [k.kind, k]));

let source = () => [];
let rows = [];
let index = 0;
// The source's own answer to the query — "light everything that matches" —
// shown in the footer rather than as a row, so that Enter still picks the
// best object and the offer is still on screen under two hundred of them.
let pinned = null;

export function initPalette(options = {}) {
  source = options.source || source;
  renderKinds(null);
}

// ---- la largeur ----
//
// C'est la rangée de puces qui décide de la largeur de la palette, parce que
// c'est là qu'on apprend les sigles et qu'une puce réduite à « Comma… »
// n'apprend rien.
//
// Combien elle mesure, seul le navigateur le sait : la largeur d'un libellé
// dépend de la police qui a vraiment été chargée, et Inter n'est pas toujours
// celle-là. Un nombre en dur réglé sur une machine — 640 px, mesuré en headless
// — mettait les huit libellés en points de suspension sur une autre, jusqu'à
// « T… » pour « Tout ». Donc on mesure, ici, où c'est mesurable.
//
// C'est la seule chose de cette fenêtre que le navigateur calcule plutôt que
// peint, et c'est parce qu'elle n'est pas calculable ailleurs : le serveur ne
// sait pas quelle police l'utilisateur a.

// MIN_WIDTH est le plancher : en dessous, ce sont les résultats qui souffrent —
// une ligne de code trouvée doit tenir sur une ligne.
const MIN_WIDTH = 560;

function fitToKinds() {
  // Un sous-arbre `display: none` mesure zéro : ça n'a de sens qu'ouvert.
  if (el.panel.hidden) return;
  // offsetWidth et pas getBoundingClientRect : le second rend le rectangle
  // *transformé*, et le panneau s'ouvre sur une animation qui part de
  // `scale(0.99)`. Mesuré là, tout revenait 1 % trop petit — six pixels sur
  // six cents, soit moins d'un pixel par puce, soit exactement assez pour que
  // six libellés sur huit s'affichent avec des points de suspension.
  const shown = el.kinds.offsetWidth;
  // Les marges et les bordures du panneau autour de la rangée, mesurées plutôt
  // que recopiées de la feuille de style, où elles changeraient sans prévenir.
  const chrome = el.inner.offsetWidth - shown;
  // À `max-content`, aucune puce ne rétrécit : c'est la largeur qu'il faudrait.
  el.kinds.style.width = "max-content";
  const need = el.kinds.offsetWidth;
  el.kinds.style.width = "";
  if (!need) return;
  // Un pixel par puce : offsetWidth arrondit à l'entier et chaque puce peut y
  // perdre une fraction que le rendu, lui, ne perd pas.
  const want = Math.max(MIN_WIDTH, need + chrome + el.kinds.children.length);
  // Le `min` reste en CSS : une fenêtre trop étroite pour tout montrer coupe
  // les libellés plutôt que de déborder, et c'est la bonne dégradation.
  el.inner.style.width = `min(${want}px, calc(100vw - 32px))`;
}

// À chaque ouverture, et pas une fois pour toutes : la police peut arriver
// après le premier rendu, la fenêtre changer de taille ou de zoom, et une
// mesure gardée en cache serait celle d'un état qui n'est plus. Huit éléments
// mesurés à l'ouverture d'un panneau qui se rend entièrement au même moment ne
// se voient pas.

export function isPaletteOpen() {
  return !el.panel.hidden;
}

// The palette opens out of the search field in the bar, and folds back into it
// when it is dismissed. A choice closes it without the fold: the entry that was
// picked is about to change what is on screen, and one transition at a time.
export function openPalette(prefill = "") {
  morphPop(document.getElementById("search-btn"), el.panel.querySelector(".palette-inner"), true, () => {
    el.panel.hidden = false;
    fitToKinds();
    el.input.value = prefill;
    render(prefill);
    el.input.focus();
    // The caret goes after a sigil rather than over it: opening with `:` means
    // "now type a column", not "now replace the colon".
    const n = el.input.value.length;
    el.input.setSelectionRange(prefill && BY_SIGIL.has(prefill[0]) ? n : 0, n);
  });
}

export function closePalette(animate = true) {
  const hide = () => { el.panel.hidden = true; };
  if (animate) {
    morphPop(document.getElementById("search-btn"), el.panel.querySelector(".palette-inner"), false, hide);
  } else {
    hide();
    document.getElementById("search-btn").classList.remove("pop-open");
  }
}

export function togglePalette() {
  if (isPaletteOpen()) closePalette();
  else openPalette();
}

// refreshPalette re-reads the source without touching the query. It is for the
// source that had to go and fetch something — the column index, the scenarios,
// the code search — and now has more to say about the same characters.
export function refreshPalette() {
  if (isPaletteOpen()) render(el.input.value);
}

// ---- the query ----

// parse splits the query into what kind it asks for and what it asks. The
// sigil is only a sigil at the very start: `@` in the middle of a name is a
// character of the name.
function parse(raw) {
  const text = raw.trim();
  const k = BY_SIGIL.get(text[0]);
  if (!k) return { kind: null, q: text.toLowerCase() };
  return { kind: k.kind, q: text.slice(1).trim().toLowerCase() };
}

// setKind rewrites the prefix and keeps what was typed after it, so that
// clicking a chip mid-word narrows the same word rather than starting over.
function setKind(kind) {
  const { q } = parse(el.input.value);
  const k = BY_KIND.get(kind);
  el.input.value = k ? k.sigil + q : q;
  render(el.input.value);
  el.input.focus();
}

// ---- ranking ----

// match returns how well an entry matches, as {score, tier, span}: a score of
// 0 for no match at all, the tier it matched on, and the span of the text to
// underline when the match is one run. Higher is better; the shape of the
// scale matters more than its numbers.
//
// Four tiers, and a query takes the best one it reaches. An exact match, then
// a typed prefix, then the query found whole inside the text — at the start of
// a word first, since that is what someone means far more often than the
// middle of one. Below those, two ways of being nearly right that a search over
// six hundred names has to allow for: the query with a typo in it, and the
// query as letters scattered through the text. The typo beats the scatter,
// because `sinsitres` is a word someone typed too fast and `cse` is a shape
// someone typed on purpose, and the first is the likelier of the two when both
// fit.
const NONE = { score: 0, tier: null, span: null };

export function match(text, q) {
  if (!q) return { score: 1, tier: "all", span: null };
  const haystack = text.toLowerCase();
  if (haystack === q) return { score: 1000, tier: "exact", span: [0, text.length] };

  const at = haystack.indexOf(q);
  if (at === 0) return { score: 700 - text.length, tier: "prefix", span: [0, q.length] };
  if (at > 0) {
    const before = haystack[at - 1];
    const boundary = before === " " || before === "_" || before === "." || before === "-";
    return { score: (boundary ? 500 : 300) - text.length - at, tier: "inside", span: [at, at + q.length] };
  }

  const near = approximate(haystack, q);
  if (near) {
    return { score: 220 - text.length - near.at - 60 * near.edits, tier: "near", span: [near.at, near.end] };
  }
  return scattered(haystack, q, text.length);
}

// scattered finds the letters of q in order, anywhere in the text. Worth having:
// it is how `cse` finds `compute_sinistres_export`, and nobody types the
// underscores. No span: marking six letters spread across a name makes it
// harder to read, not easier.
function scattered(haystack, q, length) {
  let i = 0;
  let gaps = 0;
  let last = -1;
  for (let j = 0; j < haystack.length && i < q.length; j++) {
    if (haystack[j] !== q[i]) continue;
    // A gap is a break between two matched letters: fewer breaks means the
    // letters sit closer to how they were typed.
    if (last >= 0 && j !== last + 1) gaps += 1;
    last = j;
    i += 1;
  }
  if (i < q.length) return NONE;
  return { score: 120 - gaps - length / 10, tier: "scattered", span: null };
}

// approximate finds q somewhere in the text with a few mistakes in it: a letter
// missing, one too many, one wrong, or two swapped. It returns where and how
// many, or null when nothing is within budget.
//
// The budget grows with the query — one mistake from five letters, two from
// ten — so that a short query cannot match a third of the flow (at four
// letters and one mistake, `mont` found every `ont`), and a long one survives
// the two typos a long name invites.
//
// The table is the edit distance of q against every substring of the text,
// which costs the two lengths multiplied: at twelve thousand column names of
// thirty characters against a ten-letter query it is a few million steps, and
// a keystroke has sixteen milliseconds to spend. Only the previous two rows are
// kept, with the start of each alignment carried alongside its cost so that
// the span can be underlined without a second pass.
// Three rows of scratch, grown to the longest text seen and never freed: the
// table is rebuilt for every entry on every keystroke, and allocating it each
// time was the cost, not filling it.
let scratch = { size: 0, cost: [], start: [] };

function approximate(haystack, q) {
  const budget = q.length >= 10 ? 2 : q.length >= 5 ? 1 : 0;
  if (!budget || haystack.length + budget < q.length) return null;
  // Cheap refusal first: a text missing more letters of the query than the
  // budget allows cannot hold it, and that is most of the flow for most queries.
  let missing = 0;
  for (const ch of q) if (!haystack.includes(ch) && ++missing > budget) return null;

  const n = haystack.length;
  const m = q.length;
  if (scratch.size < n + 1) {
    scratch = {
      size: n + 1,
      cost: [0, 1, 2].map(() => new Uint16Array(n + 1)),
      start: [0, 1, 2].map(() => new Uint16Array(n + 1)),
    };
  }
  // Row i holds, for each end position j in the text, the cost of matching the
  // first i letters of q ending there, and where that alignment began. Row 0
  // is free everywhere: the match may start at any letter of the text.
  let prev2 = null;
  let prev = { cost: scratch.cost[0], start: scratch.start[0] };
  for (let j = 0; j <= n; j++) { prev.cost[j] = 0; prev.start[j] = j; }
  for (let i = 1; i <= m; i++) {
    const cur = { cost: scratch.cost[i % 3], start: scratch.start[i % 3] };
    cur.cost[0] = i;
    cur.start[0] = 0;
    for (let j = 1; j <= n; j++) {
      const same = haystack[j - 1] === q[i - 1];
      // Substitute (or keep), delete a letter of q, insert a letter of the text.
      let cost = prev.cost[j - 1] + (same ? 0 : 1);
      let start = prev.start[j - 1];
      if (prev.cost[j] + 1 < cost) { cost = prev.cost[j] + 1; start = prev.start[j]; }
      if (cur.cost[j - 1] + 1 < cost) { cost = cur.cost[j - 1] + 1; start = cur.start[j - 1]; }
      // Two letters swapped count as one mistake, not two: it is the typo a
      // fast hand makes most.
      if (prev2 && i > 1 && j > 1 && haystack[j - 1] === q[i - 2] && haystack[j - 2] === q[i - 1]
          && prev2.cost[j - 2] + 1 < cost) {
        cost = prev2.cost[j - 2] + 1;
        start = prev2.start[j - 2];
      }
      cur.cost[j] = cost;
      cur.start[j] = start;
    }
    prev2 = prev;
    prev = cur;
  }
  let best = null;
  for (let j = 1; j <= n; j++) {
    const edits = prev.cost[j];
    if (edits > budget) continue;
    // The earliest of the equally good ends, so that the span is the leftmost
    // occurrence — the same choice indexOf makes above.
    if (!best || edits < best.edits) best = { edits, at: prev.start[j], end: j };
  }
  return best;
}

function render(query) {
  const { kind, q } = parse(query);
  renderKinds(kind);

  const got = source({ kind, q });
  // A source that has gone to fetch something says so instead of returning an
  // empty list: "nothing matches" and "not read yet" are different answers,
  // and the second one changes by itself a moment later.
  if (got && !Array.isArray(got)) {
    rows = [];
    index = 0;
    renderFoot(null);
    el.list.innerHTML = `<li class="palette-empty">${escapeHTML(got.notice || "")}</li>`;
    return;
  }

  renderFoot(got.find((e) => e.pinned) || null);
  const entries = got.filter((e) => !e.pinned && (!kind || e.kind === kind));
  rows = entries
    .map((e) => {
      // The subtitle is searched too, at a discount: a project is found by its
      // name as readily as by its key, and an object by its type.
      // A source that did its own matching says so with a rank of its own, and
      // keeps its order. The code search is the case: it matched inside a
      // recipe's source, which is not on the row, so scoring the row's text
      // against the query would rank an answer by a string it never searched —
      // and drop the ones whose name happens not to contain the query at all.
      if (e.rank != null) {
        return { entry: e, rank: e.rank, span: null, subSpan: null };
      }
      const onLabel = match(e.label, q);
      const onSub = e.sub ? match(e.sub, q) : NONE;
      const best = Math.max(onLabel.score, onSub.score * 0.6);
      return {
        entry: e,
        rank: best * (e.weight || 1),
        span: onLabel.score > 0 ? onLabel.span : null,
        subSpan: onSub.score > 0 ? onSub.span : null,
      };
    })
    .filter((r) => r.rank > 0)
    .sort((a, b) => b.rank - a.rank)
    .slice(0, 200);
  // Grouped by kind, the groups in the order their best row earned, so that a
  // heading appears once: ranked alone, datasets and recipes interleave and
  // the list reads "Datasets, Recipes, Datasets" — three lists of things that
  // are only two kinds.
  const order = [];
  for (const r of rows) if (!order.includes(r.entry.kind)) order.push(r.entry.kind);
  rows.sort((a, b) => order.indexOf(a.entry.kind) - order.indexOf(b.entry.kind));
  index = 0;

  if (!rows.length) {
    const k = BY_KIND.get(kind);
    el.list.innerHTML = `<li class="palette-empty">${escapeHTML(k ? k.empty : "Rien ne correspond")}</li>`;
    return;
  }

  let group = null;
  const html = [];
  for (const [i, r] of rows.entries()) {
    const e = r.entry;
    if (e.kind !== group) {
      group = e.kind;
      html.push(`<li class="palette-group">${escapeHTML(BY_KIND.get(group)?.label || "")}</li>`);
    }
    html.push(`<li role="option" aria-selected="${i === index}" data-i="${i}" data-kind="${escapeHTML(e.kind)}">
      <span class="key">${mark(e.label, r.span)}</span>
      <span class="name">${mark(e.sub || "", r.subSpan)}</span>
      ${e.hint ? `<kbd class="kbd-hint">${escapeHTML(e.hint)}</kbd>` : ""}
    </li>`);
  }
  el.list.innerHTML = html.join("");
}

function renderFoot(entry) {
  pinned = entry;
  el.foot.hidden = !entry;
  if (!entry) return;
  el.foot.innerHTML = `<span class="key">${escapeHTML(entry.label)}</span>
    <span class="name">${escapeHTML(entry.sub || "")}</span>
    <kbd class="kbd-hint">⇧ Entrée</kbd>`;
}

// The chips say which kind is in force and how to ask for each one. The sigil
// is on the chip because the chip is where someone learns it.
function renderKinds(active) {
  el.kinds.innerHTML =
    `<button class="seg-btn" type="button" data-kind="" aria-pressed="${active === null}"><span>Tout</span></button>` +
    KINDS.map((k) =>
      `<button class="seg-btn" type="button" data-kind="${k.kind}" aria-pressed="${active === k.kind}"
        title="Taper ${k.sigil} en tête de la recherche">
        <kbd class="palette-sigil">${escapeHTML(k.sigil)}</kbd><span>${escapeHTML(k.label)}</span></button>`
    ).join("");
}

// mark underlines the part that matched, when the match said which part: a
// run of the text, typo included, so that it is obvious why a row is in the
// list — and it matters most for the rows that are there despite a mistake.
function mark(text, span) {
  if (!span) return escapeHTML(text);
  const [a, b] = span;
  return (
    escapeHTML(text.slice(0, a)) +
    "<mark>" +
    escapeHTML(text.slice(a, b)) +
    "</mark>" +
    escapeHTML(text.slice(b))
  );
}

function move(delta) {
  if (!rows.length) return;
  index = (index + delta + rows.length) % rows.length;
  const items = el.list.querySelectorAll("li[data-i]");
  items.forEach((li, i) => li.setAttribute("aria-selected", String(i === index)));
  items[index]?.scrollIntoView({ block: "nearest" });
}

// Tab walks the kinds in the order the chips show them, and back with Shift.
// It is the key that does nothing useful in a field of its own, and a hand
// that is typing should not have to leave the keyboard to narrow.
function cycleKind(delta) {
  const { kind } = parse(el.input.value);
  const order = [null, ...KINDS.map((k) => k.kind)];
  const at = order.indexOf(kind);
  setKind(order[(at + delta + order.length) % order.length]);
}

function choose(entry = rows[index]?.entry) {
  if (!entry) return;
  // Closed before the action runs, not after: half of these open a panel of
  // their own, and a palette still up over it would be a palette the next
  // keystroke belongs to.
  closePalette(false);
  // As a morph: an entry that opens a panel over the one on the right turns
  // it into that panel, as the button in the panel itself would.
  morph(() => entry.run());
}

// ---- wiring ----

el.input.addEventListener("input", () => render(el.input.value));
el.input.addEventListener("keydown", (e) => {
  switch (e.key) {
    case "ArrowDown": e.preventDefault(); move(1); break;
    case "ArrowUp": e.preventDefault(); move(-1); break;
    case "Tab": e.preventDefault(); cycleKind(e.shiftKey ? -1 : 1); break;
    case "Enter": e.preventDefault(); choose(e.shiftKey ? pinned : undefined); break;
    case "Escape": e.preventDefault(); e.stopPropagation(); closePalette(); break;
  }
});
el.kinds.addEventListener("click", (e) => {
  const btn = e.target.closest("button[data-kind]");
  if (btn) setKind(btn.dataset.kind || null);
});
el.foot.addEventListener("click", () => choose(pinned));
el.list.addEventListener("click", (e) => {
  const li = e.target.closest("li[data-i]");
  if (!li) return;
  index = Number(li.dataset.i);
  choose();
});
el.panel.addEventListener("click", (e) => {
  if (e.target === el.panel) closePalette();
});
