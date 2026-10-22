// The landing page: what the window shows when no flow is open.
//
// It replaces a modal that said "Choisir un projet" over an empty canvas, which
// was a worse home screen wearing an error state's clothes. The job here is to
// answer, without a click, the three questions you have on opening the tool:
// which instance am I on, what was I last working on, and what else is there.
//
// Recents live in the server's interface state (prefs.js) rather than in
// config.json. They are per-machine
// interface state, not configuration: putting them in the config file would make
// a file meant to be shareable churn on every project you open. They are also
// keyed per instance, because a project key from dev means nothing on prod, and
// intersected with the live project list on every render — a project you have
// lost access to should quietly disappear from the list rather than wait to fail
// when you click it.

import { escapeHTML } from "./api.js";
import { getPref, setPref } from "./prefs.js";

const $ = (id) => document.getElementById(id);

const MAX_RECENT = 6;
// Three tiles fill the row at the page's width. The other recents are still
// kept, so that one project lost to a permission does not shorten the row.
const RECENT_TILES = 3;
const WEEK = 7 * 24 * 3600 * 1000;

const el = {
  root: $("home"),
  title: $("home-title"),
  sub: $("home-sub"),
  search: $("home-search"),
  recentSection: $("home-recent-section"),
  recentNote: $("home-recent-note"),
  recent: $("home-recent"),
  projects: $("home-projects"),
  count: $("home-count"),
  sort: $("home-sort"),
  homeBtn: $("home-btn"),
  mark: $("home-mark"),
};

let hooks = { onOpen: () => {}, onShow: () => {} };
let projects = [];
let instance = "";
// me is who the API key acts as ({login, name}), or null when /auth/info would
// not say. It is a greeting and the "vous" of the owner column, never a
// requirement.
let me = null;
// visible is the filtered list currently on screen, and cursor indexes into it.
// Both are kept so that Enter and the arrow keys act on what the user can see.
let visible = [];
// -1 is no row: nothing is marked until there is a query to answer or an
// arrow key is pressed, so the landing page does not open on a selection the
// person never made.
let cursor = -1;
// "name" is DSS's own order; "modified" puts what was touched last first. The
// choice is kept: someone who sorts by activity once does not want to say so on
// every opening.
let sortBy = getPref("dku.home.sort") === "modified" ? "modified" : "name";

export function initHome(h = {}) {
  hooks = {
    onOpen: h.onOpen || (() => {}),
    onShow: h.onShow || (() => {}),
  };

  el.search.addEventListener("input", () => {
    renderProjects();
  });

  el.search.addEventListener("keydown", (e) => {
    switch (e.key) {
      case "ArrowDown": e.preventDefault(); moveCursor(1); break;
      case "ArrowUp":   e.preventDefault(); moveCursor(-1); break;
      case "Enter":     e.preventDefault(); openCursor(); break;
      case "Escape":
        // Escape clears the filter first and only then gives up focus, so that a
        // mistyped query does not also cost you your place.
        if (el.search.value) {
          e.preventDefault();
          el.search.value = "";
          renderProjects();
        }
        break;
    }
  });

  // Delegated: both lists are rebuilt on every filter keystroke.
  for (const list of [el.recent, el.projects]) {
    list.addEventListener("click", (e) => {
      const item = e.target.closest("[data-key]");
      if (item) open(item.dataset.key);
    });
  }

  el.sort.addEventListener("click", (e) => {
    const btn = e.target.closest("[data-sort]");
    if (!btn || btn.dataset.sort === sortBy) return;
    sortBy = btn.dataset.sort;
    setPref("dku.home.sort", sortBy);
    renderProjects();
  });

  el.homeBtn.addEventListener("click", () => show());

  mark(el.mark);

  return { show, hide, isOpen, setContext, remember };
}

export function isHomeOpen() {
  return !el.root.hidden;
}
const isOpen = isHomeOpen;

