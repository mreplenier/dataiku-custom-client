// Application shell: instance and project selection, the flow fetch, keyboard
// handling and the inspector. The canvas itself lives in flow.js.

import { FlowView } from "./flow.js";
import { api, escapeHTML } from "./api.js";
import { initSettings, isSettingsOpen } from "./settings.js";
import { initHome, isHomeOpen } from "./home.js";
import { initTheme, toggleTheme, onThemeChange } from "./theme.js";
import { initEditor, setEditorContext, openEditor, closeEditor, isEditorOpen } from "./editor.js";

const $ = (id) => document.getElementById(id);

const el = {
  instance: $("instance"),
  projectBtn: $("project-btn"),
  projectLabel: $("project-label"),
  search: $("search"),
  stats: $("stats"),
  fit: $("fit"),
  refresh: $("refresh"),
  theme: $("theme-btn"),
  pill: $("lineage-pill"),
  pillText: $("lineage-pill-text"),
  canvas: $("canvas"),
  overlay: $("overlay"),
  overlayIcon: $("overlay-icon"),
  overlayTitle: $("overlay-title"),
  overlayBody: $("overlay-body"),
  overlayHint: $("overlay-hint"),
  inspector: $("inspector"),
  inspKind: $("insp-kind"),
  inspName: $("insp-name"),
  inspFields: $("insp-fields"),
  inspOpen: $("insp-open"),
  inspEdit: $("insp-edit"),
  lineageSeg: $("lineage-seg"),
  searchMode: $("search-mode"),
  columns: $("insp-columns"),
  colCount: $("insp-col-count"),
  colList: $("insp-col-list"),
  inspClose: $("insp-close"),
  zoomIn: $("zoom-in"),
  zoomOut: $("zoom-out"),
  zoomLevel: $("zoom-level"),
  palette: $("palette"),
  paletteInput: $("palette-input"),
  paletteList: $("palette-list"),
  toast: $("toast"),
};

const state = {
  instances: [],
  instance: null,
  projects: [],
  project: null,
  flow: null,

  // Adjacency, both ways, rebuilt with each flow. The lineage walk needs it and
  // the payload does not carry it: edges arrive as a flat list.
  adj: { up: new Map(), down: new Map() },

  // The lineage currently on screen, as {id, dir}, or null. Kept so that
  // selecting another node can answer the same question about it rather than
  // making the user ask again.
  lineage: null,

  // "nodes" or "columns": what the search field searches.
  searchMode: "nodes",

  // The project's column index, as {byDataset, datasets, ...}, loaded on first
  // use and kept for the project it was loaded for. null until then.
  columns: null,
  columnsFor: null,

  // Which way a lineage runs when an object is selected, and whether one runs
  // at all. Read back from the last session.
  lineageDir: "both",

  // The column lineage on screen, as {dataset, column}, or null.
  columnLineage: null,

  // Nodes by id. The flow arrives as a list and three different questions here
  // need to resolve an id to its kind.
  nodeById: new Map(),
  // Tracks the newest request so a slow response for a project the user has
  // already navigated away from cannot overwrite the current view.
  requestSeq: 0,
};

const view = new FlowView(el.canvas);

// ---- overlay states ----

function showOverlay(title, body, { hint = "", spinner = false, error = false } = {}) {
  // The landing page sits above the overlay, so anything the overlay has to say —
  // a load in progress, or a key that stopped working after a settings change —
  // would otherwise be announced behind it.
  home.hide();
  el.overlayTitle.textContent = title;
  el.overlayBody.textContent = body || "";
  el.overlayHint.textContent = hint || "";
  el.overlayIcon.className = "overlay-icon" + (error ? " error" : "");
  el.overlayIcon.innerHTML = spinner
    ? '<div class="spinner"></div>'
    : error
    ? iconAlert()
    : iconFlow();
  el.overlay.classList.add("visible");
}

function hideOverlay() {
  el.overlay.classList.remove("visible");
}

// goHome is the only way the landing page is opened from here, because showing it
// and clearing the overlay have to happen together: "Flow vide" left behind the
// home screen would come back the moment a project was chosen.
function goHome() {
  hideOverlay();
  home.show();
}

