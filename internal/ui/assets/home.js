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

import { api, escapeHTML } from "./api.js";
import { getPref, setPref } from "./prefs.js";

const $ = (id) => document.getElementById(id);

const MAX_RECENT = 6;
// Three tiles fill the row at the page's width. The other recents are still
// kept, so that one project lost to a permission does not shorten the row.
const RECENT_TILES = 3;
// The quick filters under the search: "mine" and the most used tags. More would
// be a second list to read, and any tag can still be typed.
const MAX_TAG_CHIPS = 6;
const WEEK = 7 * 24 * 3600 * 1000;

const el = {
  root: $("home"),
  title: $("home-title"),
  sub: $("home-sub"),
  search: $("home-search"),
  chips: $("home-chips"),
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
// not say. It is a greeting and a filter, never a requirement.
let me = null;
// visible is the filtered list currently on screen, and cursor indexes into it.
// Both are kept so that Enter and the arrow keys act on what the user can see.
let visible = [];
let cursor = 0;
// "name" is DSS's own order; "modified" puts what was touched last first. The
// choice is kept: someone who sorts by activity once does not want to say so on
// every opening.
let sortBy = getPref("dku.home.sort") === "modified" ? "modified" : "name";
// The quick filters. Not kept across visits: a narrowed list found on return
// reads as projects that went missing.
let onlyMine = false;
let tagFilter = "";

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

  el.chips.addEventListener("click", (e) => {
    const chip = e.target.closest("[data-chip]");
    if (!chip) return;
    if (chip.dataset.chip === "mine") onlyMine = !onlyMine;
    else tagFilter = tagFilter === chip.dataset.tag ? "" : chip.dataset.tag;
    renderChips();
    renderProjects();
    // Back to the field: the chips narrow what the arrow keys walk through.
    el.search.focus();
  });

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
  if (name !== undefined && name !== instance) {
    instance = name;
    // A tag of one instance's projects may name nothing on the next.
    onlyMine = false;
    tagFilter = "";
  }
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
  renderChips();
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

function renderChips() {
  const chips = [];
  const mine = projects.filter(isMine).length;
  // "Les miens" only when it narrows: owning all of them, or none, it would
  // be a button that changes nothing.
  if (mine > 0 && mine < projects.length) {
    chips.push(`<button type="button" class="home-chip" data-chip="mine" aria-pressed="${onlyMine}">Les miens<span class="home-chip-n">${mine}</span></button>`);
  }
  const uses = new Map();
  for (const p of projects) for (const t of p.tags || []) uses.set(t, (uses.get(t) || 0) + 1);
  const top = [...uses].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0], "fr")).slice(0, MAX_TAG_CHIPS);
  // A tag picked and then pushed out of the top by nothing — the list does
  // not change under it — stays on, but one from a vanished project would
  // filter to nothing with no chip left to turn it off.
  if (tagFilter && !uses.has(tagFilter)) tagFilter = "";
  for (const [t, n] of top) {
    chips.push(`<button type="button" class="home-chip" data-chip="tag" data-tag="${escapeHTML(t)}" aria-pressed="${t === tagFilter}">${escapeHTML(t)}<span class="home-chip-n">${n}</span></button>`);
  }
  el.chips.hidden = chips.length === 0;
  el.chips.innerHTML = chips.join("");
}

function renderRecents() {
  const byKey = new Map(projects.map((p) => [p.projectKey, p]));
  const recents = readRecents().map((k) => byKey.get(k)).filter(Boolean).slice(0, RECENT_TILES);

  el.recentSection.hidden = recents.length === 0;
  el.recentNote.textContent = recents.length === 1
    ? "Votre dernier projet ouvert"
    : `Vos ${recents.length} derniers projets ouverts`;
  el.recent.innerHTML = recents.map(tile).join("");
  for (const p of recents) loadThumb(p);
}

function matches(p, q) {
  return [p.projectKey, p.name, p.shortDesc, p.ownerLogin, p.ownerDisplayName, ...(p.tags || [])]
    .some((v) => (v || "").toLowerCase().includes(q));
}

function renderProjects() {
  const q = el.search.value.trim().toLowerCase();
  visible = projects.filter((p) =>
    (!q || matches(p, q)) &&
    (!onlyMine || isMine(p)) &&
    (!tagFilter || (p.tags || []).includes(tagFilter)));
  // Array.sort is stable, so projects without a date keep the alphabetical order
  // the server gave them, after every dated one.
  if (sortBy === "modified") visible.sort((a, b) => (b.modifiedOn || 0) - (a.modifiedOn || 0));
  cursor = 0;

  const narrowed = q || onlyMine || tagFilter;
  el.count.textContent = projects.length
    ? (narrowed ? `${visible.length} / ${projects.length}` : String(projects.length))
    : "";
  el.sort.querySelectorAll("[data-sort]").forEach((b) =>
    b.setAttribute("aria-pressed", String(b.dataset.sort === sortBy)));

  if (!projects.length) {
    el.projects.innerHTML = `<li class="home-empty">Aucun projet accessible avec cette clé.</li>`;
    return;
  }
  if (!visible.length) {
    el.projects.innerHTML = q
      ? `<li class="home-empty">Aucun projet ne correspond à « ${escapeHTML(el.search.value.trim())} »</li>`
      : `<li class="home-empty">Aucun projet avec ces filtres.</li>`;
    return;
  }
  // The cap is a rendering guard, not a filter: with several hundred projects the
  // list is no longer something you browse, it is something you search.
  el.projects.innerHTML = visible.slice(0, 120).map((p, i) => row(p, q, i === 0)).join("");
}