// setContext is called whenever the instance or its project list changes. The
// home screen holds no opinion of its own about either; the instance is only
// the key its recents are filed under.
function setContext({ instance: name, projects: list, me: who }) {
  if (name !== undefined) instance = name;
  if (list !== undefined) projects = list;
  if (who !== undefined) me = who;
  if (isOpen()) render();
}

function show() {
  hooks.onShow();
  el.root.hidden = false;
  document.body.classList.add("on-home");
  render();
  el.search.focus();
  el.search.select();
}

function hide() {
  el.root.hidden = true;
  document.body.classList.remove("on-home");
}

function open(key) {
  if (!key) return;
  hide();
  hooks.onOpen(key);
}

// ---- the mark ----

// The flow over the greeting, by layer. Generic on purpose: it is a picture of
// what the tool is for, not of any project, so it never needs a read.
const MARK = [
  ["Bases SQL", "API partenaires", "Fichiers"],
  ["Données brutes", "Référentiels"],
  ["Nettoyage", "Enrichissement", "Qualité"],
  ["Indicateurs", "Alertes"],
  ["Tableaux de bord"],
];
// Pairs of [from, to] row indexes between one layer and the next.
const MARK_LINKS = [
  [[0, 0], [0, 1], [1, 0], [2, 1]],
  [[0, 0], [0, 1], [1, 1], [1, 2]],
  [[0, 0], [1, 0], [1, 1], [2, 1]],
  [[0, 0], [1, 0]],
];
const CARD_W = 150, CARD_H = 40, COL = 200, ROW = 64;

// mark lays the flow out and writes it into the SVG. Every piece carries the
// layer it belongs to as --h, which times both its drawing in and the build
// wave (app.css). The rows of a layer are centred on the tallest layer.
function mark(svg) {
  const tall = Math.max(...MARK.map((l) => l.length));
  const height = (tall - 1) * ROW + CARD_H;
  const width = (MARK.length - 1) * COL + CARD_W;
  const y = (layer, row) => (height - (MARK[layer].length - 1) * ROW) / 2 + row * ROW;
  svg.setAttribute("viewBox", `0 0 ${width} ${height}`);

  let lines = "", ports = "";
  MARK_LINKS.forEach((links, i) => {
    const x1 = i * COL + CARD_W, x2 = (i + 1) * COL, mx = (x1 + x2) / 2;
    for (const [a, b] of links) {
      const y1 = y(i, a) + CARD_H / 2, y2 = y(i + 1, b) + CARD_H / 2;
      lines += `<path class="hm-edge" pathLength="1" style="--h:${i + 1}" d="M${x1} ${y1}C${mx} ${y1} ${mx} ${y2} ${x2} ${y2}"/>`;
      ports += `<circle class="hm-port" style="--h:${i + 1}" cx="${x1}" cy="${y1}" r="3"/>` +
        `<circle class="hm-port" style="--h:${i + 1}" cx="${x2}" cy="${y2}" r="3"/>`;
    }
  });
  // The dashes are copies of the lines laid over them: one path cannot both
  // stay drawn and carry a dash that leaves off its ends.
  const runs = lines.replaceAll(`class="hm-edge"`, `class="hm-edge hm-run"`);

  let cards = "";
  MARK.forEach((layer, i) => layer.forEach((name, j) => {
    const goal = i === MARK.length - 1 ? " hm-goal" : "";
    cards += `<g class="hm-card${goal}" style="--h:${i}">
      <rect x="${i * COL}" y="${y(i, j)}" width="${CARD_W}" height="${CARD_H}" rx="8"/>
      <text x="${i * COL + 14}" y="${y(i, j) + CARD_H / 2}">${escapeHTML(name)}</text></g>`;
  }));
  svg.innerHTML = lines + runs + cards + ports;
}

// ---- recents ----

function recentStorageKey() {
  return `dku.recent.${instance || "?"}`;
}

function readRecents() {
  try {
    const raw = JSON.parse(getPref(recentStorageKey()));
    return Array.isArray(raw) ? raw.filter((k) => typeof k === "string") : [];
  } catch {
    // A corrupt or unavailable store is not worth an error: an empty recents
    // list is a perfectly good home screen.
    return [];
  }
}