function iconFlow() {
  return `<svg width="19" height="19" viewBox="0 0 20 20" fill="none">
    <rect x="1.5" y="3" width="5" height="4.5" rx="1.3" stroke="currentColor" stroke-width="1.3"/>
    <rect x="1.5" y="12.5" width="5" height="4.5" rx="1.3" stroke="currentColor" stroke-width="1.3"/>
    <rect x="13" y="7.8" width="5" height="4.5" rx="1.3" stroke="currentColor" stroke-width="1.3"/>
    <path d="M6.5 5.25h3.2c1 0 1.5.6 1.5 1.6v1.4M6.5 14.75h3.2c1 0 1.5-.6 1.5-1.6v-1.4"
          stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>
  </svg>`;
}

function iconAlert() {
  return `<svg width="19" height="19" viewBox="0 0 20 20" fill="none">
    <circle cx="10" cy="10" r="7.4" stroke="currentColor" stroke-width="1.4"/>
    <path d="M10 6.2v4.6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
    <circle cx="10" cy="13.6" r="0.9" fill="currentColor"/>
  </svg>`;
}

let toastTimer = null;
function toast(message, isError = false) {
  el.toast.textContent = message;
  el.toast.className = "toast" + (isError ? " error" : "");
  el.toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.toast.hidden = true; }, 3600);
}

// ---- boot ----

// boot takes the project to open, if one was named on the command line. It is
// a parameter rather than global state because boot() is also what runs after a
// settings change that invalidated the current instance, and that rerun should
// land on the landing page rather than reopening a project the user has moved on
// from.
async function boot({ project = "" } = {}) {
  showOverlay("Connexion aux instances…", "", { spinner: true });
  try {
    const data = await api("/api/instances");
    state.instances = data.instances || [];
    if (!state.instances.length) {
      showOverlay("Aucune instance configurée", "Ajoutez votre instance DSS dans les réglages.", {
        hint: "Ouvrez les réglages avec Ctrl+, ou l'icône en haut à droite.",
        error: true,
      });
      return;
    }

    renderInstanceOptions();

    const usable = state.instances.find((i) => i.name === data.default && i.hasKey)
      || state.instances.find((i) => i.hasKey);
    if (!usable) {
      showOverlay(
        "Aucune clé d'API disponible",
        "Aucune instance configurée n'a de clé utilisable.",
        { hint: "Renseignez-la dans les réglages (Ctrl+,), ou exportez DKU_<INSTANCE>_API_KEY.", error: true }
      );
      return;
    }
    state.instance = usable.name;
    el.instance.value = usable.name;

    await loadProjects();
    if (project) {
      // Match the project list case-insensitively: DSS keys are uppercase, and
      // `dku flow myproj` should open the flow rather than 404 on a shift key.
      const match = state.projects.find((p) => p.projectKey.toLowerCase() === project.toLowerCase());
      // An unmatched key is still opened, so the failure names the project the
      // user asked for instead of silently dropping it.
      await loadFlow(match ? match.projectKey : project);
      return;
    }
    // The landing page replaces what used to be an overlay telling the user to go
    // and open the project picker — an empty state standing in for a home screen.
    goHome();
  } catch (err) {
    showOverlay("Connexion impossible", err.message, { hint: err.hint, error: true });
  }
}

function renderInstanceOptions() {
  el.instance.innerHTML = "";
  for (const inst of state.instances) {
    const opt = document.createElement("option");
    opt.value = inst.name;
    // Flagging a missing key in the picker itself avoids a confusing failure one
    // click later.
    opt.textContent = inst.name + (inst.hasKey ? "" : " (clé manquante)");
    opt.disabled = !inst.hasKey;
    el.instance.append(opt);
  }
  if (state.instance) el.instance.value = state.instance;
}

// afterSettingsSaved re-reads the instance list without disturbing a flow that is
// already on screen. Rerunning boot() would drop the user back on the empty state
// for what may have been a one-character edit to the GitLab URL.
async function afterSettingsSaved() {
  const data = await api("/api/instances");
  state.instances = data.instances || [];

  const stillUsable = state.instances.some((i) => i.name === state.instance && i.hasKey);
  if (!stillUsable) {
    state.project = null;
    state.flow = null;
    await boot();
    return;
  }
  renderInstanceOptions();
  await loadProjects();
}

async function loadProjects() {
  const data = await api("/api/projects", { instance: state.instance });
  state.projects = data.projects || [];
  home.setContext({ instance: state.instance, projects: state.projects });
}

