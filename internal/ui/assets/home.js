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

const el = {
  root: $("home"),
  search: $("home-search"),
  recentSection: $("home-recent-section"),
  recent: $("home-recent"),
  projects: $("home-projects"),
  count: $("home-count"),
  sort: $("home-sort"),
  allTitle: $("home-all-title"),
  homeBtn: $("home-btn"),
};

let hooks = { onOpen: () => {}, onShow: () => {} };
let projects = [];
let instance = "";
// visible is the filtered list currently on screen, and cursor indexes into it.
// Both are kept so that Enter and the arrow keys act on what the user can see.
let visible = [];
let cursor = 0;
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

  // Delegated: both grids are rebuilt on every filter keystroke.
  for (const list of [el.recent, el.projects]) {
    list.addEventListener("click", (e) => {
      const card = e.target.closest("[data-key]");
      if (card) open(card.dataset.key);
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

  return { show, hide, isOpen, setContext, remember };
}

export function isHomeOpen() {
  return !el.root.hidden;
}
const isOpen = isHomeOpen;

// setContext is called whenever the instance or its project list changes. The
// home screen holds no opinion of its own about either; the instance is only
// the key its recents are filed under.
function setContext({ instance: name, projects: list }) {
  if (name !== undefined) instance = name;
  if (list !== undefined) projects = list;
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
  renderRecents();
  renderProjects();
}

function renderRecents() {
  const byKey = new Map(projects.map((p) => [p.projectKey, p]));
  const recents = readRecents().map((k) => byKey.get(k)).filter(Boolean);

  el.recentSection.hidden = recents.length === 0;
  el.recent.innerHTML = recents.map((p) => card(p, "")).join("");
}

function matches(p, q) {
  return [p.projectKey, p.name, p.shortDesc, p.ownerLogin, p.ownerDisplayName, ...(p.tags || [])]
    .some((v) => (v || "").toLowerCase().includes(q));
}

function renderProjects() {
  const q = el.search.value.trim().toLowerCase();
  visible = projects.filter((p) => !q || matches(p, q));
  // Array.sort is stable, so projects without a date keep the alphabetical order
  // the server gave them, after every dated one.
  if (sortBy === "modified") visible.sort((a, b) => (b.modifiedOn || 0) - (a.modifiedOn || 0));
  cursor = 0;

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
  // grid is no longer something you browse, it is something you search.
  el.projects.innerHTML = visible.slice(0, 120).map((p, i) => card(p, q, i === 0)).join("");
}

const MAX_TAGS = 3;

function card(p, q, active = false) {
  const desc = p.shortDesc
    ? `<p class="home-card-desc">${highlight(p.shortDesc, q)}</p>`
    : "";
  const tags = p.tags || [];
  const more = tags.length - MAX_TAGS;
  const tagRow = tags.length
    ? `<div class="home-card-tags">${tags.slice(0, MAX_TAGS).map((t) =>
        `<span class="home-tag">${highlight(t, q)}</span>`).join("")}${
        more > 0 ? `<span class="home-tag" title="${escapeHTML(tags.slice(MAX_TAGS).join(", "))}">+${more}</span>` : ""}</div>`
    : "";
  // The name when DSS gives one, the login otherwise; the login stays in the
  // tooltip, since it is what a colleague would search for.
  const who = p.ownerDisplayName || p.ownerLogin;
  const owner = who
    ? `<span title="${escapeHTML(p.ownerLogin || "")}">${highlight(who, q)}</span>`
    : "<span></span>";
  // No date when DSS did not give one: a blank is honest, "à l'instant" is not.
  const when = p.modifiedOn
    ? `<span title="${escapeHTML(new Date(p.modifiedOn).toLocaleString("fr-FR"))}">modifié ${ago(p.modifiedOn)}</span>`
    : "";
  return `<li class="home-card${active ? " active" : ""}" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-card-key">${highlight(p.projectKey, q)}</span>
    <span class="home-card-name">${highlight(p.name || p.projectKey, q)}</span>
    ${desc}
    ${tagRow}
    <span class="home-card-foot">${owner}${when}</span>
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
  const cards = el.projects.querySelectorAll(".home-card");
  if (!cards.length) return;
  cursor = (cursor + delta + cards.length) % cards.length;
  cards.forEach((c, i) => c.classList.toggle("active", i === cursor));
  cards[cursor].scrollIntoView({ block: "nearest" });
}

function openCursor() {
  const cards = el.projects.querySelectorAll(".home-card");
  const target = cards[cursor] || cards[0];
  if (target) open(target.dataset.key);
}