// remember records a project as opened. Called on a successful load rather than
// on the click, so a project that failed to open does not become a suggestion.
function remember(key) {
  if (!key) return;
  const next = [key, ...readRecents().filter((k) => k !== key)].slice(0, MAX_RECENT);
  setPref(recentStorageKey(), JSON.stringify(next));
}

// ---- render ----

function render() {
  renderHead();
  renderRecents();
  renderProjects();
}

const isMine = (p) => !!me && p.ownerLogin === me.login;

function renderHead() {
  // The name DSS shows for the key's owner, as DSS writes it. It is not cut
  // down to a first name: on an instance that writes "SILVA Jessica", the
  // first word is the surname, and a greeting that guesses wrong is worse
  // than a formal one.
  const who = me && (me.name || me.login);
  el.title.textContent = who ? `Bonjour, ${who}` : "Projets";

  if (!projects.length) {
    el.sub.innerHTML = instance
      ? `Aucun projet sur <span class="home-instance">${escapeHTML(instance)}</span>`
      : "";
    return;
  }
  const n = projects.length;
  const parts = [`${n} projet${n > 1 ? "s" : ""} sur <span class="home-instance">${escapeHTML(instance)}</span>`];
  // Counted only when DSS gives dates at all: "0 modifiés" on an instance
  // that says nothing about modification would be a claim, not a count.
  if (projects.some((p) => p.modifiedOn)) {
    const since = Date.now() - WEEK;
    const week = projects.filter((p) => p.modifiedOn > since).length;
    parts.push(`${week} modifié${week > 1 ? "s" : ""} ces sept derniers jours`);
  }
  el.sub.innerHTML = parts.join(`<span class="home-sep" aria-hidden="true">·</span>`);
}

function renderRecents() {
  const byKey = new Map(projects.map((p) => [p.projectKey, p]));
  const recents = readRecents().map((k) => byKey.get(k)).filter(Boolean).slice(0, RECENT_TILES);

  el.recentSection.hidden = recents.length === 0;
  el.recentNote.textContent = recents.length === 1
    ? "Votre dernier projet ouvert"
    : `Vos ${recents.length} derniers projets ouverts`;
  el.recent.innerHTML = recents.map(tile).join("");
}

function matches(p, q) {
  // Only what the page shows: a row found by its hidden description would sit
  // in the results with nothing on it saying why.
  return [p.projectKey, p.name, p.ownerLogin, p.ownerDisplayName]
    .some((v) => (v || "").toLowerCase().includes(q));
}

function renderProjects() {
  const q = el.search.value.trim().toLowerCase();
  visible = projects.filter((p) => !q || matches(p, q));
  // Array.sort is stable, so projects without a date keep the alphabetical order
  // the server gave them, after every dated one.
  if (sortBy === "modified") visible.sort((a, b) => (b.modifiedOn || 0) - (a.modifiedOn || 0));
  // With a query, the first result is what Enter opens, and says so.
  cursor = q ? 0 : -1;

  el.count.textContent = projects.length
    ? (q ? `${visible.length} / ${projects.length}` : String(projects.length))
    : "";
  el.sort.querySelectorAll("[data-sort]").forEach((b) =>
    b.setAttribute("aria-pressed", String(b.dataset.sort === sortBy)));

  if (!projects.length) {
    el.projects.innerHTML = `<li class="home-empty">Aucun projet accessible avec cette clé.</li>`;
    return;
  }
  if (!visible.length) {
    el.projects.innerHTML = `<li class="home-empty">Aucun projet ne correspond à « ${escapeHTML(el.search.value.trim())} »</li>`;
    return;
  }
  // The cap is a rendering guard, not a filter: with several hundred projects the
  // list is no longer something you browse, it is something you search.
  el.projects.innerHTML = visible.slice(0, 120).map((p, i) => row(p, q, i === cursor)).join("");
}