async function loadFlow(projectKey, { refresh = false } = {}) {
  const seq = ++state.requestSeq;
  state.project = projectKey;
  el.projectLabel.textContent = projectKey;
  showOverlay(`Chargement de ${projectKey}…`, "", { spinner: true });

  try {
    const flow = await api("/api/flow", {
      instance: state.instance,
      project: projectKey,
      refresh: refresh ? "1" : "",
    });
    // A superseded response is discarded rather than rendered.
    if (seq !== state.requestSeq) return;

    state.flow = flow;
    state.adj = buildAdjacency(flow);
    state.nodeById = new Map((flow.nodes || []).map((n) => [n.id, n]));
    state.columnLineage = null;
    renderPill();
    setEditorContext({ instance: state.instance, project: projectKey });
    state.lineage = null;
    if (state.columnsFor !== columnsKey(projectKey)) {
      state.columns = null;
      state.columnsFor = null;
    }
    view.setData(flow);
    renderStats(flow.stats);
    closeEditor();
    closeInspector();
    // Recorded on success only, so a project that failed to open never becomes a
    // suggestion on the landing page.
    home.remember(projectKey);

    if (!flow.nodes.length) {
      showOverlay("Flow vide", `${projectKey} ne contient aucun objet.`);
    } else {
      hideOverlay();
    }
    el.search.value = "";
    runSearch();
  } catch (err) {
    if (seq !== state.requestSeq) return;
    showOverlay("Chargement impossible", err.message, { hint: err.hint, error: true });
  }
}

function renderStats(s) {
  if (!s) { el.stats.textContent = ""; return; }
  const parts = [
    `<b>${s.nodeCount}</b> objets`,
    `<b>${s.edgeCount}</b> liens`,
    `<b>${s.layerCount}</b> niveaux`,
  ];
  if (s.zoneCount) parts.push(`<b>${s.zoneCount}</b> zones`);
  // Surfacing the timings is not vanity: it is the claim this tool makes, and
  // showing it lets the user see when DSS itself is the slow part.
  const timing = s.cached
    ? `<span class="cached">cache</span>`
    : `${s.fetchMs} ms API <span class="sep">·</span> ${s.layoutMs} ms layout`;
  el.stats.innerHTML = parts.join(' <span class="sep">·</span> ') +
    ' <span class="sep">·</span> ' + timing;
}

// ---- columns ----
//
// The column index is a second request, heavier than the flow and useless to
// most visits, so it is fetched the first time something actually needs it: a
// column search, or a dataset whose columns the inspector wants to list. The
// server caches it per project, so the cost is paid once.

function columnsKey(projectKey) {
  return state.instance + "/" + projectKey;
}

async function ensureColumns() {
  const key = columnsKey(state.project);
  if (state.columns && state.columnsFor === key) return state.columns;
  if (!state.project) return null;

  const data = await api("/api/columns", { instance: state.instance, project: state.project });
  const byDataset = new Map();
  for (const d of data.datasets || []) byDataset.set(d.name, d.columns || []);
  state.columns = { ...data, byDataset };
  state.columnsFor = key;
  return state.columns;
}

// searchColumns lights up every dataset holding a matching column. The graph can
// only say which *dataset* matched, which is why the inspector marks the column
// that did.
function searchColumns(query) {
  const q = query.trim().toLowerCase();
  if (!q || !state.columns) {
    view.setMatches(null);
    return 0;
  }
  const hits = new Set();
  for (const [dataset, columns] of state.columns.byDataset) {
    if (columns.some((c) => (c.name || "").toLowerCase().includes(q))) hits.add(dataset);
  }
  view.setMatches(hits);
  return hits.size;
}

async function setSearchMode(mode) {
  if (mode === state.searchMode) return;
  state.searchMode = mode;
  for (const btn of el.searchMode.querySelectorAll(".seg-btn")) {
    btn.setAttribute("aria-pressed", String(btn.dataset.mode === mode));
  }
  el.search.placeholder = mode === "columns" ? "Filtrer par colonne…" : "Filtrer le flow…";

  // Whichever mode is leaving takes its highlighting with it.
  view.setFilter("");
  view.setMatches(null);
  state.lineage = null;
  renderLineage();

  if (mode === "columns") {
    try {
      const index = await ensureColumns();
      if (index) toast(`${index.columnCount} colonnes dans ${index.datasetCount} datasets`);
    } catch (err) {
      toast(err.message, true);
      return;
    }
  }
  runSearch();
  el.search.focus();
}