const MAX_TAGS = 3;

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
  return `<span class="home-owner${isMine(p) ? " is-me" : ""}" title="${escapeHTML(p.ownerLogin || "")}">${label}</span>`;
}

// No date when DSS did not give one: a blank is honest, "à l'instant" is not.
function when(p) {
  return p.modifiedOn
    ? `<span class="home-when" title="modifié le ${escapeHTML(new Date(p.modifiedOn).toLocaleString("fr-FR"))}">${ago(p.modifiedOn)}</span>`
    : `<span class="home-when"></span>`;
}

function tagList(p, q) {
  const tags = p.tags || [];
  const more = tags.length - MAX_TAGS;
  return tags.slice(0, MAX_TAGS).map((t) =>
    `<span class="home-tag${t === tagFilter ? " on" : ""}">${highlight(t, q)}</span>`).join("") +
    (more > 0 ? `<span class="home-tag" title="${escapeHTML(tags.slice(MAX_TAGS).join(", "))}">+${more}</span>` : "");
}

function row(p, q, active = false) {
  const desc = p.shortDesc
    ? `<span class="home-row-desc">${highlight(p.shortDesc, q)}</span>`
    : "";
  return `<li class="home-row${active ? " active" : ""}" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-row-main">
      <span class="home-row-title">${names(p, q, "home-row")}</span>
      ${desc}
    </span>
    <span class="home-row-tags">${tagList(p, q)}</span>
    ${owner(p, q)}
    ${when(p)}
  </li>`;
}

function tile(p) {
  return `<li class="home-tile" data-key="${escapeHTML(p.projectKey)}" tabindex="-1">
    <span class="home-thumb" data-thumb="${escapeHTML(p.projectKey)}" aria-hidden="true"></span>
    <span class="home-tile-body">
      <span class="home-tile-title">${names(p, "", "home-tile")}</span>
      <span class="home-tile-foot">${owner(p, "")}${when(p)}</span>
    </span>
  </li>`;
}

// ---- thumbnails ----
//
// The server sends the project's real layout, reduced (thumb.go); the page only
// turns it into SVG. Kept here by instance, project and modification date, so
// that typing in the search — which re-renders nothing of this — or coming back
// to the landing page does not ask again for a flow that has not changed.

const thumbs = new Map();

function loadThumb(p) {
  const id = `${instance}/${p.projectKey}/${p.modifiedOn || 0}`;
  let pending = thumbs.get(id);
  if (!pending) {
    pending = api("/api/flow/thumb", { instance, project: p.projectKey, v: p.modifiedOn || 0 })
      .then((t) => ({ t }), (err) => ({ err }));
    thumbs.set(id, pending);
    // A failure is not kept: the next visit asks again.
    pending.then((r) => { if (r.err) thumbs.delete(id); });
  }
  pending.then(({ t, err }) => {
    const slot = el.recent.querySelector(`[data-thumb="${CSS.escape(p.projectKey)}"]`);
    if (!slot) return;
    if (err) {
      // Said where it stopped, not left blank: an empty tile reads as an
      // empty flow, which is a different and false thing.
      slot.innerHTML = `<span class="home-thumb-note" title="${escapeHTML(err.message || "")}">Flow illisible</span>`;
      return;
    }
    slot.innerHTML = thumbSVG(t);
  });
}

function thumbSVG(t) {
  if (!t.count) return `<span class="home-thumb-note">Flow vide</span>`;
  // A margin around the flow in its own units, so that the outermost cards do
  // not touch the tile's edge whatever the flow's size.
  const pad = Math.max(t.w, t.h) * 0.04 + 12;
  const box = `${-pad} ${-pad} ${t.w + 2 * pad} ${t.h + 2 * pad}`;
  const zones = (t.zones || []).map((z) =>
    `<rect class="tz" x="${z.x}" y="${z.y}" width="${z.w}" height="${z.h}" rx="${t.byZone ? 0 : 12}"${
      z.c ? ` style="--zc:${escapeHTML(z.c)}"` : ""}/>`).join("");
  const lines = (t.lines || []).map((l) => `<polyline points="${l.join(" ")}"/>`).join("");
  const nodes = (t.nodes || []).map((n) =>
    `<rect class="tn tn-${escapeHTML(n.k || "unknown")}" x="${n.x}" y="${n.y}" width="${n.w}" height="${n.h}" rx="${Math.min(n.h / 2, 6)}"/>`).join("");
  return `<svg viewBox="${box}" preserveAspectRatio="xMidYMid meet"${t.byZone ? ` class="by-zone"` : ""}>
    <g class="tz-all">${zones}</g><g class="tl">${lines}</g><g>${nodes}</g></svg>
    <span class="home-thumb-count">${t.count} objet${t.count > 1 ? "s" : ""}${t.byZone ? `, ${(t.zones || []).length} zones` : ""}</span>`;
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