// The name when DSS gives one, the login otherwise; the login stays in the
// tooltip, since it is what a colleague would search for. The key's own
// projects say "vous", which is the quickest way to spot them in a column of
// names.
function owner(p, q) {
  const who = p.ownerDisplayName || p.ownerLogin;
  if (!who) return "<span></span>";
  const label = isMine(p) ? "vous" : highlight(who, q);
  return `<span class="home-owner${isMine(p) ? " is-me" : ""}" title="${escapeHTML(p.ownerLogin || "")}">${
    avatar(p.ownerLogin || who, who)}<span class="home-owner-name">${label}</span></span>`;
}

// The initials of the name as DSS writes it, in the order it writes them:
// "SILVA Jessica" is SJ, as it is on the instance's own screens.
function initials(name) {
  const words = name.split(/[\s._-]+/).filter(Boolean);
  return words.slice(0, 2).map((w) => w[0]).join("").toUpperCase();
}

// One hue per person, hashed from the login rather than the name, so that it
// does not change when DSS starts giving a display name. The hues are the node
// tokens, which already hold their contrast in both themes.
const AVATAR_HUES = ["--node-dataset", "--node-folder", "--node-model", "--node-streaming", "--accent"];

function avatar(login, name) {
  let h = 0;
  for (const c of login) h = (h * 31 + c.charCodeAt(0)) | 0;
  const hue = AVATAR_HUES[Math.abs(h) % AVATAR_HUES.length];
  return `<span class="home-avatar" style="--av: var(${hue})" aria-hidden="true">${escapeHTML(initials(name))}</span>`;
}

// No date when DSS did not give one: a blank is honest, "à l'instant" is not.
function when(p) {
  return p.modifiedOn
    ? `<span class="home-when" title="modifié le ${escapeHTML(new Date(p.modifiedOn).toLocaleString("fr-FR"))}">${ago(p.modifiedOn)}</span>`
    : `<span class="home-when"></span>`;
}

// The name only. The key under it repeated the name on most instances, and
// the descriptions DSS fills in on its own ("The project *X* was created by…")
// were a second line per project that said nothing.
function row(p, q, active = false) {
  return `<li class="home-row${active ? " active" : ""}" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-row-name">${highlight(p.name || p.projectKey, q)}</span>
    ${owner(p, q)}
    ${when(p)}
  </li>`;
}

function tile(p) {
  return `<li class="home-tile" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-tile-body">
      <span class="home-tile-name">${escapeHTML(p.name || p.projectKey)}</span>
      <span class="home-tile-foot">${owner(p, "")}${when(p)}</span>
    </span>
  </li>`;
}

function ago(ms) {
  const min = Math.max(0, (Date.now() - ms) / 60000);
  if (min < 1) return "à l'instant";
  if (min < 60) return `il y a ${Math.round(min)} min`;
  const h = min / 60;
  if (h < 24) return `il y a ${Math.round(h)} h`;
  const d = Math.round(h / 24);
  if (d === 1) return "hier";
  if (d < 31) return `il y a ${d} j`;
  if (d < 365) return `il y a ${Math.round(d / 30)} mois`;
  return `il y a ${Math.round(d / 365)} an${d >= 730 ? "s" : ""}`;
}

function highlight(text, q) {
  const s = String(text);
  if (!q) return escapeHTML(s);
  const i = s.toLowerCase().indexOf(q);
  if (i < 0) return escapeHTML(s);
  return escapeHTML(s.slice(0, i)) +
    "<mark>" + escapeHTML(s.slice(i, i + q.length)) + "</mark>" +
    escapeHTML(s.slice(i + q.length));
}

function moveCursor(delta) {
  const rows = el.projects.querySelectorAll(".home-row");
  if (!rows.length) return;
  cursor = cursor < 0
    ? (delta > 0 ? 0 : rows.length - 1)
    : (cursor + delta + rows.length) % rows.length;
  rows.forEach((c, i) => c.classList.toggle("active", i === cursor));
  rows[cursor].scrollIntoView({ block: "nearest" });
}

function openCursor() {
  const rows = el.projects.querySelectorAll(".home-row");
  const target = rows[cursor] || (el.search.value.trim() ? rows[0] : null);
  if (target) open(target.dataset.key);
}