function runSearch() {
  const value = el.search.value;
  if (state.searchMode === "columns") {
    const count = searchColumns(value);
    el.search.title = value.trim() ? `${count} dataset(s) contiennent cette colonne` : "";
    renderColumnList(view.selected);
    return;
  }
  const count = view.setFilter(value);
  el.search.title = value.trim() ? `${count} objet(s) correspondent` : "";
}

// renderColumnList fills the inspector's column list for a dataset, loading the
// index if this is the first thing to need it. The node is captured so that a
// selection that changed while the request was in flight does not get someone
// else's columns.
async function renderColumnList(node) {
  if (!node || node.kind !== "dataset" || node.foreign) {
    el.columns.hidden = true;
    return;
  }
  if (!state.columns) {
    try {
      await ensureColumns();
    } catch {
      // No index, no list. The rest of the inspector is still worth showing.
      el.columns.hidden = true;
      return;
    }
    if (view.selected?.id !== node.id) return;
  }

  const columns = state.columns.byDataset.get(node.id) || [];
  el.columns.hidden = false;
  el.colCount.textContent = String(columns.length);

  const q = state.searchMode === "columns" ? el.search.value.trim().toLowerCase() : "";
  const followed = state.columnLineage && state.columnLineage.dataset === node.id
    ? state.columnLineage.column
    : null;
  el.colList.innerHTML = columns.length
    ? columns
        .map((c) => {
          const name = c.name || "";
          const classes = [];
          if (q && name.toLowerCase().includes(q)) classes.push("match");
          if (name === followed) classes.push("followed");
          return `<li class="${classes.join(" ")}" data-column="${escapeHTML(name)}"` +
            ` title="Suivre ${escapeHTML(name)} dans le flow">` +
            `<span class="col-name">${escapeHTML(name)}</span>` +
            `<span class="col-type">${escapeHTML(c.type || "")}</span></li>`;
        })
        .join("")
    : `<li><span class="col-name">Schéma inconnu</span></li>`;
}

// walkColumn follows one column through the flow, by name.
//
// A dataset is on the column's path when its schema holds a column of that name,
// and a recipe is on it when it bridges two datasets that both do. What this
// cannot see is a rename: a SQL recipe that selects `client_id AS id` ends the
// trail here, because knowing otherwise would mean parsing every recipe's code
// in every language DSS supports. The UI says so rather than letting the result
// pass for more than it is.
function walkColumn(datasetId, column) {
  const wanted = column.toLowerCase();
  const carries = (id) => {
    const node = state.nodeById.get(id);
    if (!node || node.kind !== "dataset") return false;
    const columns = state.columns ? state.columns.byDataset.get(id) : null;
    return !!columns && columns.some((c) => (c.name || "").toLowerCase() === wanted);
  };

  const hits = new Set([datasetId]);
  for (const side of ["up", "down"]) {
    const adj = state.adj[side];
    const queue = [datasetId];
    while (queue.length) {
      const from = queue.pop();
      for (const mid of adj.get(from) || []) {
        const midNode = state.nodeById.get(mid);
        if (!midNode) continue;

        // Some flows join two data objects directly, with no recipe between.
        if (midNode.kind === "dataset") {
          if (carries(mid) && !hits.has(mid)) {
            hits.add(mid);
            queue.push(mid);
          }
          continue;
        }

        // A recipe is on the path only if the column comes out the other side.
        let bridges = false;
        for (const next of adj.get(mid) || []) {
          if (!carries(next)) continue;
          bridges = true;
          if (!hits.has(next)) {
            hits.add(next);
            queue.push(next);
          }
        }
        if (bridges) hits.add(mid);
      }
    }
  }
  return hits;
}

function showColumnLineage(datasetId, column) {
  const active = state.columnLineage;
  if (active && active.dataset === datasetId && active.column === column) {
    clearColumnLineage();
    return;
  }
  state.lineage = null;
  renderLineage();
  state.columnLineage = { dataset: datasetId, column };
  const count = view.setMatches(walkColumn(datasetId, column));
  renderColumnList(view.selected);
  renderPill();
  // Framing the result is the difference between lighting a path and showing
  // it: a column's trail crosses zones, and what it lit is usually off screen.
  view.zoomToMatches();
  toast(`Colonne ${column} : ${count} objet(s) sur son chemin (suivi par nom)`);
}

