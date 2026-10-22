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
  return [p.projectKey, p.name, p.shortDesc, p.ownerLogin, p.ownerDisplayName]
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
  // list is no longer something you browse, it is something you search.
  el.projects.innerHTML = visible.slice(0, 120).map((p, i) => row(p, q, i === 0)).join("");
}

// The project's name, and its key under it only when the two differ: a key
// repeated under an identical name is a line per project that says nothing.
function names(p, q, cls) {
  const name = p.name || p.projectKey;
  const key = name === p.projectKey
    ? ""
    : `<span class="${cls}-key">${highlight(p.projectKey, q)}</span>`;
  return `<span class="${cls}-name">${highlight(name, q)}</span>${key}`;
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

// The name on its own line, and under it what tells two projects apart: the
// key when it differs from the name, then the description.
function row(p, q, active = false) {
  const name = p.name || p.projectKey;
  const sub = [
    name !== p.projectKey ? `<span class="home-row-key">${highlight(p.projectKey, q)}</span>` : "",
    p.shortDesc ? `<span class="home-row-desc">${highlight(p.shortDesc, q)}</span>` : "",
  ].filter(Boolean).join(`<span class="home-sep" aria-hidden="true">·</span>`);
  return `<li class="home-row${active ? " active" : ""}" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-row-main">
      <span class="home-row-name">${highlight(name, q)}</span>
      ${sub ? `<span class="home-row-sub">${sub}</span>` : ""}
    </span>
    ${owner(p, q)}
    ${when(p)}
  </li>`;
}

function tile(p) {
  return `<li class="home-tile" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-tile-body">
      <span class="home-tile-title">${names(p, "", "home-tile")}</span>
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
  cursor = (cursor + delta + rows.length) % rows.length;
  rows.forEach((c, i) => c.classList.toggle("active", i === cursor));
  rows[cursor].scrollIntoView({ block: "nearest" });
}

function openCursor() {
  const rows = el.projects.querySelectorAll(".home-row");
  const target = rows[cursor] || rows[0];
  if (target) open(target.dataset.key);
}
