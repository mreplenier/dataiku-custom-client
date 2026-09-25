// The landing page: what the window shows when no flow is open.
//
// It replaces a modal that said "Choisir un projet" over an empty canvas, which
// was a worse home screen wearing an error state's clothes. The job here is to
// answer, without a click, the three questions you have on opening the tool:
// which instance am I on, what was I last working on, and what else is there.
//
// Recents live in localStorage rather than in config.json. They are per-machine
// interface state, not configuration: putting them in the config file would make
// a file meant to be shareable churn on every project you open. They are also
// keyed per instance, because a project key from dev means nothing on prod, and
// intersected with the live project list on every render — a project you have
// lost access to should quietly disappear from the list rather than wait to fail
// when you click it.

import { escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const MAX_RECENT = 6;

const el = {
  root: $("home"),
  instance: $("home-instance"),
  sub: $("home-sub"),
  search: $("home-search"),
  recentSection: $("home-recent-section"),
  recent: $("home-recent"),
  projects: $("home-projects"),
  count: $("home-count"),
  settingsBtn: $("home-settings"),
  instanceBtn: $("home-instance-btn"),
  homeBtn: $("home-btn"),
};

let hooks = { onOpen: () => {}, onSettings: () => {} };
let projects = [];
let instance = "";
// visible is the filtered list currently on screen, and cursor indexes into it.
// Both are kept so that Enter and the arrow keys act on what the user can see.
let visible = [];
let cursor = 0;

export function initHome(h = {}) {
  hooks = {
    onOpen: h.onOpen || (() => {}),
    onSettings: h.onSettings || (() => {}),
    onInstance: h.onInstance || (() => {}),
  };

  el.instanceBtn.addEventListener("click", () => {
    hide();
    hooks.onInstance();
  });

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

  el.settingsBtn.addEventListener("click", () => hooks.onSettings());
  el.homeBtn.addEventListener("click", () => show());

  return { show, hide, isOpen, setContext, remember };
}

export function isHomeOpen() {
  return !el.root.hidden;
}
const isOpen = isHomeOpen;

// setContext is called whenever the instance or its project list changes. The
// home screen holds no opinion of its own about either.
function setContext({ instance: name, projects: list }) {
  if (name !== undefined) instance = name;
  if (list !== undefined) projects = list;
  if (isOpen()) render();
}

function show() {
  el.root.hidden = false;
  render();
  el.search.focus();
  el.search.select();
}

function hide() {
  el.root.hidden = true;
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
    const raw = JSON.parse(localStorage.getItem(recentStorageKey()));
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
  try {
    localStorage.setItem(recentStorageKey(), JSON.stringify(next));
  } catch {
    // Private mode or a full quota. Recents are a convenience, not a feature to
    // fail the app over.
  }
}

// ---- render ----

function render() {
  el.instance.textContent = instance || "—";
  const n = projects.length;
  el.sub.textContent = n
    ? `${n} projet${n > 1 ? "s" : ""} accessible${n > 1 ? "s" : ""} avec votre clé.`
    : "Aucun projet accessible avec cette clé.";

  renderRecents();
  renderProjects();
}

function renderRecents() {
  const byKey = new Map(projects.map((p) => [p.projectKey, p]));
  const recents = readRecents().map((k) => byKey.get(k)).filter(Boolean);

  el.recentSection.hidden = recents.length === 0;
  el.recent.innerHTML = recents.map((p) => card(p, "")).join("");
}

function renderProjects() {
  const q = el.search.value.trim().toLowerCase();
  visible = projects.filter((p) =>
    !q ||
    p.projectKey.toLowerCase().includes(q) ||
    (p.name || "").toLowerCase().includes(q) ||
    (p.tags || []).some((t) => t.toLowerCase().includes(q))
  );
  cursor = 0;

  el.count.textContent = q ? `${visible.length} / ${projects.length}` : String(projects.length);

  if (!visible.length) {
    el.projects.innerHTML = `<li class="home-empty">Aucun projet ne correspond à « ${escapeHTML(el.search.value.trim())} »</li>`;
    return;
  }
  // The cap is a rendering guard, not a filter: with several hundred projects the
  // grid is no longer something you browse, it is something you search.
  el.projects.innerHTML = visible.slice(0, 120).map((p, i) => card(p, q, i === 0)).join("");
}

function card(p, q, active = false) {
  const owner = p.ownerLogin ? `<span class="home-card-owner">${escapeHTML(p.ownerLogin)}</span>` : "";
  const desc = p.shortDesc
    ? `<p class="home-card-desc">${escapeHTML(p.shortDesc)}</p>`
    : "";
  return `<li class="home-card${active ? " active" : ""}" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-card-key">${highlight(p.projectKey, q)}</span>
    <span class="home-card-name">${highlight(p.name || p.projectKey, q)}</span>
    ${desc}
    <span class="home-card-foot">${owner}</span>
  </li>`;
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