function clearColumnLineage() {
  if (!state.columnLineage) return;
  state.columnLineage = null;
  view.setMatches(null);
  renderColumnList(view.selected);
  renderPill();
}

el.colList.addEventListener("click", (e) => {
  const row = e.target.closest("li[data-column]");
  if (row && view.selected) showColumnLineage(view.selected.id, row.dataset.column);
});

el.searchMode.addEventListener("click", (e) => {
  const btn = e.target.closest(".seg-btn");
  if (btn) setSearchMode(btn.dataset.mode);
});

// ---- lineage ----
//
// The flow already knows what feeds what; lineage is only that question asked
// out loud. The walk is a breadth-first sweep over the edges in one direction,
// and "les deux" is the union of the two one-directional walks from the same
// node — deliberately not a walk over the undirected graph, which would drag in
// everything that merely shares an ancestor and light up half the project.

function buildAdjacency(flow) {
  const up = new Map();
  const down = new Map();
  for (const e of flow.edges || []) {
    if (!down.has(e.from)) down.set(e.from, []);
    down.get(e.from).push(e.to);
    if (!up.has(e.to)) up.set(e.to, []);
    up.get(e.to).push(e.from);
  }
  return { up, down };
}

function walkLineage(startId, dir) {
  const seen = new Set([startId]);
  for (const side of dir === "both" ? ["up", "down"] : [dir]) {
    const adj = state.adj[side];
    const queue = [startId];
    while (queue.length) {
      for (const next of adj.get(queue.pop()) || []) {
        if (seen.has(next)) continue;
        seen.add(next);
        queue.push(next);
      }
    }
  }
  return seen;
}

const LINEAGE_WORDS = { up: "amont", down: "aval", both: "amont et aval" };

// How selecting an object answers.
//
// "What does this depend on, and what depends on it" is the question the click
// was already standing in for, so it is asked straight away rather than on
// request. The control that used to switch the lineage on now says which way it
// runs, and it is a preference: whatever it is set to is what the next click
// does, and it survives a reload. "Aucun" is how the whole behaviour is turned
// off — which is why it belongs in that control rather than in a switch beside
// it, where it would be a second thing to understand.
const LINEAGE_KEY = "dku.lineage";
const LINEAGE_DIRS = ["none", "up", "down", "both"];

function storedLineageDir() {
  try {
    const v = localStorage.getItem(LINEAGE_KEY);
    return LINEAGE_DIRS.includes(v) ? v : "both";
  } catch {
    // Private modes and locked-down profiles throw rather than returning null.
    return "both";
  }
}

function setLineageDir(dir) {
  state.lineageDir = dir;
  try {
    localStorage.setItem(LINEAGE_KEY, dir);
  } catch {
    // Not being able to remember the choice is no reason to refuse it.
  }
}

// showLineage is the explicit ask — a click on the control, or the L key. It
// frames what it lit and says how much, which a lineage that came with the
// selection deliberately does not: see the select handler.
function showLineage(dir) {
  setLineageDir(dir);
  const node = view.selected;
  if (dir === "none" || !node) {
    clearLineage();
    // clearLineage has nothing to do when nothing was lit, but the control has
    // just changed what a click means and has to say so either way.
    renderLineage();
    return;
  }
  state.columnLineage = null;
  state.lineage = { id: node.id, dir };
  const count = view.setMatches(walkLineage(node.id, dir));
  view.zoomToMatches();
  // The text filter and the lineage both own the match set; whichever is asked
  // for last wins, and leaving a stale query in the box would misexplain what is
  // lit on screen.
  el.search.value = "";
  renderLineage();
  renderPill();
  toast(`${count - 1} objet(s) en ${LINEAGE_WORDS[dir]} de ${node.name}`);
}

function clearLineage() {
  if (!state.lineage) return;
  state.lineage = null;
  view.setMatches(null);
  renderLineage();
  renderPill();
}

// renderPill keeps the topbar honest about what is lit. Both lineages and the
// text filter share one match set, so one pill describes whichever owns it.
function renderPill() {
  let text = "";
  if (state.columnLineage) {
    text = `Colonne ${state.columnLineage.column}`;
  } else if (state.lineage) {
    const node = state.nodeById.get(state.lineage.id);
    text = `Lineage ${LINEAGE_WORDS[state.lineage.dir]} · ${node ? node.name : state.lineage.id}`;
  }
  el.pill.hidden = !text;
  el.pillText.textContent = text;
}

function clearHighlight() {
  state.lineage = null;
  state.columnLineage = null;
  view.setMatches(null);
  renderLineage();
  renderColumnList(view.selected);
  renderPill();
}

el.pill.addEventListener("click", clearHighlight);

// The control shows the mode, not what happens to be lit: it answers "what does
// clicking an object do", and that stays true after Escape has dismissed a
// lineage. What *is* lit is the pill's job.
function renderLineage() {
  for (const btn of el.lineageSeg.querySelectorAll(".seg-btn")) {
    btn.setAttribute("aria-pressed", String(btn.dataset.dir === state.lineageDir));
  }
}

el.lineageSeg.addEventListener("click", (e) => {
  const btn = e.target.closest(".seg-btn");
  if (btn) showLineage(btn.dataset.dir);
});

// ---- inspector ----

view.on("select", (node) => {
  if (!node) { closeInspector(); return; }

  el.inspector.hidden = false;
  el.inspKind.textContent = node.kind.replace(/_/g, " ");
  el.inspKind.style.setProperty("--badge-color", nodeColor(node.kind));
  el.inspName.textContent = node.name;

  const fields = [["Identifiant", node.id]];
  if (node.subType) fields.push(["Type", node.subType]);
  const zone = (state.flow.zones || []).find((z) => z.id === node.zone);
  if (zone) fields.push(["Zone", zone.name || zone.id]);
  fields.push(["Niveau", String(node.layer)]);
  if (node.foreign) fields.push(["Projet", node.foreign]);

  const upstream = state.flow.edges.filter((e) => e.to === node.id).length;
  const downstream = state.flow.edges.filter((e) => e.from === node.id).length;
  fields.push(["Amont", String(upstream)], ["Aval", String(downstream)]);

  el.inspFields.innerHTML = fields
    .map(([k, v]) => `<div><dt>${escapeHTML(k)}</dt><dd>${escapeHTML(v)}</dd></div>`)
    .join("");

  el.inspOpen.href = dssURL(node);
  el.inspEdit.hidden = node.kind !== "recipe";
  renderColumnList(node);

  // The lineage comes with the selection, in whichever direction the control is
  // set to. It does not reframe the view and says nothing in the toast: you
  // clicked something you could see, and you should still be looking at it —
  // both of those belong to the explicit ask, not to every click.
  if (state.lineageDir === "none") {
    clearLineage();
  } else {
    state.columnLineage = null;
    state.lineage = { id: node.id, dir: state.lineageDir };
    view.setMatches(walkLineage(node.id, state.lineageDir));
    el.search.value = "";
    renderPill();
  }
  renderLineage();
});

function closeInspector() {
  el.inspector.hidden = true;
  el.inspEdit.hidden = true;
  el.columns.hidden = true;
  clearLineage();
  clearColumnLineage();
}

// Deep links into DSS. A foreign object lives in its own project, so the link
// has to follow it there rather than 404 in the current one.
function dssURL(node) {
  const inst = state.instances.find((i) => i.name === state.instance);
  if (!inst) return "#";
  const project = node.foreign || state.project;
  const base = inst.url.replace(/\/$/, "");
  const encoded = encodeURIComponent(node.id.includes(".") ? node.id.split(".").pop() : node.id);
  switch (node.kind) {
    case "recipe":
      return `${base}/projects/${project}/recipes/${encoded}/`;
    case "managed_folder":
      return `${base}/projects/${project}/managedfolder/${encoded}/`;
    case "saved_model":
      return `${base}/projects/${project}/savedmodels/${encoded}/`;
    default:
      return `${base}/projects/${project}/datasets/${encoded}/explore/`;
  }
}

function nodeColor(kind) {
  const map = {
    dataset: "--node-dataset",
    recipe: "--node-recipe",
    managed_folder: "--node-folder",
    saved_model: "--node-model",
    model_evaluation_store: "--node-model",
    streaming_endpoint: "--node-streaming",
  };
  return getComputedStyle(document.documentElement)
    .getPropertyValue(map[kind] || "--node-unknown").trim();
}

// ---- command palette ----

let paletteIndex = 0;
let paletteRows = [];

function openPalette() {
  if (!state.projects.length) {
    toast("Aucun projet accessible avec cette clé", true);
    return;
  }
  el.palette.hidden = false;
  el.paletteInput.value = "";
  renderPalette("");
  el.paletteInput.focus();
}

function closePalette() {
  el.palette.hidden = true;
  el.canvas.focus();
}

function renderPalette(query) {
  const q = query.trim().toLowerCase();
  paletteRows = state.projects.filter((p) =>
    !q || p.projectKey.toLowerCase().includes(q) || (p.name || "").toLowerCase().includes(q)
  );
  paletteIndex = 0;

  if (!paletteRows.length) {
    el.paletteList.innerHTML = `<li class="palette-empty">Aucun projet ne correspond</li>`;
    return;
  }
  el.paletteList.innerHTML = paletteRows
    .slice(0, 200)
    .map((p, i) => `<li role="option" aria-selected="${i === 0}" data-i="${i}">
        <span class="key">${highlight(p.projectKey, q)}</span>
        <span class="name">${highlight(p.name || "", q)}</span>
      </li>`)
    .join("");
}

function highlight(text, q) {
  if (!q) return escapeHTML(text);
  const i = text.toLowerCase().indexOf(q);
  if (i < 0) return escapeHTML(text);
  return escapeHTML(text.slice(0, i)) +
    "<mark>" + escapeHTML(text.slice(i, i + q.length)) + "</mark>" +
    escapeHTML(text.slice(i + q.length));
}

function movePalette(delta) {
  if (!paletteRows.length) return;
  paletteIndex = (paletteIndex + delta + paletteRows.length) % paletteRows.length;
  const items = el.paletteList.querySelectorAll("li[data-i]");
  items.forEach((li, i) => li.setAttribute("aria-selected", String(i === paletteIndex)));
  items[paletteIndex]?.scrollIntoView({ block: "nearest" });
}

function choosePalette() {
  const p = paletteRows[paletteIndex];
  if (!p) return;
  closePalette();
  loadFlow(p.projectKey);
}

// ---- wiring ----

el.instance.addEventListener("change", async () => {
  state.instance = el.instance.value;
  try {
    await loadProjects();
    state.project = null;
    state.flow = null;
    view.setData({ nodes: [], edges: [], width: 0, height: 0 });
    el.projectLabel.textContent = "Choisir un projet";
    el.stats.textContent = "";
    goHome();
  } catch (err) {
    showOverlay("Chargement des projets impossible", err.message, { hint: err.hint, error: true });
  }
});

el.projectBtn.addEventListener("click", openPalette);
el.fit.addEventListener("click", () => view.fit());
el.refresh.addEventListener("click", () => {
  if (state.project) loadFlow(state.project, { refresh: true });
});
// The editor sits where the inspector sits, so one hides the other rather than
// stacking: the node it is about is named in its own header.
initEditor({
  dssURL,
  onClosed: () => { if (view.selected) el.inspector.hidden = false; },
});

function editSelected() {
  const node = view.selected;
  if (!node || node.kind !== "recipe") return;
  el.inspector.hidden = true;
  openEditor(node);
}

el.inspEdit.addEventListener("click", editSelected);

el.theme.addEventListener("click", toggleTheme);

// No stylesheet rule reaches the canvas, so it does not follow a theme change on
// its own: it has to be told to re-read the palette and repaint.
onThemeChange(() => view.refreshColors());

el.inspClose.addEventListener("click", () => view.select(null));
el.zoomIn.addEventListener("click", () => view.zoomBy(1.25));
el.zoomOut.addEventListener("click", () => view.zoomBy(0.8));

view.on("viewport", (scale) => {
  el.zoomLevel.textContent = Math.round(scale * 100) + "%";
});

// Filtering is applied as the user types. It runs over an in-memory array, so
// there is no need to debounce a network call — only to avoid re-rendering more
// than once per frame, which the renderer already handles.
el.search.addEventListener("input", () => {
  state.lineage = null;
  state.columnLineage = null;
  renderLineage();
  renderPill();
  runSearch();
});

el.search.addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    view.zoomToMatches();
  } else if (e.key === "Escape") {
    el.search.value = "";
    runSearch();
    el.canvas.focus();
  }
});

el.paletteInput.addEventListener("input", () => renderPalette(el.paletteInput.value));
el.paletteInput.addEventListener("keydown", (e) => {
  switch (e.key) {
    case "ArrowDown": e.preventDefault(); movePalette(1); break;
    case "ArrowUp":   e.preventDefault(); movePalette(-1); break;
    case "Enter":     e.preventDefault(); choosePalette(); break;
    case "Escape":    e.preventDefault(); closePalette(); break;
  }
});
el.paletteList.addEventListener("click", (e) => {
  const li = e.target.closest("li[data-i]");
  if (!li) return;
  paletteIndex = Number(li.dataset.i);
  choosePalette();
});
el.palette.addEventListener("click", (e) => {
  if (e.target === el.palette) closePalette();
});

// The settings sheet owns the keyboard while it is up, so its own inputs keep
// working and the flow shortcuts cannot fire behind it.
const settings = initSettings({
  onSaved: async () => {
    try {
      await afterSettingsSaved();
    } catch (err) {
      toast(err.message, true);
    }
  },
});

// initHome runs before boot() so that boot can show the landing page. The home
// screen knows nothing about loading a flow; it hands back a project key.
const home = initHome({
  onOpen: (projectKey) => loadFlow(projectKey),
  onSettings: () => settings.open(),
});

document.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === ",") {
    e.preventDefault();
    if (!isSettingsOpen()) settings.open();
    return;
  }
  if (isSettingsOpen()) return;

  // The editor owns Escape while it is open, including from inside its own text
  // area, which the typing guard below would otherwise swallow.
  if (isEditorOpen() && e.key === "Escape") {
    e.preventDefault();
    closeEditor();
    return;
  }

  // A text area is somewhere you type: without it here, writing "refresh" in a
  // Python recipe would reload the flow six times.
  const typing = e.target instanceof HTMLInputElement ||
    e.target instanceof HTMLSelectElement ||
    e.target instanceof HTMLTextAreaElement;

  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
    e.preventDefault();
    el.palette.hidden ? openPalette() : closePalette();
    return;
  }
  // The landing page has its own search field and its own arrow-key handling, so
  // the flow shortcuts stay out of its way — Ctrl+K above is the one exception,
  // since the palette is useful from anywhere.
  if (isHomeOpen()) return;
  if (typing) return;

  switch (e.key) {
    case "/":
      e.preventDefault();
      el.search.focus();
      el.search.select();
      break;
    case "f": case "F":
      view.fit();
      break;
    case "r": case "R":
      if (state.project) loadFlow(state.project, { refresh: true });
      break;
    case "t": case "T":
      toggleTheme();
      break;
    case "l": case "L":
      if (view.selected) showLineage("both");
      break;
    case "e": case "E":
      editSelected();
      break;
    case "Escape":
      // Escape unwinds one layer at a time, ending at the landing page rather
      // than at a flow with nothing selected and no way back but the mouse.
      if (!el.palette.hidden) closePalette();
      else if (state.lineage || state.columnLineage) clearHighlight();
      else if (!el.inspector.hidden) view.select(null);
      else goHome();
      break;
  }
});

// `dku flow` passes the opening screen in the URL fragment: #settings when it
// starts without a usable configuration, so the first run lands on the form
// instead of on an empty flow view, and #project=KEY when a project was named on
// the command line.
const start = parseStartFragment(location.hash);
if (start.settings) settings.open();

function parseStartFragment(hash) {
  if (hash === "#settings") return { settings: true, project: "" };
  const prefix = "#project=";
  if (hash.startsWith(prefix)) {
    try {
      return { settings: false, project: decodeURIComponent(hash.slice(prefix.length)) };
    } catch {
      // A malformed escape is not worth failing the whole start over; the
      // landing page is the right place to land when we cannot tell what was
      // asked for.
      return { settings: false, project: "" };
    }
  }
  return { settings: false, project: "" };
}

// The theme is already on screen — index.html stamps it before the first paint.
// initTheme hands it to the two places a stylesheet rule cannot reach: the
// native window's title bar, and the canvas.
initTheme();

// Which way a selection's lineage runs is remembered between sessions, so the
// control has to show last time's answer before anything is selected.
state.lineageDir = storedLineageDir();
renderLineage();

boot({ project: start.project });
