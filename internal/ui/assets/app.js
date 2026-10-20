// Application shell: instance and project selection, the flow fetch, keyboard
// handling and the inspector. The canvas itself lives in flow.js.

import { FlowView, JOB_MARKS, addressOf, canvasFonts, measureEm } from "./flow.js";
import { api, apiPost, escapeHTML, softBreak, holdSession } from "./api.js";
import { highlight as highlightCode } from "./highlight.js";
import { morph, morphPop, islandOf } from "./motion.js";
import { initSettings, isSettingsOpen } from "./settings.js";
import { initHome, isHomeOpen } from "./home.js";
import { initTheme, toggleTheme, onThemeChange, setStartTheme, onWipe } from "./theme.js";
import {
  initEditor, setEditorContext, openEditor, closeEditor, isEditorOpen, isEditorResultOpen, closeEditorResult, isLeaving, refreshVariables, refreshTrail,
} from "./editor.js";
import { siteHTML } from "./trailmarks.js";
import {
  initDatasetPanel, setDatasetContext, openDatasetPanel,
  closeDatasetPanel, isDatasetPanelOpen,
} from "./dataset.js";
import {
  initComposer, setComposerContext, openComposer, closeComposer,
  isComposerOpen, composerPreview, toggleInput, draftFor,
} from "./compose.js";
import {
  initRemovePanel, setRemoveContext, openRemovePanel, closeRemovePanel,
  isRemoveOpen, removePreview, toggleTarget, openRemoveFor, addTargets,
} from "./remove.js";
import {
  initMulti, setMultiContext, showMulti, hideMulti, isMultiOpen, multiIds,
  buildMulti, focusMultiZone, deleteMulti, storageMulti,
} from "./multi.js";
import {
  initStoragePanel, setStorageContext, openStorageFor, closeStoragePanel,
  isStorageOpen, toggleStorageTarget, addStorageTargets,
} from "./storage.js";
import {
  initZonePanel, setZoneContext, openZonePanel, closeZonePanel, isZonePanelOpen, openedZones,
} from "./zone.js";
import {
  initDiff, setDiffContext, compareWith, clearDiff, isDiffOn, diffStates, diffAgainst,
  isDiffPanelOpen, openDiffPanel, closeDiffPanel,
} from "./diff.js";
import {
  initChanges, setChangesContext, loadChanges, clearChanges, isChangesOn, changeStates,
  isChangesPanelOpen, openChangesPanel, closeChangesPanel,
} from "./changes.js";
import {
  initTiming, setTimingContext, loadTiming, clearTiming, isTimingOn,
  isTimingPanelOpen, openTimingPanel, closeTimingPanel,
  heatLevels, zoneHeat,
} from "./timing.js";
import {
  initPalette, openPalette, closePalette, isPaletteOpen, togglePalette, refreshPalette,
  match as matchText,
} from "./palette.js";
import { openShortcuts, toggleShortcuts, isShortcutsOpen } from "./shortcuts.js";
import {
  initScenarios, setScenariosContext, openScenariosPanel, closeScenariosPanel,
  isScenariosPanelOpen, clearCoverage, isCoveragePainted, loadScenarios, scenariosLoaded,
  openScenarioMap,
} from "./scenarios.js";
import {
  initScenario, setScenarioContext, openScenarioId, closeScenario, isScenarioOpen,
} from "./scenario.js";
import { initSlot, slotWidth } from "./slot.js";
import {
  initConsole, setConsoleContext, consoleInset, toggleConsole, isConsoleOpen, isConsoleResultOpen, closeConsoleResult, queryTable,
} from "./sqlconsole.js";
import { initLoading, startLoading, trackLoading } from "./loading.js";
import { initStale, watchStale } from "./stale.js";
import { initPlaces, arrive, placeOf } from "./places.js";
import {
  initVariables, setVariablesContext, openVariablesPanel, closeVariablesPanel,
  dismissVariablesPanel, isVariablesOpen,
} from "./variables.js";
import { closeOnOutside, closeOnCanvas } from "./dismiss.js";
import { defineLayers, closeTopLayer } from "./layers.js";

const $ = (id) => document.getElementById(id);

const el = {
  instance: $("instance"),
  projectLabel: $("project-label"),
  searchBtn: $("search-btn"),
  searchKbd: $("search-kbd"),
  stats: $("stats"),
  fit: $("fit"),
  more: $("more-btn"),
  refresh: $("refresh"),
  theme: $("theme-btn"),
  lens: $("lens"),
  viewPill: $("view-pill"),
  viewPillText: $("view-pill-text"),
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
  inspRun: $("insp-run"),
  inspSettings: $("insp-settings"),
  inspDelete: $("insp-delete"),
  compare: $("compare-btn"),
  timingBtn: $("timing-btn"),
  changesBtn: $("changes-btn"),
  zoneBox: $("zone-box"),
  inputsBox: $("inputs-box"),
  inputsList: $("inputs-list"),
  inputsAdd: $("inputs-add"),
  inputsDatasets: $("inputs-datasets"),
  inputsNote: $("inputs-note"),
  zoneSelect: $("zone-select"),
  zoneNewRow: $("zone-new-row"),
  zoneNew: $("zone-new"),
  zoneCreate: $("zone-create"),
  zoneEdit: $("zone-edit"),
  zoneNote: $("zone-note"),
  columns: $("insp-columns"),
  colCount: $("insp-col-count"),
  colList: $("insp-col-list"),
  trailPill: $("trail-pill"),
  trailPillText: $("trail-pill-text"),
  trailCard: $("trail-card"),
  trailPanel: $("trail-panel"),
  trailTitle: $("trail-title"),
  trailSummary: $("trail-summary"),
  trailBody: $("trail-body"),
  inspClose: $("insp-close"),
  build: $("build"),
  buildNote: $("build-note"),
  jobsPill: $("jobs-pill"),
  jobsPillText: $("jobs-pill-text"),
  jobsSpinner: $("jobs-spinner"),
  jobsPanel: $("jobs-panel"),
  jobsList: $("jobs-list"),
  jobsClear: $("jobs-clear"),
  menu: $("menu"),
  jobPanel: $("job-panel"),
  jobTitle: $("job-title"),
  jobFields: $("job-fields"),
  jobBarFill: $("job-bar-fill"),
  jobActs: $("job-acts"),
  jobActsCount: $("job-acts-count"),
  jobFailure: $("job-failure"),
  jobFailureStep: $("job-failure-step"),
  jobFailureMsg: $("job-failure-msg"),
  jobFailureSrc: $("job-failure-src"),
  jobFailureLog: $("job-failure-log"),
  jobOpen: $("job-open"),
  jobIsolate: $("job-isolate"),
  jobClose: $("job-close"),
  jobRetry: $("job-retry"),
  legend: $("legend"),
  isolate: $("isolate-pill"),
  zoomIn: $("zoom-in"),
  zoomOut: $("zoom-out"),
  zoomLevel: $("zoom-level"),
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

  // What the palette lit on the flow and left there, or null: a text filter
  // as {query, kind, count}, and a column as {column, count} — the datasets
  // holding a column of that name. Kept so the pill can say what is lit and
  // the inspector can mark which column answered.
  filter: null,
  columnSearch: null,

  // The project's column index, as {byDataset, datasets, ...}, loaded on first
  // use and kept for the project it was loaded for. null until then.
  columns: null,
  columnsFor: null,

  // The objects currently shown on their own, or null. Isolating replaces the
  // flow on screen with a layout of just these, so it has to be remembered in
  // order to be undone.
  isolated: null,

  // The build whose DAG is currently the flow on screen, by id, or null. Set
  // alongside isolated, and what tells the poll to redraw the marks.
  jobView: null,

  // The build whose detail is open on the left, by id, or null.
  openJob: null,

  // Every build started from this window, newest first. Not one: a build takes
  // minutes, and the whole point of starting one is to carry on doing something
  // else while it runs.
  jobs: [],

  // The column lineage on screen, as {dataset, column}, or null.
  columnLineage: null,

  // Le scénario dont la couverture est allumée sur le flow, ou null. Il partage
  // le canal des correspondances avec le lineage et les filtres, donc la
  // pastille a besoin de savoir lequel le possède.
  scenarioLit: null,

  // Pourquoi les scénarios n'ont pas pu être lus, ou null. La palette les
  // demande à chaque frappe tant qu'elle ne les a pas : sans mémoire de
  // l'échec, un endpoint en erreur serait réinterrogé à chaque lettre.
  scenariosError: null,

  // What the inspector shows beyond the flow — each dataset's metrics, each
  // object's line in the build history — for the whole project, read once
  // right after the flow: a Map by flow id, or null while it is being read.
  // detailsError is why it could not be, said in the panel rather than left
  // as lines that never come.
  details: null,
  detailsError: null,
  // detailsOne holds the objects asked for one by one while that reading is
  // still under way: a click answers in one round trip instead of waiting
  // for the thousandth dataset. By flow id: undefined while asked, an empty
  // object when there is nothing to say about it.
  detailsOne: new Map(),

  // The last code search, as {q, res, loading, error}, or null. Kept because
  // the palette asks its source again on every keystroke and the answer to
  // this one comes from the server: without somewhere to land, an arriving
  // result would have nowhere to be shown.
  codeSearch: null,

  // The critical path currently lit, as a list of refs, or null. It is lit with
  // the same mechanism as a lineage — it is the same kind of answer — so it has
  // to be cleared alongside one.
  critical: null,

  // Nodes by id. The flow arrives as a list and three different questions here
  // need to resolve an id to its kind.
  nodeById: new Map(),
  // Tracks the newest request so a slow response for a project the user has
  // already navigated away from cannot overwrite the current view.
  requestSeq: 0,
};

const view = new FlowView(el.canvas);
// A click on the canvas reshapes the right-hand panel: see motion.js.
view.transition = morph;
// A lane's name sets its width, which the server computes: see layout/lanes.go.
view.onLaneRenamed = () => loadFlow(state.project);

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
let serverGone = false;
function toast(message, isError = false) {
  // Once the server has stopped, every later failure is that one again, and
  // its notice is the only thing left worth reading: it is never replaced.
  if (serverGone) return;
  el.toast.textContent = message;
  el.toast.className = "toast" + (isError ? " error" : "");
  el.toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.toast.hidden = true; }, 3600);
}

holdSession(() => {
  toast("Le serveur local s'est arrêté : relancez dku pour continuer.", true);
  clearTimeout(toastTimer);
  serverGone = true;
});

// ---- boot ----

// boot takes the project to open, if one was named on the command line. It is
// a parameter rather than global state because boot() is also what runs after a
// settings change that invalidated the current instance, and that rerun should
// land on the landing page rather than reopening a project the user has moved on
// from.
async function boot({ project = "", object = "", instance = "" } = {}) {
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

    state.defaultInstance = data.default;
    // An address names the instance it was made on: coming back to a project
    // on the default one, when it was on the other, would be a different flow.
    const usable = state.instances.find((i) => i.name === instance && i.hasKey)
      || state.instances.find((i) => i.name === data.default && i.hasKey)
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
    // Set here and not only in loadFlow: the instance view can be opened from
    // the landing page, before any project has been — or after one failed to,
    // and every panel it can open writes somewhere.
    setPanelContexts(null);

    const listing = loadProjects();
    // A key already spelled the way DSS spells them is opened alongside the
    // listing rather than after it: the listing is a round trip to the
    // instance that the flow does not need. Its failing then costs the landing
    // page and the palette, not a flow that has opened.
    if (project && project === project.toUpperCase()) {
      listing.catch((err) => toast(`Liste des projets illisible : ${err.message}`, true));
      await openProjectFlow(project, object);
      return;
    }
    await listing;
    if (project) {
      // Match the project list case-insensitively: DSS keys are uppercase, and
      // `dku flow myproj` should open the flow rather than 404 on a shift key.
      const match = state.projects.find((p) => p.projectKey.toLowerCase() === project.toLowerCase());
      // An unmatched key is still opened, so the failure names the project the
      // user asked for instead of silently dropping it.
      await openProjectFlow(match ? match.projectKey : project, object);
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

// setPanelContexts tells every panel which instance and project it is looking
// at.
//
// One function because the instance half of that pair is what a panel *writes*
// to, and a panel left holding a stale one saves a recipe to the wrong DSS.
// This used to be six calls inside loadFlow, which was safe only as long as a
// flow could not reach the screen any other way — and the instance view does.
function setPanelContexts(projectKey) {
  const ctx = { instance: state.instance, project: projectKey };
  // L'échec appartenait au projet qu'on quitte : on repart d'un flow lu, donc
  // d'une instance qui répond.
  state.scenariosError = null;
  // And what the inspector had read belonged to the flow being left.
  state.details = null;
  state.detailsError = null;
  state.detailsOne = new Map();
  setEditorContext(ctx);
  setConsoleContext(ctx);
  setDatasetContext(ctx);
  setVariablesContext(ctx);
  setComposerContext(ctx);
  setRemoveContext(ctx);
  setMultiContext(ctx);
  setStorageContext(ctx);
  setZoneContext(ctx);
  setDiffContext(ctx);
  setTimingContext(ctx);
  setChangesContext(ctx);
  setScenariosContext(ctx);
  setScenarioContext({ ...ctx, dssURL: () => instanceURL() });
}

// instanceURL is the base of the instance currently selected, for the deep
// links panels build themselves.
function instanceURL() {
  const inst = state.instances.find((i) => i.name === state.instance);
  return inst ? inst.url.replace(/\/$/, "") : "#";
}

async function loadFlow(projectKey, { refresh = false } = {}) {
  const seq = ++state.requestSeq;
  // Refreshing is how you find out what changed — losing your place in the
  // process is the opposite of what it was for. It matters most right after a
  // build, which refreshes on your behalf: the object whose state you were
  // watching would otherwise be the one thing you can no longer see.
  const wasSelected = projectKey === state.project ? view.selected?.id : null;
  // And the selection of several, which is what a batch zone move reloads the
  // flow in the middle of: the next action is usually on the same set.
  const wasMulti = projectKey === state.project ? multiIds() : [];
  // A reload of the flow on screen — after a rename, a zone change, a build —
  // brings the view back to where it was rather than fitting the whole project
  // again: the object being worked on stays under the eye. Another project is
  // a new picture, and is fitted.
  const wasAt = projectKey === state.project && state.flow ? view.anchor() : null;
  // The storage panel outlives a reload of its own project — a partial write
  // reloads the flow and stays to say what did not go — and nothing else.
  if (projectKey !== state.project) closeStoragePanel();
  state.project = projectKey;
  // Loading a whole flow ends any view that was a cut of one — or, for the
  // instance view, a flow made of several.
  setPanelContexts(projectKey);
  state.isolated = null;
  state.jobView = null;
  view.setJobStates(null);
  // The window title already names the project, but a native window without a
  // visible title bar — or several windows side by side — makes it unreadable:
  // the label in the bar answers "which project is this" where the eye already is.
  document.title = `${projectKey} — Dataiku`;
  el.projectLabel.textContent = projectKey;
  el.projectLabel.title = projectKey;
  el.projectLabel.hidden = false;
  showOverlay(`Chargement de ${projectKey}…`, "", { spinner: true });

  try {
    // Les polices d'abord : la largeur des cartes est calculée à partir de la
    // largeur des noms, et mesurer avec la police de repli demanderait au
    // serveur des cartes dimensionnées pour une police qui ne sera pas affichée.
    // C'est une attente, une seule fois, et elle est déjà finie au second flow.
    await canvasFonts();
    const flow = await api("/api/flow", {
      instance: state.instance,
      project: projectKey,
      refresh: refresh ? "1" : "",
      // La largeur des noms dans la police que cette fenêtre a vraiment : c'est
      // avec ça que le serveur donne à une carte la taille de son nom.
      em: String(measureEm()),
    });
    // A superseded response is discarded rather than rendered.
    if (seq !== state.requestSeq) return;

    state.flow = flow;
    arrive({ instance: state.instance, project: projectKey });
    // Est-ce que cette instance rend l'état de build ? C'est un fait sur le
    // flow entier et pas sur un objet : ou bien DSS le renvoie, ou bien il ne
    // le renvoie pour personne. Calculé ici une fois plutôt qu'à chaque
    // sélection, et lu par l'inspecteur pour dire l'absence au lieu de la taire.
    state.flowHasStates = (flow.nodes || []).some((n) => n.state);
    state.adj = buildAdjacency(flow);
    state.nodeById = new Map((flow.nodes || []).map((n) => [n.id, n]));
    startLoading(state.instance, projectKey);
    watchStale(state.instance, projectKey);
    loadDetails(projectKey, seq);
    preloadScenarios(seq);
    preloadColumns(projectKey, seq);
    state.columnLineage = null;
    renderPill();
    // A comparison is an answer about one project on one pair of instances, and
    // it stops being true the moment any of the three changes. The durations are
    // about one project's history, and go the same way.
    clearDiff();
    clearTiming();
    clearChanges();
    closeRemovePanel();
    // A composition belongs to the project it was started in: its inputs are
    // that project's datasets, and carrying them into another one would offer to
    // create a recipe reading objects that are not there.
    closeComposer();
    state.lineage = null;
    if (state.columnsFor !== columnsKey(projectKey)) {
      state.columns = null;
      state.columnsFor = null;
    }
    // The same project again: its cards travel to their new places rather
    // than the picture being swapped (see FlowView.setData).
    view.setData(flow, { frame: !wasAt, morph: !!wasAt });
    if (wasAt) view.restoreAnchor(wasAt);
    renderStats(flow.stats);
    renderLegend();
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeInspector();
    // Recorded on success only, so a project that failed to open never becomes a
    // suggestion on the landing page.
    home.remember(projectKey);

    if (!flow.nodes.length) {
      showOverlay("Flow vide", `${projectKey} ne contient aucun objet.`);
    } else {
      hideOverlay();
    }
    state.filter = null;
    state.columnSearch = null;
    view.setMatches(null);
    if (wasSelected && state.nodeById.has(wasSelected)) view.select(wasSelected);
    const kept = wasMulti.filter((id) => state.nodeById.has(id));
    if (kept.length > 1) setSelection(kept);
  } catch (err) {
    if (seq !== state.requestSeq) return;
    showOverlay("Chargement impossible", err.message, { hint: err.hint, error: true });
  }
}

function renderStats(s) {
  if (!s) { el.stats.textContent = ""; return; }
  // Marked by how much each one is worth keeping when the bar runs out of room:
  // the counts that matter are how much there is and how it is wired, and the
  // rest goes first. The CSS does the dropping, by width.
  const parts = [
    `<span class="stat"><b>${s.nodeCount}</b> objets</span>`,
    `<span class="stat"><b>${s.edgeCount}</b> liens</span>`,
    `<span class="stat stat-minor"><b>${s.layerCount}</b> niveaux</span>`,
  ];
  if (s.zoneCount) parts.push(`<span class="stat stat-minor"><b>${s.zoneCount}</b> zones</span>`);
  // Surfacing the timing is not vanity: it is the claim this tool makes, and
  // showing it lets the user see when DSS itself is the slow part. One figure
  // in the bar — the wait — and its two halves on hover: « 4 ms API · 0 ms
  // layout » written out in full was the widest thing up there, and read as a
  // debug line.
  const timing = s.cached
    ? `<span class="stat stat-timing cached">cache</span>`
    : `<span class="stat stat-timing" title="Lecture DSS ${s.fetchMs} ms · mise en page ${s.layoutMs} ms">${s.fetchMs + s.layoutMs} ms</span>`;
  // No separators written here: the dot is drawn by the CSS between two counts
  // that are both showing, so a count the bar had to drop does not leave its
  // dot behind.
  el.stats.innerHTML = parts.join("") + timing;
}

// ---- columns ----
//
// The column index comes from the dataset listing the flow already reads, and
// the server keeps it while answering the flow. It is asked for right after the
// flow rather than inside it — it weighs as much as the flow, and the flow is
// what has to draw first — so that a dataset's columns are in the inspector at
// the first click instead of arriving after it.

function columnsKey(projectKey) {
  return state.instance + "/" + projectKey;
}

// The one reading in flight, shared: the preload, the inspector and the
// palette may all ask within the same second.
let columnsReading = null;

// The index is asked for by project rather than assumed to be the window's: in
// the instance view the dataset under the cursor belongs to whichever project
// owns it, and reading the current project's schemas for it would answer about
// a different table that happens to share a name.
async function ensureColumns(projectKey = state.project, { reload = false } = {}) {
  if (!projectKey) return null;
  const key = columnsKey(projectKey);
  if (!reload && state.columns && state.columnsFor === key) return state.columns;
  if (columnsReading?.key === key) return columnsReading.promise;

  const promise = api("/api/columns", { instance: state.instance, project: projectKey })
    .then((data) => {
      const byDataset = new Map();
      for (const d of data.datasets || []) byDataset.set(d.name, d.columns || []);
      state.columns = { ...data, byDataset };
      state.columnsFor = key;
      return state.columns;
    })
    .finally(() => {
      if (columnsReading?.promise === promise) columnsReading = null;
    });
  columnsReading = { key, promise };
  return promise;
}

// preloadColumns takes the index the flow load just made, on every load: a
// flow re-read after a save or a creation comes with a fresh index, and the one
// the page holds would otherwise outlive it. The old one stays on screen until
// the new one lands. A failure is left to whoever asks next, who reads again
// and says so where it is asked.
function preloadColumns(projectKey, seq) {
  ensureColumns(projectKey, { reload: true }).then(() => {
    if (seq !== state.requestSeq) return;
    if (view.selected && !el.inspector.hidden) renderColumnList(view.selected);
    refreshPalette();
  }, () => {});
}

// ---- searching the code ----
//
// The palette finds an object by its name. This finds it by what is written
// inside it — the table nobody has finished migrating off, the filter on a
// status code, the join everyone copy-pasted — across every project of the
// instance at once, which is a question DSS cannot be asked at all.
//
// The server holds the index and does the matching; here there is only the
// asking. The first query on an instance starts the index and comes back with
// part of it, so the notice says how far it has got and the query is asked
// again as it fills.

// MAX_CODE_POLLS bounds the re-asking. An index that stops growing — because
// the instance went away, or because the fill was cancelled — would otherwise
// be asked every 1.2 s for as long as the window is open, and the answer would
// never change.
const MAX_CODE_POLLS = 60;

function runCodeSearch(q, polls = 0) {
  if (state.codeSearch && state.codeSearch.q === q) return;
  state.codeSearch = { q, loading: true, res: null, error: null };
  api("/api/search/code", { instance: state.instance, q })
    .then((res) => {
      // A slower answer to an older query must not replace a newer one.
      if (!state.codeSearch || state.codeSearch.q !== q) return;
      state.codeSearch = { q, loading: false, res, error: null };
      refreshPalette();
      // While the index is still filling, the same query is worth asking again:
      // the answer grows. Once it is whole — or once nobody is looking, or once
      // the ceiling is reached — asking again would only repeat it.
      //
      // Not conditioned on read < total: a freshly installed index reports
      // 0 of 0 until the fill has been told what to read, and treating that as
      // "finished growing" stops the polling before it ever starts.
      if (res.progress.done || polls >= MAX_CODE_POLLS) return;
      setTimeout(() => {
        if (!isPaletteOpen()) return;
        if (state.codeSearch && state.codeSearch.q === q) {
          state.codeSearch = null;
          runCodeSearch(q, polls + 1);
        }
      }, 1200);
    })
    .catch((err) => {
      if (!state.codeSearch || state.codeSearch.q !== q) return;
      state.codeSearch = { q, loading: false, res: null, error: err.message };
      refreshPalette();
    });
}

// codeNotice is what the palette shows instead of rows: while the index is
// being built, and while it is incomplete, in both cases naming the number
// rather than a spinner — "sur 412 recipes lues" is the difference between an
// empty answer and an empty answer you can trust.
function codeNotice(cs) {
  if (cs.error) return cs.error;
  if (cs.loading) return "Lecture du code de l'instance…";
  const p = cs.res.progress;
  if (p.done) return null;
  // Total not yet known: the index exists but has not been told what to read.
  if (p.total === 0) return "Lecture du code de l'instance…";
  if (p.read >= p.total) return null;
  return `Indexation en cours : ${p.read} recipes sur ${p.total} lues…`;
}

// revealRef opens whatever a code hit points at, from wherever the window is:
// the object may be in the flow on screen, in the instance view under its long
// name, or in a project that is not loaded at all.
function revealRef(ref, project, name) {
  for (const id of [ref, state.project === project ? name : null]) {
    if (id && state.nodeById.has(id)) {
      view.select(id);
      view.centerOn(id);
      return Promise.resolve(state.nodeById.get(id));
    }
  }
  // Not in the flow on screen: it lives in a project this window is not
  // showing, so the window goes there.
  return openProjectFlow(project, name);
}

// datasetsWithColumn is what the column search lights: the graph can only say
// which *dataset* answered, which is why the inspector marks the column that
// did.
function datasetsWithColumn(column) {
  const want = column.toLowerCase();
  const hits = new Set();
  for (const [dataset, columns] of state.columns?.byDataset || []) {
    if (columns.some((c) => (c.name || "").toLowerCase() === want)) hits.add(dataset);
  }
  return hits;
}

// lightCodeHits puts the search's answer on the flow. The hits are named the
// instance's way, PROJECTKEY.name, and a project's own flow names its objects
// without the prefix — so both spellings are tried, and whichever the flow on
// screen uses is the one that lights.
function lightCodeHits(res) {
  const hits = new Set();
  for (const hit of res.hits || []) {
    if (state.nodeById.has(hit.ref)) hits.add(hit.ref);
    else if (state.project === hit.project && state.nodeById.has(hit.name)) hits.add(hit.name);
  }
  state.lineage = null;
  state.columnLineage = null;
  state.critical = null;
  state.columnSearch = null;
  state.scenarioLit = null;
  state.filter = { query: res.query, kind: "code", count: hits.size };
  view.setMatches(hits);
  view.zoomToMatches();
  renderPill();
  if (hits.size < res.matched) {
    // The gap is the point: the rest are in projects this flow does not hold,
    // and a count that quietly shrank would read as fewer matches rather than
    // as a narrower picture.
    toast(`${hits.size} allumées ici sur ${res.matched} dans l'instance — la vue instance les montre toutes.`);
  }
}

// showColumnSearch lights every dataset holding the column and frames them —
// the answer the palette gives to `:montant`.
function showColumnSearch(column) {
  const hits = datasetsWithColumn(column);
  state.lineage = null;
  state.columnLineage = null;
  state.critical = null;
  state.filter = null;
  state.scenarioLit = null;
  state.columnSearch = { column, count: hits.size };
  view.setMatches(hits);
  view.zoomToMatches();
  renderColumnList(view.selected);
  renderPill();
}

// filterNodes is the text filter of the flow: every object whose name, id or
// subtype the palette would list for the query, narrowed to one kind when the
// palette was. The same matcher as the list, typos included, so what lights
// is what was on screen a moment ago — minus the scattered-letters tier, which
// ranks fine in a list and lights half the flow as a set.
function filterNodes(q, kind) {
  const hits = new Set();
  if (!q) return hits;
  for (const n of state.flow?.nodes || []) {
    if (kind && n.kind !== kind) continue;
    for (const text of [n.name, n.id, n.subType || ""]) {
      const m = matchText(text, q);
      if (m.score > 0 && m.tier !== "scattered") { hits.add(n.id); break; }
    }
  }
  return hits;
}

// showFilter leaves the palette's query on the flow: what matched stays lit and
// framed after the palette has closed, which is what makes a search over a
// hundred `sinistres_*` objects navigation rather than a list.
function showFilter(q, kind) {
  const hits = filterNodes(q, kind);
  state.lineage = null;
  state.columnLineage = null;
  state.critical = null;
  state.columnSearch = null;
  state.filter = { query: q, kind, count: hits.size };
  view.setMatches(hits);
  view.zoomToMatches();
  renderColumnList(view.selected);
  renderPill();
}

// renderColumnList fills the inspector's column list for a dataset, waiting for
// the index if it has not landed yet. The node is captured so that a selection
// that changed while the request was in flight does not get someone else's
// columns.
async function renderColumnList(node) {
  if (!node || node.kind !== "dataset" || node.foreign) {
    el.columns.hidden = true;
    return;
  }
  const address = addressOf(node, state.project);
  if (!state.columns || state.columnsFor !== columnsKey(address.project)) {
    try {
      // No project to ask — and therefore no index — reads the same as a
      // failed read here: no list, and the rest of the inspector unaffected.
      if (!(await ensureColumns(address.project))) {
        el.columns.hidden = true;
        return;
      }
    } catch {
      // No index, no list. The rest of the inspector is still worth showing.
      el.columns.hidden = true;
      return;
    }
    if (view.selected?.id !== node.id) return;
  }

  // The index is keyed by the name the project knows, which is the bare one.
  const columns = state.columns.byDataset.get(address.name) || [];
  el.columns.hidden = false;
  el.colCount.textContent = String(columns.length);

  const q = state.columnSearch ? state.columnSearch.column.toLowerCase() : "";
  const followed = state.columnLineage && state.columnLineage.dataset === node.id
    ? state.columnLineage.column
    : null;
  el.colList.innerHTML = columns.length
    ? columns
        .map((c) => {
          const name = c.name || "";
          const classes = [];
          if (q && name.toLowerCase() === q) classes.push("match");
          if (name === followed) classes.push("followed");
          return `<li class="${classes.join(" ")}" data-column="${escapeHTML(name)}"` +
            ` title="Suivre ${escapeHTML(name)} dans le flow">` +
            `<span class="col-name">${softBreak(name)}</span>` +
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

// ---- following a column ----
//
// This used to follow the column's *name*: a dataset was on the path if its
// schema carried a column so called. It said so out loud, and it stopped at
// every `client_id AS id` — which is the place someone opens a trail to
// understand.
//
// The server now reads the recipes along the way and answers with the real hops,
// the renames included. It is a request rather than a walk over what the page
// already has, because what the page has is the flow and not the code: the
// answer needs the queries, and only the handful the trail actually crosses.
async function showColumnLineage(datasetId, column, { keep = false } = {}) {
  const active = state.columnLineage;
  if (active && active.dataset === datasetId && active.column === column) {
    // Asking again for the column already followed is a toggle from the list.
    // From the code it asks for the trail to be read again — the recipe may
    // have been saved since — and not for it to be put out.
    if (!keep) {
      clearColumnLineage();
      return;
    }
  }
  state.lineage = null;
  state.critical = null;
  state.columnLineage = { dataset: datasetId, column, loading: true, steps: [], lost: [] };
  renderColumnList(view.selected);
  renderPill();

  try {
    const trail = await api("/api/column", {
      instance: state.instance,
      project: state.project,
      dataset: datasetId,
      column,
    });
    // A second column clicked while this was in flight wins.
    const now = state.columnLineage;
    if (!now || now.dataset !== datasetId || now.column !== column) return;

    state.columnLineage = {
      dataset: datasetId, column,
      steps: trail.steps || [],
      lost: trail.lost || [],
      objects: trail.objects || [datasetId],
    };
    view.setMatches(new Set(trail.objects || [datasetId]), { origins: [datasetId] });
    view.setTrail(trailNames(state.columnLineage), warmLinks(state.columnLineage));
    renderColumnList(view.selected);
    renderPill();
    // The dead ends do not fit on a card, and they are the half of the answer
    // that has to be read rather than glanced at. They go where the other
    // read-me lists go: under the pill that says a trail is on.
    renderTrailPanel();
    // Framing the result is the difference between lighting a path and showing
    // it: a column's trail crosses zones, and what it lit is usually off screen.
    view.zoomToMatches();
    // An editor open on one of the recipes crossed marks where it writes it.
    if (isEditorOpen()) refreshTrail();
  } catch (err) {
    clearColumnLineage();
    toast(err.message, true);
  }
}

// trailSitesFor is what the editor draws of the followed column in a recipe:
// every place its code writes the column on the way, once each, with the hops
// that went through it.
function trailSitesFor(recipeId) {
  const trail = state.columnLineage;
  if (!trail || trail.loading) return null;
  const sites = new Map();
  for (const s of trail.steps || []) {
    if (s.recipe !== recipeId || !s.site) continue;
    const key = s.site.from + "-" + s.site.to;
    if (!sites.has(key)) sites.set(key, { site: s.site, hops: [] });
    sites.get(key).hops.push(s);
  }
  if (!sites.size) return null;
  return {
    column: trail.column,
    sites: [...sites.values()].sort((a, b) => a.site.from - b.site.from),
  };
}

// followFromEditor follows the output column the caret is in. Which dataset
// that is: the one the recipe writes, or — for a recipe with several outputs —
// the one whose schema has the column.
function followFromEditor({ node, column }) {
  const outputs = (state.adj.down.get(node) || []).filter((id) => state.nodeById.get(id)?.kind === "dataset");
  const has = (id) => (state.columns?.byDataset.get(id) || []).some((c) => (c.name || "").toLowerCase() === column.toLowerCase());
  const target = outputs.find(has) || (outputs.length === 1 ? outputs[0] : null);
  if (!target) {
    toast(`« ${column} » n'est pas dans le schéma de la sortie de cette recipe : enregistrez, puis mettez le schéma à jour.`, true);
    return;
  }
  showColumnLineage(target, column, { keep: true });
}

// trailNames is what the flow paints: for each object the column crosses, the
// name it has there.
//
// On the cards rather than in a list beside them, and that is the whole point of
// the change: a trail is a path through the graph, the renames happen *at* the
// hops, and the inspector's column list is a column list — three hundred pixels
// wide, about the dataset in front of you, and the wrong place to read a route
// across a project.
function trailNames(trail) {
  const out = new Map();
  // A set per object, not a name: one dataset can be on the trail under several
  // names at once — a query reading both its date and its amount puts two of its
  // columns on the same path — and showing whichever arrived last would be
  // showing one of two true answers with no way to tell.
  const at = (ref) => {
    let entry = out.get(ref);
    if (!entry) {
      entry = { names: new Set(), kinds: new Set(), derived: false, lost: false, hops: [], reasons: [] };
      out.set(ref, entry);
    }
    return entry;
  };

  at(trail.dataset).names.add(trail.column);
  for (const s of trail.steps || []) {
    at(s.fromDataset).names.add(s.fromColumn);
    const to = at(s.toDataset);
    to.names.add(s.toColumn);
    // The mark travels with the column it was computed into.
    to.derived = to.derived || !!s.derived;
    if (s.kind) to.kinds.add(s.kind);
    // And the hop itself is kept, because it is what the card shows: which
    // recipe wrote this column here, out of what, and with what expression.
    to.hops.push(s);
    const via = at(s.recipe);
    via.hops.push(s);
    via.names.add(s.toColumn);
    if (s.kind) via.kinds.add(s.kind);
  }
  for (const l of trail.lost || []) {
    const stop = at(l.dataset);
    stop.names.add(l.column);
    stop.reasons.push(l.reason);
    // A column born here — a literal, a COUNT(*) — is where the trail ends for
    // a good reason, and nothing was missed: it is not marked as a reading that
    // stopped.
    if (l.origin) {
      stop.born = true;
      stop.derived = true;
    } else {
      stop.lost = true;
    }
  }

  for (const entry of out.values()) {
    entry.name = [...entry.names].join(", ");
  }
  return out;
}

// What to say of a column, by how it was computed. The recipe's own wording is a
// verb ("l'agrège") because the verdict is about what it did; the dataset's is
// a participle ("agrégé") because it is about what the column is.
const KIND_WORDS = {
  agg: ["agrégé", "l'agrège"],
  window: ["calculé sur une fenêtre", "la calcule sur une fenêtre"],
  case: ["conditionnel", "la calcule selon une condition"],
  cast: ["converti", "la convertit"],
  func: ["calculé", "la calcule"],
  expr: ["calculé", "la calcule"],
};

// warmLinks are the links of the flow where the followed column is computed:
// from the recipe to the dataset that gets the computed column. The one before
// it, from the input, is the column being read, not made.
function warmLinks(trail) {
  const out = new Set();
  for (const s of trail.steps || []) {
    if (s.derived) out.add(s.recipe + "\u0000" + s.toDataset);
  }
  return out;
}

function clearColumnLineage() {
  if (!state.columnLineage) return;
  state.columnLineage = null;
  view.setMatches(null);
  view.setTrail(null);
  el.trailCard.hidden = true;
  renderColumnList(view.selected);
  renderTrailPanel();
  renderPill();
  if (isEditorOpen()) refreshTrail();
}

// ---- the card that explains one hop ----
//
// The names on the cards say *what* the column is called at each step. They
// cannot say *how* it got there — the expression is a line of SQL, and a line of
// SQL does not go under a card ninety pixels wide.
//
// So it is a hover card. The detail is there for whoever wants it, one object at
// a time, and the flow stays a flow: the alternative was either a permanently
// open panel repeating what the cards already say, or cards carrying expressions
// nobody asked for.
function showTrailCard(node) {
  const trail = state.columnLineage;
  const here = trail && !trail.loading && view.trail ? view.trail.get(node?.id) : null;
  if (!here) {
    el.trailCard.hidden = true;
    return;
  }

  // A recipe is not a column, so the verdict is not about it: it *computes* or it
  // *copies*. Saying "recopié" of a recipe — which is what a shared word did —
  // reads as a claim about the recipe rather than about what it did.
  const isRecipe = node.kind === "recipe";
  const derived = here.derived || here.hops.some((h) => h.derived);
  const kind = here.lost ? "warn" : derived ? "derived" : "copied";
  // One kind of computation names the card; several are just "computed", since
  // a card that says "agrégé" over a column that was only recopied is wrong.
  const kindWord = KIND_WORDS[here.kinds?.size === 1 ? [...here.kinds][0] : "func"] || KIND_WORDS.func;
  const word = here.lost
    ? "lecture interrompue"
    : here.born
    ? "née ici"
    : isRecipe
    ? derived ? kindWord[1] : "la recopie"
    : derived ? kindWord[0] : "recopié";

  const parts = [
    `<div class="tc-head">
       <span class="tc-name">${escapeHTML([...here.names].join(", "))}</span>
       <span class="tc-kind tc-${kind}">${escapeHTML(word)}</span>
     </div>`,
  ];

  // Grouped by the expression that produced the column, not by source. One
  // output column has one expression and may read several columns through it —
  // printing it once per source said the same line three times and made a join
  // look like three different computations.
  const blocks = new Map();
  for (const hop of here.hops) {
    // The note joins the key: a hop read through a star and one read from a
    // named column are two different accounts of the same output column, and
    // merging them would print one of the two explanations over both.
    const key = hop.recipe + "|" + (hop.expr || "") + "|" + (hop.inner || "") + "|" + hop.toColumn + "|" + (hop.note || "");
    let block = blocks.get(key);
    if (!block) {
      block = { recipe: hop.recipe, expr: hop.expr, inner: hop.inner, to: hop.toColumn, note: hop.note, site: hop.site, from: [] };
      blocks.set(key, block);
    }
    const label = hop.fromDataset + "." + hop.fromColumn;
    if (!block.from.includes(label)) block.from.push(label);
  }
  for (const block of blocks.values()) {
    // The code as it is written, with the columns it reads marked, when the
    // server could say where it is; the expression alone otherwise.
    const code = block.site && block.expr
      ? `<pre class="tc-expr"><code>${siteHTML(block.site, highlightSQL)}</code></pre>`
      : block.expr ? `<pre class="tc-expr"><code>${highlightSQL(block.expr)}</code></pre>` : "";
    parts.push(`<div class="tc-hop">
      <div class="tc-from"><span class="tc-via">via ${escapeHTML(block.recipe)}</span>${block.site ? ` <span class="tc-line">· ligne ${block.site.line}</span>` : ""}</div>
      ${code}
      ${block.inner ? `<div class="tc-note">calculé plus bas dans la requête :</div><pre class="tc-expr"><code>${highlightSQL(block.inner)}</code></pre>` : ""}
      <div class="tc-from">${block.from.map((f) => {
        const at = f.lastIndexOf(".");
        return `${escapeHTML(f.slice(0, at))}.<b>${escapeHTML(f.slice(at + 1))}</b>`;
      }).join(" · ")}</div>
      ${block.note ? `<div class="tc-note">${escapeHTML(block.note)}</div>` : ""}
    </div>`);
  }
  if (isRecipe && view.selected?.id === node.id && here.hops.some((h) => h.site)) {
    parts.push(`<div class="tc-hint">E · ouvre le code sur ces lignes</div>`);
  }
  if (!here.hops.length && !here.lost) {
    parts.push(`<div class="tc-hop"><span class="tc-via">Colonne d'origine : rien en amont ne la produit.</span></div>`);
  }
  for (const reason of here.reasons) {
    parts.push(`<div class="tc-hop ${here.born ? "tc-note" : "tc-stop"}">${escapeHTML(reason)}</div>`);
  }

  el.trailCard.innerHTML = parts.join("");
  el.trailCard.hidden = false;

  // Beside the card it is about, pulled back inside the window — the same rule
  // the context menu follows, and for the same reason.
  const rect = view.screenRect(node);
  const box = el.trailCard.getBoundingClientRect();
  const canvas = el.canvas.getBoundingClientRect();
  let x = canvas.left + rect.x + rect.w + 12;
  if (x + box.width > window.innerWidth - 8) x = canvas.left + rect.x - box.width - 12;
  let y = canvas.top + rect.y - 6;
  y = Math.min(Math.max(8, y), window.innerHeight - box.height - 8);
  el.trailCard.style.left = `${Math.max(8, x)}px`;
  el.trailCard.style.top = `${y}px`;
}

// highlightSQL colours an expression with the editor's own highlighter, so a
// fragment of a recipe looks like the recipe it came from.
function highlightSQL(expr) {
  try {
    return highlightCode(expr, "sql_query");
  } catch {
    return escapeHTML(expr);
  }
}

// What a trail reaches, as the numbers the pill says and the paths the panel
// lists. Worked out from the flow's own adjacency, restricted to the objects the
// trail lit: a dataset is upstream of the followed one when it can be reached
// going up through lit objects only. depth is how many datasets away.
function trailReach(trail) {
  const lit = new Set(trail.objects || []);
  const reach = (side) => {
    const depth = new Map([[trail.dataset, 0]]);
    let queue = [trail.dataset];
    while (queue.length) {
      const next = [];
      for (const id of queue) {
        for (const to of state.adj[side].get(id) || []) {
          if (!lit.has(to) || depth.has(to)) continue;
          // A recipe is on the way and is no distance: the next dataset is one.
          const isData = state.nodeById.get(to)?.kind === "dataset";
          depth.set(to, depth.get(id) + (isData ? 1 : 0));
          next.push(to);
        }
      }
      queue = next;
    }
    return depth;
  };
  return { up: reach("up"), down: reach("down") };
}

const plural = (n, one, many) => `${n} ${n > 1 ? many : one}`;

// trailFacts is the summary of a trail: how far it goes either way, and in how
// many places the column is made rather than recopied.
function trailFacts(trail) {
  const reach = trailReach(trail);
  const datasets = (map) => [...map.keys()].filter((id) => id !== trail.dataset && state.nodeById.get(id)?.kind === "dataset").length;
  const computing = new Set();
  for (const s of trail.steps || []) if (s.derived) computing.add(s.recipe);
  return {
    reach,
    up: datasets(reach.up),
    down: datasets(reach.down),
    computing: computing.size,
    lost: (trail.lost || []).filter((l) => !l.origin),
    born: (trail.lost || []).filter((l) => l.origin),
  };
}

// The steps worth a line: the ones where the column changes name or is
// computed. A hop that recopies a column under its own name is on the flow and
// says nothing the flow does not, so it is counted and left out.
function trailChanges(trail, reach) {
  const seen = new Set();
  const rows = [];
  let same = 0;
  for (const s of trail.steps || []) {
    const key = [s.recipe, s.fromDataset, s.fromColumn, s.toDataset, s.toColumn].join("\u0000");
    if (seen.has(key)) continue;
    seen.add(key);
    if (!s.derived && s.fromColumn.toLowerCase() === s.toColumn.toLowerCase()) {
      same++;
      continue;
    }
    // Upstream hops are read from the farthest to the followed dataset, then the
    // downstream ones outwards: the order the column lived them in.
    const upstream = reach.up.has(s.toDataset);
    rows.push({ s, order: upstream ? -(reach.up.get(s.toDataset) ?? 0) - 1000 : reach.down.get(s.fromDataset) ?? 0 });
  }
  rows.sort((a, b) => a.order - b.order);
  return { rows: rows.map((r) => r.s), same };
}

// renderTrailPanel is the followed column read as a list: what it touches, the
// steps where it changes, where it is born, and where the reading stopped. The
// pill that opens it says so in a few words, amber when there is a dead end.
function renderTrailPanel() {
  const trail = state.columnLineage;
  const ready = trail && !trail.loading;
  el.trailPill.hidden = !ready;
  syncLens();
  if (!ready) {
    el.trailPanel.hidden = true;
    el.trailPill.setAttribute("aria-expanded", "false");
    return;
  }
  const facts = trailFacts(trail);
  const { rows, same } = trailChanges(trail, facts.reach);

  const bits = [];
  if (facts.up) bits.push(`${facts.up} en amont`);
  if (facts.down) bits.push(`${facts.down} en aval`);
  if (!bits.length) bits.push("aucun lien");
  if (facts.lost.length) bits.push(plural(facts.lost.length, "impasse", "impasses"));
  el.trailPillText.textContent = bits.join(" · ");
  el.trailPill.classList.toggle("lens-warn", facts.lost.length > 0);
  el.trailPill.title = "Ce que la colonne touche, où elle change, où la lecture s'arrête";

  el.trailTitle.textContent = trail.column;
  el.trailSummary.textContent =
    `${plural(facts.up, "dataset en amont", "datasets en amont")}, ${plural(facts.down, "en aval", "en aval")}` +
    (facts.computing ? ` · calculée dans ${plural(facts.computing, "recipe", "recipes")}` : " · jamais calculée, seulement recopiée");

  const sections = [];
  if (rows.length) {
    const shown = rows.slice(0, 40);
    sections.push(`<h4 class="trail-sec">Là où elle change</h4><ul class="diff-list">${shown.map((s) => {
      const word = s.derived ? (KIND_WORDS[s.kind] || KIND_WORDS.func)[0] : "renommé";
      return `<li class="trail-hop${s.derived ? " is-derived" : ""}" data-ref="${escapeHTML(s.recipe)}" tabindex="0">
        <span class="trail-col">${escapeHTML(s.fromDataset)}.<b>${escapeHTML(s.fromColumn)}</b></span>
        <span class="trail-col">→ ${escapeHTML(s.toDataset)}.<b>${escapeHTML(s.toColumn)}</b></span>
        <span class="trail-why">${escapeHTML(word)} · via ${escapeHTML(s.recipe)}${s.expr ? " · " + escapeHTML(s.expr) : ""}</span>
      </li>`;
    }).join("")}</ul>` +
      (rows.length > shown.length ? `<p class="trail-more">… et ${rows.length - shown.length} autres</p>` : ""));
  }
  if (same) {
    sections.push(`<p class="trail-more">${plural(same, "étape recopie", "étapes recopient")} la colonne sous son nom, sans la changer.</p>`);
  }
  if (facts.born.length) {
    sections.push(`<h4 class="trail-sec">Là où elle naît</h4><ul class="diff-list">${facts.born.map((l) => `
      <li class="trail-hop" data-ref="${escapeHTML(l.recipe || l.dataset)}" tabindex="0">
        <span class="trail-col">${escapeHTML(l.dataset)}.<b>${escapeHTML(l.column)}</b></span>
        <span class="trail-why">${escapeHTML(l.reason)}</span>
      </li>`).join("")}</ul>`);
  }
  if (facts.lost.length) {
    sections.push(`<h4 class="trail-sec trail-sec-warn">Où la lecture s'arrête</h4><ul class="diff-list">${facts.lost.map((l) => `
      <li class="trail-lost" data-ref="${escapeHTML(l.dataset)}" tabindex="0">
        <span class="trail-col">${escapeHTML(l.dataset)}.<b>${escapeHTML(l.column)}</b></span>
        <span class="trail-why">${escapeHTML(l.reason)}</span>
      </li>`).join("")}</ul>`);
  }
  el.trailBody.innerHTML = sections.join("");
}

// A line of the panel goes to its object on the flow: selected, so that the
// inspector and E are one key away, and brought into view. Selecting a card the
// trail crosses keeps the trail.
function goToTrailObject(ref) {
  const node = state.nodeById.get(ref);
  if (!node) return;
  view.select(ref);
  view.reveal(node);
}
el.trailBody.addEventListener("click", (e) => {
  const row = e.target.closest("[data-ref]");
  if (row) goToTrailObject(row.dataset.ref);
});
el.trailBody.addEventListener("keydown", (e) => {
  if (e.key !== "Enter" && e.key !== " ") return;
  const row = e.target.closest("[data-ref]");
  if (!row) return;
  e.preventDefault();
  goToTrailObject(row.dataset.ref);
});

el.colList.addEventListener("click", (e) => {
  const row = e.target.closest("li[data-column]");
  if (row && view.selected) showColumnLineage(view.selected.id, row.dataset.column);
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

// A lineage is the union of the two directed walks from the object — not a
// walk of the undirected graph, which would bring back everything that shares
// an ancestor. With `within`, a zone id, the walk does not step out of it: the
// lineage of what that zone holds of the object, not of the project. It still
// names the tables of other zones that the zone's recipes read or write —
// the dotted shortcuts drawn beside them — as the last stop of each branch.
// Not a recipe of another zone: its shortcut stands in that zone, not this one.
function walkLineage(startId, within) {
  const seen = new Set([startId]);
  for (const side of ["up", "down"]) {
    const adj = state.adj[side];
    const queue = [startId];
    while (queue.length) {
      for (const next of adj.get(queue.pop()) || []) {
        if (seen.has(next)) continue;
        if (within !== undefined) {
          const far = state.nodeById.get(next);
          if ((far?.zone || "") !== within) {
            if (far && far.kind !== "recipe") seen.add(next);
            continue;
          }
        }
        seen.add(next);
        queue.push(next);
      }
    }
  }
  return seen;
}

// walkLineages is the union of every object's lineage: what a selection of
// several depends on and feeds, as one set.
function walkLineages(ids) {
  const all = new Set();
  for (const id of ids) for (const hit of walkLineage(id)) all.add(hit);
  return all;
}

// How selecting an object answers.
//
// "What does this depend on, and what depends on it" is the question the click
// was already standing in for, so it is asked straight away rather than on
// request, always both ways. One direction at a time was offered and dropped:
// it was a third state to keep in mind for a question nobody asked on its own,
// and the half it hid was usually the half that mattered. Then the off switch
// went too: a lineage that can be dismissed while the object stays selected is
// a selection that sometimes answers and sometimes doesn't, and nothing says
// which. It lasts exactly as long as the selection — the way out is to select
// something else, or nothing.

// showLineage is the explicit ask — the L key, or the menu entry. It frames
// what the selection lit and says how much, which a lineage that came with the
// selection deliberately does not: see the select handler.
function showLineage() {
  if (isMultiOpen()) {
    lightSelectionLineage(multiIds(), { announce: true });
    return;
  }
  if (isZonePanelOpen()) {
    const boxes = state.flow?.zones || [];
    lightZoneLineage(openedZones().map((id) => boxes.find((z) => (z.id || "") === id)).filter(Boolean),
      { announce: true });
    return;
  }
  const node = view.selected;
  if (!node || state.jobView) {
    clearLineage();
    return;
  }
  state.columnLineage = null;
  state.scenarioLit = null;
  state.lineage = { id: node.id };
  const count = view.setMatches(walkLineage(node.id), { origins: [node.id] });
  view.zoomToMatches();
  // The text filter and the lineage both own the match set; whichever is asked
  // for last wins, and a pill still naming the other would misexplain what is
  // lit on screen.
  state.filter = null;
  state.columnSearch = null;
  renderPill();
  toast(`${count - 1} objet(s) en amont et en aval de ${node.name}`);
}

// lightSelectionLineage does for a selection of several what a click does for
// one: it lights the lineage of all of
// them at once — the objects outside it grey out exactly as they do around a
// single selection. Nothing is reframed unless it was asked for in so many
// words.
function lightSelectionLineage(ids, { announce = false } = {}) {
  if (state.jobView) {
    clearLineage();
    return;
  }
  state.columnLineage = null;
  state.critical = null;
  state.filter = null;
  state.columnSearch = null;
  state.scenarioLit = null;
  state.lineage = { id: ids[0], ids: [...ids] };
  const count = view.setMatches(walkLineages(ids), { origins: ids });
  renderPill();
  if (announce) {
    view.zoomToMatches();
    toast(`${count - ids.length} objet(s) en amont et en aval des ${ids.length} sélectionnés`);
  }
}

function clearLineage() {
  if (!state.lineage) return;
  state.lineage = null;
  view.setMatches(null);
  renderPill();
}

// lightSelection gives the lineage back to whatever is selected. Something
// else may have held the match set — a filter, a column trail — and once it is
// dismissed the selection is still there, and still owes its answer.
function lightSelection() {
  if (state.jobView) return;
  if (isMultiOpen()) {
    lightSelectionLineage(multiIds());
  } else if (isZonePanelOpen()) {
    const boxes = state.flow?.zones || [];
    lightZoneLineage(openedZones().map((id) => boxes.find((z) => (z.id || "") === id)).filter(Boolean));
  } else if (view.selected) {
    state.lineage = { id: view.selected.id };
    view.setMatches(walkLineage(view.selected.id), { origins: [view.selected.id] });
    renderPill();
  }
}

// What the lit lineage was asked about, as the pill names it. Inside an
// isolation it follows "lineage de", hence the article on a single zone.
function lineageSubject(inSentence = false) {
  const l = state.lineage;
  if (l.zones) return l.zones.length > 1 ? `${l.zones.length} zones` : `${inSentence ? "la " : ""}zone ${l.zones[0]}`;
  if (l.ids?.length > 1) return `${l.ids.length} objets`;
  const node = state.nodeById.get(l.id);
  return node ? node.name : l.id;
}

// renderPill keeps the canvas honest about what is lit. Both lineages and the
// text filter share one match set, so one pill describes whichever owns it.
function renderPill() {
  // An editor open on a recipe the trail crossed follows what the flow lights.
  if (isEditorOpen()) refreshTrail();
  // Offered whenever isolating has something to work on, which since a lineage
  // is walked on demand means: any selection at all, or anything lit.
  el.isolate.hidden = state.isolated !== null ||
    (!view.selected && (!view.matches || view.matches.size < 2));

  let text = "";
  // A lineage is the selection's answer, so it is read here and not dismissed
  // from here: the selection is what ends it.
  let fixed = false;
  if (state.jobView) {
    const job = state.jobs.find((j) => j.id === state.jobView);
    text = `Build · ${job ? job.targets.map((ref) => objectLabel(job, ref)).join(", ") : state.jobView}`;
  } else if (state.isolated) {
    // The isolated set is the frame, and a lineage lit inside it is what dims
    // part of that frame: without naming both, the pill would explain the
    // layout and leave the greyed cards unexplained.
    text = `Isolé · ${state.isolated.length} objets`;
    if (state.lineage) text += ` · lineage de ${lineageSubject(true)}`;
  } else if (state.critical) {
    text = `Chemin le plus long · ${state.critical.length} objets`;
  } else if (state.columnLineage) {
    text = state.columnLineage.loading
      ? `Colonne ${state.columnLineage.column} · lecture des recipes…`
      : `Colonne ${state.columnLineage.column}`;
  } else if (state.lineage) {
    text = `Lineage · ${lineageSubject()}`;
    fixed = true;
  } else if (state.scenarioLit) {
    const n = state.scenarioLit.count;
    const objets = `${n} objet${n > 1 ? "s" : ""}`;
    text = state.scenarioLit.kind === "orphans"
      ? `Aucun scénario · ${objets}`
      : state.scenarioLit.kind === "step"
      ? `${state.scenarioLit.name} · ${objets}`
      : `Scénario ${state.scenarioLit.name} · ${objets}`;
  } else if (state.columnSearch) {
    text = `Colonne ${state.columnSearch.column} · ${state.columnSearch.count} datasets`;
  } else if (state.filter) {
    text = `« ${state.filter.query} » · ${state.filter.count} objets`;
  }
  el.pill.hidden = !text;
  el.pill.classList.toggle("lens-static", fixed);
  el.pill.tabIndex = fixed ? -1 : 0;
  setPillLabel(text, fixed);

  // The painted view — durations, comparison, changes — is named by its own
  // list's title, which already says what it counts. It is the state the flow
  // is in whether or not that list is open, so its way out is here and not
  // only in the list.
  const painted = paintedView();
  el.viewPill.hidden = !painted;
  el.viewPillText.textContent = painted ? painted.label : "";
  syncLens();
}

// paintedView is the view that has taken over every card, if one has: the three
// exclude each other, so at most one answers.
function paintedView() {
  if (isTimingOn()) return { label: $("timing-title").textContent, clear: clearTiming };
  if (isDiffOn()) return { label: $("diff-title").textContent, clear: clearDiff };
  if (isChangesOn()) return { label: $("changes-title").textContent, clear: clearChanges };
  return null;
}

// syncLens hides the box on the canvas once none of its parts has anything to
// say, so an empty frame never sits over the flow.
function syncLens() {
  el.lens.hidden = el.viewPill.hidden && el.pill.hidden && el.isolate.hidden && el.trailPill.hidden;
}

// How many characters of the end are kept when a name has to be cut. Enough for
// the suffix that distinguishes these names from each other —
// `_prepared_for_comparison`, `_par_agence` — and no more.
const PILL_TAIL = 15;

// setPillLabel writes the pill's text so that a long name is cut **in the
// middle** rather than at the end.
//
// It is the rule this window already applies to the same names on the canvas,
// and for the same reason: `syn_t_gds_tr_input_data_sharing_list_prepared_for_
// comparison` shares its beginning with everything around it, and the half that
// tells it apart is the one an ellipsis at the end throws away.
//
// Done with two spans rather than by measuring: the first takes the room that is
// left and ellipsises, the second never shrinks. The browser does the arithmetic,
// so it stays right through a window resize without anything listening for one.
function setPillLabel(text, fixed) {
  el.pill.title = !text ? "" : fixed ? text : `${text} — cliquer pour effacer (Échap)`;
  const cut = text.length - PILL_TAIL;
  if (text.length <= 34 || cut <= 0) {
    el.pillText.textContent = text;
    return;
  }
  el.pillText.innerHTML =
    `<span class="pill-head">${escapeHTML(text.slice(0, cut))}</span>` +
    `<span class="pill-tail">${escapeHTML(text.slice(cut))}</span>`;
}

function clearHighlight() {
  state.lineage = null;
  state.columnLineage = null;
  state.critical = null;
  state.filter = null;
  state.columnSearch = null;
  state.scenarioLit = null;
  view.setMatches(null);
  lightSelection();
  renderColumnList(view.selected);
  renderPill();
}

el.viewPill.addEventListener("click", () => paintedView()?.clear());

el.pill.addEventListener("click", () => {
  if (state.isolated) leaveIsolation();
  else clearHighlight();
});

// ---- building ----
//
// The one thing this window asks Dataiku to *do*. Three actions rather than a
// mode: they are not three ways of being in the same state, they are three
// different amounts of compute. The widest of them can run for hours on a real
// project, so it arms first and runs on the second click — a modal for it would
// be heavier than the thing it guards, and no confirmation at all would make
// the cheapest mistake in the window the most expensive one.

const STATE_WORDS = {
  built: "À jour",
  out_of_date: "Périmé",
  empty: "Jamais construit",
  failed: "Dernier build en échec",
};

const BUILD_WORDS = {
  NON_RECURSIVE_FORCED_BUILD: "cet objet",
  RECURSIVE_BUILD: "ce qui manque en amont",
  RECURSIVE_FORCED_BUILD: "tout l'amont",
};

// since puts a build time in the terms anyone actually reads it in.
function since(ms) {
  const seconds = Math.max(0, (Date.now() - ms) / 1000);
  const minutes = seconds / 60;
  if (minutes < 1) return "à l'instant";
  if (minutes < 60) return `il y a ${Math.round(minutes)} min`;
  const hours = minutes / 60;
  if (hours < 24) return `il y a ${Math.round(hours)} h`;
  const days = Math.round(hours / 24);
  return days === 1 ? "hier" : `il y a ${days} jours`;
}

// buildability answers why a build may or may not be started, in the same terms
// the server does — the button and the refusal have to agree.
function buildability(node) {
  const inst = state.instances.find((i) => i.name === state.instance);
  if (inst && !inst.writable) {
    return [false, `L'instance ${inst.name} est en lecture seule : les builds s'y déclenchent par scénario.`];
  }
  if (node.foreign) {
    return [false, `${node.name} appartient au projet ${node.foreign} : à construire depuis là.`];
  }
  if (node.kind === "recipe") return [true, "Construit ce que cette recipe écrit."];
  if (node.kind === "dataset" || node.kind === "managed_folder" ||
      node.kind === "saved_model" || node.kind === "model_evaluation_store") {
    return [true, ""];
  }
  return [false, `DSS ne sait pas construire un objet de type ${node.kind.replace(/_/g, " ")}.`];
}

function renderBuild(node) {
  disarmBuild();
  const [can, why] = buildability(node);
  el.build.hidden = false;
  for (const btn of el.build.querySelectorAll(".build-btn")) btn.disabled = !can;
  setBuildNote(why, "");
}

function setBuildNote(text, kind) {
  el.buildNote.hidden = !text;
  el.buildNote.textContent = text;
  el.buildNote.className = "build-note" + (kind ? " " + kind : "");
}

// The armed state says so in the button's own label rather than only in a
// colour: a red border is a warning, and "Confirmer" is an instruction. It also
// expires — an armed button left on screen while someone reads the note is a
// trap the next click springs, and the cost of re-arming is one click.
const ARM_TIMEOUT = 6000;
let armTimer = null;

function armBuild(btn, node) {
  disarmBuild();
  btn.dataset.armed = "true";
  btn.dataset.label = btn.textContent;
  btn.textContent = "Confirmer";
  // Worded for both ways in: the button is clicked, the shortcut is pressed, and
  // the note is the same note.
  setBuildNote(`Reconstruira tout l'amont de ${node.name}, à jour ou non. Confirmez pour lancer.`, "failed");
  armTimer = setTimeout(() => {
    disarmBuild();
    setBuildNote("", "");
  }, ARM_TIMEOUT);
}

function disarmBuild() {
  clearTimeout(armTimer);
  armTimer = null;
  for (const btn of el.build.querySelectorAll(".build-btn")) {
    if (btn.dataset.label) btn.textContent = btn.dataset.label;
    btn.removeAttribute("data-label");
    btn.removeAttribute("data-armed");
  }
}

el.build.addEventListener("click", (e) => {
  const btn = e.target.closest(".build-btn");
  if (!btn || btn.disabled) return;
  const node = view.selected;
  if (!node) return;

  // Only the one that rebuilds what is already fine asks twice. It arms here
  // rather than opening a modal — a dialog would be heavier than the thing it
  // guards — and it is deliberately not offered in the context menu, where
  // there is nowhere to arm and the click would be one away from a mistake.
  if (btn.dataset.mode === "RECURSIVE_FORCED_BUILD" && btn.dataset.armed !== "true") {
    armBuild(btn, node);
    return;
  }
  disarmBuild();
  runBuild(btn.dataset.mode, node);
});

// buildSelected is the keyboard's way in. It refuses out loud rather than doing
// nothing: a shortcut that silently does not fire is indistinguishable from one
// that does not exist.
function buildSelected(mode) {
  if (isMultiOpen()) {
    buildMulti(mode);
    return;
  }
  const node = view.selected;
  if (!node) {
    toast("Sélectionnez un objet à construire.");
    return;
  }
  runBuild(mode, node);
}

// forcedBuildSelected arms the widest build, then runs it on a second press.
//
// It arms the panel's own button rather than keeping a state of its own, so that
// what the keyboard did is visible where the same action lives — and so the
// second press and a second click are the same press.
function forcedBuildSelected() {
  if (isMultiOpen()) {
    buildMulti("RECURSIVE_FORCED_BUILD");
    return;
  }
  const node = view.selected;
  if (!node) {
    toast("Sélectionnez un objet à construire.");
    return;
  }
  const [can, why] = buildability(node);
  if (!can) {
    toast(why);
    return;
  }
  // The editor may be covering the inspector; the button has to be on screen for
  // the armed state to mean anything.
  morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    el.inspector.hidden = false;
  });
  const btn = el.build.querySelector('.build-btn[data-mode="RECURSIVE_FORCED_BUILD"]');
  if (!btn) return;
  if (btn.dataset.armed === "true") {
    disarmBuild();
    runBuild("RECURSIVE_FORCED_BUILD", node);
    return;
  }
  armBuild(btn, node);
  toast(`Alt+B à nouveau pour tout reconstruire en amont de ${node.name}`);
}

async function runBuild(mode, node) {
  const [can, why] = buildability(node);
  if (!can) {
    toast(why);
    return;
  }
  setBuildNote(`Démarrage du build de ${BUILD_WORDS[mode]}…`, "running");
  try {
    const named = await startBuild(mode, [node.id]);
    setBuildNote(`Build de ${named} lancé.`, "running");
  } catch (err) {
    setBuildNote(err.message, "failed");
    toast(err.message);
  }
}

// startBuild asks for one job over the objects named, and follows it. One job
// and not one per object, whatever their number: that is how DSS runs a build
// of several things, and a batch that came back as twenty jobs could not be
// watched, or relaunched, as the one decision it was.
async function startBuild(mode, ids) {
  const res = await apiPost("/api/build", {
    instance: state.instance,
    project: state.project,
    objects: ids,
    mode,
  });
  const job = {
    id: res.jobId,
    instance: state.instance,
    project: state.project,
    mode,
    // What was asked for, kept beside what DSS answered: the targets are the
    // objects a job writes, and relaunching means asking the same question
    // again — which is the nodes that were picked, not their outputs.
    refs: [...ids],
    targets: res.targets || [],
    state: "RUNNING",
    done: false,
    failed: false,
    at: Date.now(),
  };
  // What DSS answered, in the flow's own spelling: an instance that prefixes
  // its objects with the project key answers with the prefix, and the canvas
  // knows the cards by the names the graph gave them.
  job.targets = job.targets.map((ref) => flowRef(job, ref));
  state.jobs.unshift(job);
  renderJobs();
  const named = job.targets.length > 4
    ? `${job.targets.length} objets`
    : job.targets.map((ref) => objectLabel(job, ref)).join(", ");
  // The schemas brought up to date on the way in, and the ones that could not
  // be: said with the build, since a failure that follows is explained by them.
  const schema = [];
  if (res.schemaUpdated?.length) schema.push(`schéma mis à jour : ${res.schemaUpdated.join(", ")}`);
  if (res.schemaNotes?.length) schema.push(res.schemaNotes.join(" ; "));
  toast(`Build lancé : ${named}${schema.length ? ` — ${schema.join(" — ")}` : ""}`);
  watchJob(job);
  return named;
}

// watchJob asks DSS how one build is going until it stops going. The interval
// is loose on purpose: a build takes minutes at best, and polling it harder
// would only make the instance answer the same thing more often.
// How many times in a row asking about a job may fail before this window gives
// up watching it. The build itself is unaffected — it is running on the
// instance, not here — so giving up means losing sight of it, not losing it.
const JOB_POLL_RETRIES = 4;

async function watchJob(job) {
  try {
    const res = await api("/api/job", { instance: job.instance, project: job.project, job: job.id });
    if (!state.jobs.includes(job)) return;
    job.errors = 0;
    job.error = "";
    job.state = res.state || job.state;
    job.finished = res.finished || 0;
    job.total = res.total || 0;
    // Through the flow's own names on the way in, so that everything after this
    // — the panel, the canvas, the isolated build — works on refs the flow
    // recognises rather than on whatever spelling the instance used.
    job.activities = (res.activities || []).map((a) => ({ ...a, target: flowRef(job, a.target) }));
    // What the instance did not say about this build, kept as it was said. A
    // recursive build whose steps came back empty looks exactly like one that
    // has not started, and this is the difference.
    job.note = res.note || "";
    if (state.jobView === job.id) applyJobStates();
    if (!res.done) {
      renderJobs();
      setTimeout(() => watchJob(job), 3000);
      return;
    }
    job.done = true;
    job.failed = res.failed;
    job.failure = res.failure || null;
    renderJobs();
    if (job.failed) {
      const why = failureLine(job);
      toast(`Build en échec : ${job.targets.map((ref) => objectLabel(job, ref)).join(", ")}${why ? ` — ${why}` : ""}`);
      if (view.selected && job.targets.includes(view.selected.id)) {
        setBuildNote(why ? `Le build a échoué : ${why}` : "Le build a échoué.", "failed");
      }
      return;
    }
    toast(`Build terminé : ${job.targets.map((ref) => objectLabel(job, ref)).join(", ")}`);
    // The flow's states have just stopped being true; the server dropped its
    // cache when the job finished, so this is a real refetch.
    //
    // Except when something is isolated on screen. Reloading would replace it
    // with the whole project — throwing away a view the user asked for, to
    // refresh states they are not currently looking at. They get the fresh flow
    // when they leave, which is the moment it starts mattering again.
    if (state.project === job.project && !state.isolated) loadFlow(job.project, { refresh: true });
  } catch (err) {
    if (!state.jobs.includes(job)) return;
    // Not a failure. The build is running on the instance whatever this window
    // can or cannot ask about it, and calling it failed sends someone looking
    // for a problem that is not there — which is exactly what this did.
    job.errors = (job.errors || 0) + 1;
    job.error = err.message;
    if (job.errors < JOB_POLL_RETRIES) {
      renderJobs();
      setTimeout(() => watchJob(job), 3000);
      return;
    }
    job.watching = false;
    job.state = "SUIVI INTERROMPU";
    renderJobs();
    toast(`Suivi du build perdu : ${err.message}`);
  }
}

// ---- following builds ----
//
// A build outlasts the panel it was started from, so its progress cannot live
// there. It goes in the chrome, beside the other thing that says what the window
// is currently doing, and the objects being written are marked on the canvas —
// which is the answer to "where is the work happening" that a list cannot give.

function runningJobs() {
  return state.jobs.filter((j) => !j.done && j.watching !== false);
}

// flowRef maps a name DSS used for an object onto the name this flow uses for
// it.
//
// The two do not always agree: some instances prefix an object with its own
// project key — `SIA_GB2K.int_v_core_t_contrats` — in a job's steps, in the flow
// graph, or in one and not the other. The server reconciles them when it still
// has the flow at hand, and this is the half that always can: the graph on
// screen is right here, and it is the only thing that can say what an object is
// called in the picture the user is looking at.
//
// A name that matches nothing is left exactly as DSS spelled it: it may well be
// an object this flow does not hold.
function flowRef(job, ref) {
  if (!ref || job.project !== state.project) return ref;
  if (state.nodeById.has(ref)) return ref;
  const prefix = job.project + ".";
  if (ref.startsWith(prefix) && state.nodeById.has(ref.slice(prefix.length))) {
    return ref.slice(prefix.length);
  }
  if (state.nodeById.has(prefix + ref)) return prefix + ref;
  return ref;
}

// objectLabel is how an object is written in the window: the short name the flow
// gives it, and the raw reference only when the flow does not hold it.
//
// Not `label`: jobRow already has a local `label` for the state it prints, and a
// function shadowed by a string in the one place that calls it most is a
// "label is not a function" thrown inside a render, swallowed by the caller's
// own try, and a build that silently stopped being followed.
function objectLabel(job, ref) {
  const node = job.project === state.project ? state.nodeById.get(ref) : null;
  return (node && node.name) || ref;
}

// writing is what a job is putting on disk right now, by name.
function writing(job) {
  return (job.activities || [])
    .filter((a) => !a.done && a.state === "RUNNING")
    .map((a) => a.target)
    .filter(Boolean);
}

// jobState is a job's state in the window's own words. DSS's raw state is
// English and upper case, and passed through it read as a log line in a French
// panel — "running" in the job's detail, beside fields that were all French.
function jobState(j) {
  if (j.watching === false) return "suivi perdu";
  if (j.done) return j.failed ? "en échec" : "réussi";
  return "en cours";
}

// failureLine is why a job failed, in one line. All of the message and not its
// first line: a database's error says what is wrong on the second one.
function failureLine(j) {
  return (j.failure?.message || "").split("\n").map((l) => l.trim()).filter(Boolean).join(" — ");
}

// jobRow says how far a build has got and what it is at, and why it failed
// when it has. The rest — the whole log, the timings — is what the job's own
// page in DSS is for, and is not worth building a second, worse copy of here.
function jobRow(j) {
  const lost = j.watching === false;
  const kind = j.failed ? "failed" : j.done ? "done" : "running";
  const label = !lost && j.total ? `${j.finished}/${j.total}` : jobState(j);
  const pct = j.total ? Math.round((j.finished / j.total) * 100) : j.done ? 100 : 0;
  const now = writing(j);
  const line = lost
    ? `Ce build tourne toujours sur l'instance : ${j.error}`
    : j.done
    ? (j.failed ? (failureLine(j) ? `En échec : ${failureLine(j)}` : "En échec") : "Réussi")
    : now.length
    ? `En cours : ${now.map((ref) => objectLabel(j, ref)).join(", ")}`
    : j.note
    // Short here, in full in the panel: the row has one line, and "Démarrage…"
    // said forever about a build whose steps will never arrive is a lie the
    // width of the list.
    ? `Étapes non détaillées par l'instance`
    : `Démarrage…`;
  return `<li class="jobs-item" data-state="${kind}" data-job="${escapeHTML(j.id)}">
    <div class="jobs-line">
      <span class="jobs-targets">${escapeHTML(j.targets.map((ref) => objectLabel(j, ref)).join(", "))}</span>
      <span class="jobs-state">${escapeHTML(label)}</span>
    </div>
    <div class="jobs-now">${escapeHTML(line)}</div>
    <div class="jobs-bar"><span style="width:${pct}%"></span></div>
    <div class="jobs-actions">
      ${placeable(j) ? `<button class="jobs-flow" type="button">Voir sur le flow</button>` : ""}
      <a class="jobs-link" href="${escapeHTML(jobURL(j))}" target="_blank" rel="noopener">Ouvrir dans DSS</a>
    </div>
  </li>`;
}

// placeable is whether a job can be laid out on the flow that is on screen.
//
// The cheap half of what jobGraph checks, and deliberately not a call to it:
// this runs for every job on every poll, and building a contracted DAG to
// decide whether to draw a button would be the most expensive thing in the
// list. jobGraph is exact and runs once, when the button is pressed.
function placeable(job) {
  return job.project === state.project &&
    (job.activities || []).some((a) => a.target && state.nodeById.has(a.target));
}

// jobURL is the job's own page on the instance, where its activities, their
// logs and their timings live.
function jobURL(job) {
  const inst = state.instances.find((i) => i.name === job.instance);
  if (!inst) return "#";
  return `${inst.url.replace(/\/$/, "")}/projects/${encodeURIComponent(job.project)}/jobs/${encodeURIComponent(job.id)}/`;
}

function renderJobs() {
  const running = runningJobs();
  el.jobsPill.hidden = state.jobs.length === 0;
  el.jobsSpinner.hidden = running.length === 0;
  // Once nothing runs, the pill says how the last build ended — the one you are
  // waiting on. It used to count every failure still in the list, so a build
  // fixed and relaunched went on showing red until the list was cleared.
  const last = state.jobs[0];
  const lost = !running.length && last?.watching === false;
  el.jobsPill.dataset.state = running.length ? "running" : lost ? "lost" : last?.failed ? "failed" : "done";
  el.jobsPillText.textContent = running.length
    ? `${running.length} build${running.length > 1 ? "s" : ""}`
    : lost
    ? "build : suivi perdu"
    : last?.failed
    ? "build en échec"
    : "build réussi";

  if (state.openJob) renderJobPanel();

  el.jobsList.innerHTML = state.jobs.length
    ? state.jobs.map(jobRow).join("")
    : `<li class="jobs-empty">Aucun build lancé depuis cette fenêtre.</li>`;

  // What is being written, marked where it is. A build with dependencies walks
  // through a dozen objects on its way to the one that was asked for, and the
  // flow showing which one it is at is the part a list cannot do.
  const building = new Set();
  for (const j of running) {
    if (j.project !== state.project) continue;
    const now = writing(j);
    for (const ref of now.length ? now : j.targets) building.add(ref);
  }
  view.setBuilding(building);
}

// The builds list opens out of its pill and folds back into it.
function setJobsPanel(open) {
  morphPop(el.jobsPill, el.jobsPanel, open, () => {
    el.jobsPanel.hidden = !open;
    el.jobsPill.setAttribute("aria-expanded", String(open));
  });
}

el.jobsPill.addEventListener("click", () => setJobsPanel(el.jobsPanel.hidden));

el.jobsClear.addEventListener("click", () => {
  state.jobs = runningJobs();
  if (!state.jobs.some((j) => j.id === state.openJob)) closeJobPanel();
  renderJobs();
  if (!state.jobs.length) setJobsPanel(false);
});

// Clicking a build frames what it is writing: the list says what is happening,
// the flow says where.
el.jobsList.addEventListener("click", (e) => {
  // The link to DSS is a link; it is not a request to open anything here.
  if (e.target.closest(".jobs-link")) return;
  const item = e.target.closest(".jobs-item");
  if (!item) return;
  setJobsPanel(false);

  // Straight to the flow, without the detail panel on the way. The list is
  // where you are when you want to know what a build is doing, and the shape of
  // it is an answer to that — making it reachable only from a panel you have to
  // open first put a step between the question and the answer.
  const job = state.jobs.find((j) => j.id === item.dataset.job);
  if (job && e.target.closest(".jobs-flow")) {
    isolateJob(job);
    return;
  }
  openJobPanel(item.dataset.job);
});

// ---- isolating ----
//
// Dimming and isolating answer two different questions. Dimming says where a
// path runs through the project, and keeps every object where it was. Isolating
// says what the path is, and to do that it has to throw the rest away — on a
// real project a lineage is a hundred cards apart with everything between them
// greyed, and no amount of dimming makes that readable.
//
// So this is not a filter over the picture on screen: the server lays the
// subset out on its own, as a flow in its own right, zones included. Coming
// back is instant because the whole project never left its cache.

// isolationSet is what isolating throws the rest of the project away for.
//
// **A lineage isolates both ways.** Isolating asks "what is this path", and a
// path has two ends: what this object is built from, and what is built from
// it. So one is walked from the selection when nothing is lit at all.
//
// What is never widened is a match set that is not a lineage: a column trail, a
// code search, a filter, the critical path. Those were asked for in so many
// words, and isolating exactly them is the point.
function isolationSet() {
  const node = view.selected;
  const lit = view.matches;
  if (!node) return { ids: [...(lit || [])], lineage: false };
  if (!lit || lit.size < 2) {
    // walkLineage rather than showLineage: isolating is not the moment to
    // reframe the view, and showLineage zooms.
    return { ids: [...walkLineage(node.id)], lineage: true };
  }
  // Whether what was already lit is a lineage decides whether it can be lit
  // again on the other side of the isolation: a set that is a path lights up
  // as one, a set of unrelated matches does not.
  return { ids: [...lit], lineage: state.lineage !== null };
}

async function enterIsolation() {
  const { ids, lineage } = isolationSet();
  if (ids.length < 2) {
    toast("Rien à isoler : sélectionnez un objet, ou allumez un lineage ou une recherche.");
    return;
  }
  const keep = view.selected?.id;
  // The scale you were reading at. Isolating takes away what is not on the
  // path; it is not a request to be shown the path from far away, and fitting
  // a fresh layout to the viewport is exactly that — you look at a card, press
  // a key, and land three zoom levels out.
  const scale = view.scale;
  try {
    const flow = await apiPost("/api/subflow", {
      instance: state.instance,
      project: state.project,
      only: ids,
      em: String(measureEm()),
    });
    state.isolated = ids;
    state.jobView = null;
    view.setJobStates(null);

    const landing = keep && (flow.nodes || []).some((n) => n.id === keep);
    adoptFlow(flow, { frame: !landing, morph: true });
    if (landing) {
      view.select(keep);
      view.centerOn(keep, scale);
      // And the path is lit again on the new layout. adoptFlow cleared it —
      // the ids are the same but the flow is not — and without this the edges
      // sit there unanimated until L is pressed, which is a key to be
      // told something you just asked for.
      if (lineage) {
        state.lineage = { id: keep };
        view.setMatches(walkLineage(keep), { origins: [keep] });
        renderPill();
      }
    }
    toast(`${ids.length} objets isolés`);
  } catch (err) {
    toast(err.message);
  }
}

function leaveIsolation() {
  if (!state.isolated) return;
  state.isolated = null;
  state.jobView = null;
  view.setJobStates(null);
  loadFlow(state.project);
}

// openProjectFlow loads another project and lands on one of its objects. It is
// what a code search result needs: the recipe that matched may live in a
// project this window is not showing.
function openProjectFlow(projectKey, focus) {
  return loadFlow(projectKey).then(() => {
    if (focus && state.nodeById.has(focus)) {
      view.select(focus);
      view.centerOn(focus);
    }
    return state.nodeById.get(focus) || null;
  });
}

// ---- a build, laid out as itself ----
//
// The panel says in what order; this says of what shape. It is the same move as
// isolating a lineage, over a different set: the job's steps and everything the
// flow puts between them, laid out on their own. Nothing new is drawn — the
// canvas is already a DAG renderer, and a build's DAG is the flow cut down to
// the build.
//
// Which is why this is not a diagram in the panel. A build of forty steps in a
// 320px aside is a thumbnail; on the canvas it is the picture, with the zones
// it crosses, the objects it skipped, and every action the flow already has.

async function isolateJob(job) {
  const dag = jobGraph(job);
  if (!dag) {
    toast("Ce build ne peut pas être posé sur le flow affiché.");
    return;
  }
  const ids = [...dag.nodes];
  try {
    const flow = await apiPost("/api/subflow", {
      instance: state.instance,
      project: state.project,
      only: ids,
      em: String(measureEm()),
    });
    state.isolated = ids;
    state.jobView = job.id;
    adoptFlow(flow, { morph: true });
    applyJobStates();
    const steps = dag.stages.reduce((n, stage) => n + stage.length, 0);
    toast(`${steps} étapes en ${dag.stages.length} paliers`);
  } catch (err) {
    toast(err.message);
  }
}

// applyJobStates tells the canvas how far the build has got with each object.
// Called again on every poll, because the point of watching a job on the flow
// is watching it move.
//
// Only the job's targets have a state of their own. The recipes between them
// are not activities — DSS builds datasets, and the recipe is the doing of it —
// so a recipe takes the state of what it writes: running while its output is
// being written, done once it has been. Without that half the DAG would sit
// greyed out behind a front that had already passed it.
function applyJobStates() {
  const job = state.jobs.find((j) => j.id === state.jobView);
  if (!job || job.project !== state.project) {
    view.setJobStates(null);
    return;
  }
  const states = new Map();
  for (const a of job.activities || []) {
    if (a.target && state.nodeById.has(a.target)) states.set(a.target, actState(a));
  }
  for (const id of state.nodeById.keys()) {
    if (states.has(id)) continue;
    const inherited = downstreamState(id, states);
    if (inherited) states.set(id, inherited);
  }
  view.setJobStates(states);
  renderLegend();
}

// downstreamState finds the state of the nearest thing below a node that has
// one. Breadth-first, so an object feeding several steps takes the state of the
// one it reaches first rather than an arbitrary one.
function downstreamState(id, states) {
  const seen = new Set([id]);
  const queue = [id];
  for (let i = 0; i < queue.length; i++) {
    for (const next of state.adj.down.get(queue[i]) || []) {
      if (seen.has(next)) continue;
      if (states.has(next)) return states.get(next);
      seen.add(next);
      queue.push(next);
    }
  }
  return null;
}

// adoptFlow puts a flow on screen without the rest of what opening a project
// does — no overlay, no history, no search reset. Isolating is a change of
// view, not a change of project.
// ---- comparing with another instance ----

initDiff({
  onPainted: () => {
    view.setDiff(diffStates());
    renderLegend();
    renderPill();
  },
  // Clicking a difference goes to the object rather than only naming it: the
  // list says what differs, the flow says where, and the two are worth joining
  // with one click.
  onPick: (ref) => {
    // Un scénario n'est pas sur le canvas : la différence se lit dans son
    // panneau, qui est le seul endroit où elle veut dire quelque chose.
    // Opened on its comparison with the instance the list is about: the
    // question asked by clicking a difference is what the difference is.
    if (ref.startsWith("scenario:")) {
      openScenario(ref.slice("scenario:".length), { compareWith: diffAgainst() });
      return;
    }
    const node = state.nodeById.get(ref);
    if (!node) return;
    morph(() => {
      view.select(ref);
      view.centerOn(node);
    });
  },
});

// ---- what changed lately ----

initChanges({
  onPainted: () => {
    view.setDiff(changeStates());
    renderLegend();
    renderPill();
  },
  // What a save changed is read in the object's own panel, in its history.
  onHistory: ({ ref, type, id }) => {
    if (type === "SCENARIO") {
      openScenario(id, { history: true });
      return;
    }
    const node = state.nodeById.get(ref);
    if (!node) return;
    view.select(ref);
    if (node.kind === "recipe") editSelected(node, { history: true });
    else settingsForSelected({ history: true });
  },
  onPick: ({ ref, type, id }) => {
    if (type === "SCENARIO") {
      openScenario(id);
      return;
    }
    const node = state.nodeById.get(ref);
    if (!node) return;
    morph(() => {
      view.select(ref);
      view.centerOn(node);
    });
  },
});

// ---- durations ----
//
// The two painted views — the comparison and the durations — are mutually
// exclusive on purpose. Both take over every card on screen, and a flow trying
// to say "this differs from prod" and "this takes nine minutes" with the same
// colours would say neither.

initTiming({
  onPainted: () => {
    view.setHeat(heatLevels(), zoneHeat());
    renderLegend();
    renderPill();
  },
  onPick: (ref) => {
    const node = state.nodeById.get(ref);
    if (!node) return;
    morph(() => {
      view.select(ref);
      view.centerOn(node);
    });
  },
  // The chain is shown the way a lineage is: it is the same kind of answer, a
  // route through the project, and it already has a control that says what is
  // lit and a key to turn it off.
  onCritical: (chain) => {
    state.lineage = null;
    state.columnLineage = null;
    state.critical = chain;
    state.filter = null;
    state.columnSearch = null;
    // Filled from its first object: the chain is read as the build runs it.
    view.setMatches(new Set(chain), { origins: chain.slice(0, 1) });
    renderPill();
  },
});

// showChanges paints what changed lately and opens the list on it. It takes
// the flow's painted channel from the comparison and the durations: the three
// are statements about every card, and only one can be read at a time.
//
// The button toggles the list, not the painting. The list closes on any press
// elsewhere, and a read that took ten seconds should not be thrown away by the
// press that only meant to bring it back: turning the view off is the list's
// own Effacer, or Escape.
function showChanges({ toggle = false } = {}) {
  if (!state.project) {
    toast("Ouvrez un projet d'abord.");
    return;
  }
  if (toggle && isChangesPanelOpen()) {
    closeChangesPanel();
    return;
  }
  if (isChangesOn()) {
    openChangesPanel();
    return;
  }
  clearDiff();
  clearTiming();
  loadChanges();
}

function showTimings({ toggle = false } = {}) {
  if (!state.project) {
    toast("Ouvrez un projet d'abord.");
    return;
  }
  if (toggle && isTimingPanelOpen()) {
    closeTimingPanel();
    return;
  }
  if (isTimingOn()) {
    openTimingPanel();
    return;
  }
  clearDiff();
  clearChanges();
  loadTiming();
}

// startCompare hands the painted channel to a comparison with one instance.
function startCompare(instance) {
  clearTiming();
  clearChanges();
  compareWith(instance);
}

// The instances worth comparing against: every other one that has a usable key.
function comparableInstances() {
  return state.instances.filter((i) => i.name !== state.instance && i.hasKey);
}

// The button asks which instance first, and only then has an answer to open
// on. Once a comparison is painted it behaves like its two neighbours: it
// brings the list back rather than asking again.
function openCompareMenu() {
  if (!state.project) {
    toast("Ouvrez un projet d'abord.");
    return;
  }
  if (isDiffPanelOpen()) {
    closeDiffPanel();
    return;
  }
  if (isDiffOn()) {
    openDiffPanel();
    return;
  }
  const others = comparableInstances();
  if (!others.length) {
    toast("Aucune autre instance configurée avec une clé utilisable.");
    return;
  }
  const items = [{ head: "Comparer ce projet à" }];
  for (const inst of others) {
    items.push({
      label: inst.name,
      title: inst.url,
      run: () => startCompare(inst.name),
    });
  }
  // The wrapper rather than the button: below 1150 px the button is hidden and
  // pressed from the ⋯ menu, and a hidden element's box is at the origin.
  const box = el.compare.parentElement.getBoundingClientRect();
  openMenu({ items, x: box.left, y: box.bottom + 6, from: el.compare });
}

function adoptFlow(flow, opts) {
  state.flow = flow;
  state.adj = buildAdjacency(flow);
  state.nodeById = new Map((flow.nodes || []).map((n) => [n.id, n]));
  state.lineage = null;
  state.columnLineage = null;
  view.setData(flow, opts);
  renderStats(flow.stats);
  renderLegend();
  renderPill();
}

el.isolate.addEventListener("click", enterIsolation);

// ---- the key ----
//
// The marks on a card are the one thing in this window that cannot be worked
// out by looking at it: a small amber dot is not self-explanatory the way a
// name or an arrow is. So they get a key — and only the ones that can actually
// appear. An instance that reports no build state at all would otherwise be
// given a legend for four marks it never draws, which is worse than none.

const LEGEND = [
  { state: "out_of_date", token: "--warn", label: "Périmé" },
  { state: "failed", token: "--danger", label: "Build en échec" },
  { state: "empty", token: "--text-faint", label: "Jamais construit", hollow: true },
];

// The key for a flow that is one build's DAG. It replaces the ordinary one
// rather than joining it: in that view nothing on the canvas is saying whether
// an object is up to date, so a key for freshness marks would be a key to marks
// that are not drawn. The dots here are the key's own — the flow says the same
// four things with whole cards and the lines between them.
const JOB_LEGEND = [
  { mark: "running", label: "En cours d'écriture" },
  { mark: "done", label: "Construit" },
  { mark: "failed", label: "En échec" },
  { mark: "waiting", label: "Pas encore construit" },
];

// The key for a flow painted by a comparison. Like the build's, it replaces the
// ordinary one rather than joining it: in that view the colours are not saying
// whether an object is up to date, and a key to marks that are not drawn is
// worse than none.
// Two states and a silence: an object no recipe produces is a source, and
// painting it would bury the answer under every input the project has.
const COVERAGE_LEGEND = [
  { token: "--ok", label: "Construit par un scénario actif" },
  { token: "--warn", label: "Construit par aucun" },
];

const CHANGES_LEGEND = [
  { kind: "created", token: "--ok", label: "Créé" },
  { kind: "changed", token: "--warn", label: "Modifié" },
];

const DIFF_LEGEND = [
  { status: "only_here", token: "--ok", label: "Seulement ici" },
  { status: "changed", token: "--warn", label: "Différent" },
  { status: "only_there", token: "--text-faint", label: "Seulement là-bas", hollow: true },
];

function renderLegend() {
  if (isCoveragePainted()) {
    el.legend.hidden = false;
    el.legend.innerHTML = COVERAGE_LEGEND
      .map((it) => `<span class="legend-item" style="--mark: var(${it.token})">
        <span class="legend-dot"></span>${escapeHTML(it.label)}</span>`)
      .join("");
    return;
  }
  if (isTimingOn()) {
    el.legend.hidden = false;
    el.legend.innerHTML =
      `<span class="legend-item">rapide</span>` +
      `<span class="legend-ramp" aria-hidden="true"></span>` +
      `<span class="legend-item">lent</span>` +
      `<span class="legend-item" style="--mark: var(--accent)"><span class="legend-dot"></span>chemin le plus long</span>`;
    return;
  }
  if (isChangesOn()) {
    const present = new Set((changeStates() || new Map()).values());
    const items = CHANGES_LEGEND.filter((it) => present.has(it.kind));
    el.legend.hidden = !items.length;
    el.legend.innerHTML = items
      .map((it) => `<span class="legend-item" style="--mark: var(${it.token})">
        <span class="legend-dot"></span>${escapeHTML(it.label)}</span>`)
      .join("");
    return;
  }
  if (isDiffOn()) {
    const states = diffStates() || new Map();
    const present = new Set(states.values());
    // What only the other instance has is in the key even though nothing on the
    // canvas carries it: it is the one verdict the flow cannot show, and the key
    // is where someone finds out the list holds more than the picture.
    const items = DIFF_LEGEND.filter(
      (it) => present.has(it.status) || it.status === "only_there"
    );
    el.legend.hidden = false;
    el.legend.innerHTML = items
      .map(
        (it) => `<span class="legend-item" data-hollow="${!!it.hollow}" style="--mark: var(${it.token})">
          <span class="legend-dot"></span>${escapeHTML(it.label)}</span>`
      )
      .join("");
    return;
  }
  if (state.jobView) {
    const seen = new Set((state.jobs.find((j) => j.id === state.jobView)?.activities || [])
      .map(actState));
    const steps = JOB_LEGEND.filter((it) => seen.has(it.mark));
    el.legend.hidden = !steps.length;
    el.legend.innerHTML = steps
      .map((it) => {
        const m = JOB_MARKS[it.mark];
        return `<span class="legend-item" data-hollow="${!!m.hollow}" style="--mark: var(${m.token})">
          <span class="legend-dot"></span>${escapeHTML(it.label)}</span>`;
      })
      .join("");
    return;
  }
  const present = new Set((state.flow?.nodes || []).map((n) => n.state).filter(Boolean));
  const items = LEGEND.filter((it) => present.has(it.state));
  // "En construction" is not a state the instance reports — it is one this
  // window knows — so it belongs in the key whenever the key is shown at all.
  if (items.length) items.push({ token: "--accent", label: "En construction" });

  el.legend.hidden = !items.length;
  el.legend.innerHTML = items
    .map(
      (it) => `<span class="legend-item" data-hollow="${!!it.hollow}" style="--mark: var(${it.token})">
        <span class="legend-dot"></span>${escapeHTML(it.label)}</span>`
    )
    .join("");
}

// ---- a build in detail ----
//
// The pill says how far; this says of what. A build with dependencies is a list
// of steps, each writing something that is on screen somewhere, so the panel is
// also a way of moving around the flow: clicking a step goes to what it writes.
//
// It updates under you rather than being a snapshot, because a job that has
// moved on since you opened it is the one thing this panel must not show.

const JOB_MODES = {
  NON_RECURSIVE_FORCED_BUILD: "cet objet seul",
  RECURSIVE_BUILD: "ce qui manque en amont",
  RECURSIVE_FORCED_BUILD: "tout l'amont",
};

function openJobPanel(jobID) {
  state.openJob = jobID;
  renderJobPanel();
}

function closeJobPanel() {
  state.openJob = null;
  el.jobPanel.hidden = true;
}

function actState(a) {
  if (a.failed) return "failed";
  if (a.done) return "done";
  return a.state === "RUNNING" ? "running" : "waiting";
}

// ---- the shape of a build ----
//
// DSS hands back a job's activities as a map and this client sorts them by id,
// which is alphabetical and therefore says nothing about what ran when. The
// order is not missing, though: it is already on screen. Every activity writes
// an object in the flow, and the flow is precisely the record of what has to be
// written before what. So the execution DAG is not fetched from anywhere — it
// is recovered, by joining the job's targets along the paths the flow already
// draws between them.
//
// The one thing that has to be got right is which objects lie *between* two
// steps. A job builds datasets; the recipes that do the building sit between
// them and are not activities of their own. Leaving them out would drop every
// other node of the DAG, so they are collected on the way through.

function jobGraph(job) {
  // Only answerable against the flow the job ran on: the ids in a job for
  // another project mean nothing here, and guessing would be worse than a list.
  if (!job || job.project !== state.project || !state.flow) return null;
  const acts = job.activities || [];
  if (!acts.length) return null;

  // An activity whose target this flow does not hold cannot be placed. It is
  // kept aside rather than dropped — it ran, and the panel still has to say so.
  const byTarget = new Map();
  const loose = [];
  for (const a of acts) {
    if (a.target && state.nodeById.has(a.target) && !byTarget.has(a.target)) byTarget.set(a.target, a);
    else loose.push(a);
  }
  if (!byTarget.size) return null;
  const steps = new Set(byTarget.keys());

  // Everything the build feeds off, which is the only part of the project that
  // can lie between two of its steps. Without this the forward walk below would
  // tour the whole downstream flow from every target it starts at.
  const upstream = new Set(steps);
  const rising = [...steps];
  while (rising.length) {
    for (const p of state.adj.up.get(rising.pop()) || []) {
      if (upstream.has(p)) continue;
      upstream.add(p);
      rising.push(p);
    }
  }

  // Contract: walk forward from each step until the next steps are reached, and
  // keep what was walked over. A node reached here is in upstream, so it has a
  // path to some step, and it was reached from this one — it is on the way.
  const next = new Map();
  const between = new Set();
  for (const from of steps) {
    const found = new Set();
    const seen = new Set([from]);
    const stack = [from];
    while (stack.length) {
      for (const to of state.adj.down.get(stack.pop()) || []) {
        if (seen.has(to)) continue;
        seen.add(to);
        if (steps.has(to)) { found.add(to); continue; }
        if (!upstream.has(to)) continue;
        between.add(to);
        stack.push(to);
      }
    }
    next.set(from, [...found]);
  }

  // Longest path, so a step waits for the last of the things it depends on
  // rather than the first. Steps sharing a depth are the ones that can run
  // together, which is what makes the grouping worth showing.
  const waiting = new Map([...steps].map((id) => [id, 0]));
  for (const outs of next.values()) for (const to of outs) waiting.set(to, waiting.get(to) + 1);
  const depth = new Map();
  const ready = [...steps].filter((id) => !waiting.get(id));
  for (const id of ready) depth.set(id, 0);
  for (let i = 0; i < ready.length; i++) {
    const id = ready[i];
    for (const to of next.get(id) || []) {
      depth.set(to, Math.max(depth.get(to) ?? 0, depth.get(id) + 1));
      waiting.set(to, waiting.get(to) - 1);
      if (!waiting.get(to)) ready.push(to);
    }
  }
  // A flow is acyclic, but this one was rebuilt from a payload rather than
  // trusted. Anything the sweep could not place goes last instead of vanishing.
  let deepest = 0;
  for (const d of depth.values()) deepest = Math.max(deepest, d);
  for (const id of steps) if (!depth.has(id)) depth.set(id, deepest + 1);

  const stages = [];
  for (const [id, d] of depth) (stages[d] ||= []).push(byTarget.get(id));
  for (const stage of stages) {
    if (stage) stage.sort((a, b) => (a.target || "").localeCompare(b.target || ""));
  }

  return { stages: stages.filter(Boolean), loose, nodes: new Set([...steps, ...between]) };
}

function renderJobPanel() {
  const job = state.jobs.find((j) => j.id === state.openJob);
  if (!job) {
    closeJobPanel();
    return;
  }
  el.jobPanel.hidden = false;
  el.jobTitle.innerHTML = job.targets.map((ref) => softBreak(objectLabel(job, ref))).join(", ");

  const fields = [
    ["État", jobState(job)],
    ["Portée", JOB_MODES[job.mode] || job.mode],
    ["Lancé", since(job.at)],
  ];
  // Shown rather than swallowed: when this window cannot follow a build, the
  // reason is the only thing that leads anywhere.
  if (job.error) fields.push(["Suivi", job.error]);
  if (job.total) fields.push(["Étapes", `${job.finished}/${job.total}`]);
  // Named, not just counted. A build writes several objects at once and which
  // ones they are is the question the canvas answers by lighting them — this is
  // the same answer for whoever is reading the panel rather than the flow.
  const now = job.done ? [] : writing(job);
  if (now.length) fields.push(["En cours", now.map((ref) => objectLabel(job, ref)).join(", ")]);
  el.jobFields.innerHTML = fields
    .map(([k, v]) => `<div><dt>${escapeHTML(k)}</dt><dd>${softBreak(v)}</dd></div>`)
    .join("");

  renderJobFailure(job);

  // Offered once the job has stopped. Relaunching one that is still running
  // would put two builds of the same objects on the instance at once, which is
  // never what "retry" means.
  el.jobRetry.hidden = !job.done;
  el.jobRetry.disabled = false;

  const pct = job.total ? Math.round((job.finished / job.total) * 100) : job.done ? 100 : 0;
  el.jobBarFill.style.width = `${pct}%`;
  el.jobPanel.dataset.state = job.done ? (job.failed ? "failed" : "done") : "running";

  const acts = job.activities || [];
  el.jobActsCount.textContent = acts.length ? String(acts.length) : "";

  // In order when the order can be recovered, in the order DSS sent otherwise.
  // The fallback is not a lesser version of the same thing: a list with no
  // stage headings does not claim an order it cannot vouch for.
  const dag = jobGraph(job);
  el.jobActs.innerHTML = !acts.length
    ? `<li class="jobs-empty">${escapeHTML(job.note || "L'instance ne détaille pas les étapes de ce job.")}</li>`
    : dag
      ? dag.stages.map((stage, i) => stageHTML(stage, i, job)).join("") +
        dag.loose.map((a) => actHTML(a, job)).join("")
      : acts.map((a) => actHTML(a, job)).join("");
  // Steps that do not say what they write are followed all the same, but they
  // cannot be lit on the flow — said under the list rather than left to look
  // like a build running over nothing.
  if (acts.length && job.note) {
    el.jobActs.innerHTML += `<li class="jobs-empty">${escapeHTML(job.note)}</li>`;
  }

  // Shown only once there is a DAG to show, and only while the job is on a flow
  // that holds it.
  el.jobIsolate.hidden = !dag;
  el.jobOpen.href = jobURL(job);
}

// renderJobFailure says why a failed job failed, and where that answer came
// from: DSS's own message for the step, or a line of its log picked because it
// reads as an error — which is a reading, and is labelled as one.
function renderJobFailure(job) {
  const f = job.failed ? job.failure : null;
  el.jobFailure.hidden = !job.failed;
  if (!job.failed) return;
  if (!f) {
    // An instance whose poll answered before the server could read anything:
    // still a failure, and still said.
    el.jobFailureStep.textContent = "";
    el.jobFailureMsg.textContent = "DSS n'a pas dit pourquoi ce build a échoué.";
    el.jobFailureSrc.textContent = "";
    el.jobFailureLog.hidden = true;
    return;
  }
  el.jobFailureStep.textContent = f.target ? `· ${objectLabel(job, flowRef(job, f.target))}` : "";
  el.jobFailureMsg.innerHTML = softBreak(f.message || f.note || "DSS n'a pas dit pourquoi ce build a échoué.");
  el.jobFailureMsg.classList.toggle("quiet", !f.message);
  el.jobFailureSrc.textContent = f.source === "job"
    ? "Message de DSS pour cette étape"
    : f.source === "log"
    ? "Dernière ligne du log qui ressemble à une erreur"
    : "";
  el.jobFailureLog.hidden = !(f.log && f.log.length);
  el.jobFailureLog.textContent = (f.log || []).join("\n");
  // The end of a log is what explains it; opened at the top, the box showed
  // the lines leading up to the error and hid the error.
  el.jobFailureLog.scrollTop = el.jobFailureLog.scrollHeight;
}

function stageHTML(stage, i, job) {
  const together = stage.length > 1
    ? `<span class="job-stage-par">${stage.length} en parallèle</span>`
    : "";
  // The wave being written right now is called out, because "3 en parallèle" is
  // a fact about the plan and this is a fact about the moment.
  const live = stage.some((a) => actState(a) === "running");
  return `<li class="job-stage" data-live="${live}"><span>Étape ${i + 1}</span>${together}</li>` +
    stage.map((a) => actHTML(a, job)).join("");
}

// Object ids are names, and names repeat between projects: without the project
// guard a step of one project's build would click through to a lookalike here.
function actHTML(a, job) {
  const name = a.target ? objectLabel(job, a.target) : a.id;
  const known = a.target && job.project === state.project && state.nodeById.has(a.target);
  return `<li class="job-act${known ? "" : " job-act-missing"}" data-state="${actState(a)}"
              data-target="${escapeHTML(a.target || "")}" title="${escapeHTML(a.id)}">
    <span class="job-act-dot"></span>
    <span class="job-act-name">${softBreak(name)}</span>
  </li>`;
}

el.jobClose.addEventListener("click", closeJobPanel);

// retryJob runs the same build again: the same objects, the same scope, on the
// same project — which is the whole point, and why the objects come from what
// was asked for rather than from what the failed job managed to write.
async function retryJob(id) {
  const job = state.jobs.find((j) => j.id === id);
  if (!job) return;
  const objects = job.refs?.length ? job.refs : job.targets;
  if (!objects?.length) {
    toast("Ce build ne dit pas sur quoi il portait : relancez-le depuis l'objet.");
    return;
  }
  el.jobRetry.disabled = true;
  try {
    const res = await apiPost("/api/build", {
      instance: job.instance,
      project: job.project,
      objects,
      mode: job.mode,
    });
    const again = {
      id: res.jobId,
      instance: job.instance,
      project: job.project,
      mode: job.mode,
      refs: objects,
      targets: res.targets || job.targets,
      state: "RUNNING",
      done: false,
      failed: false,
      at: Date.now(),
    };
    state.jobs.unshift(again);
    renderJobs();
    openJobPanel(again.id);
    toast(`Build relancé : ${again.targets.map((ref) => objectLabel(again, ref)).join(", ")}`);
    watchJob(again);
  } catch (err) {
    el.jobRetry.disabled = false;
    toast(err.message);
  }
}

el.jobRetry.addEventListener("click", () => retryJob(state.openJob));
el.jobIsolate.addEventListener("click", () => {
  const job = state.jobs.find((j) => j.id === state.openJob);
  if (job) isolateJob(job);
});

// A step writes something, and that something is on the canvas.
el.jobActs.addEventListener("click", (e) => {
  const item = e.target.closest(".job-act");
  if (!item || item.classList.contains("job-act-missing")) return;
  morph(() => {
    view.select(item.dataset.target);
    view.centerOn(state.nodeById.get(item.dataset.target), Math.max(view.scale, 0.6));
  });
});

closeOnOutside({
  isOpen: () => !el.jobsPanel.hidden,
  inside: ".jobs-wrap",
  close: () => setJobsPanel(false),
});

// ---- context menu ----
//
// Every action here already exists in the inspector. The menu is about reaching
// them where the object is, rather than across the window — which on a flow you
// are reading left to right is most of the distance there is.
//
// One thing is deliberately absent: the build that rebuilds everything upstream
// whether it needs it or not. It is the only action in this window that can run
// for hours, and in the inspector it arms before it runs. There is nowhere to
// arm in a menu, and an hour of cluster time should not be one click from a
// right-click.

// The button the menu hangs from, when it hangs from one: it opens out of it and
// folds back into it. A menu at a point on the canvas has no such button.
// menuGen tells a fold that was asked for from one opened since — the fold runs
// a frame late, and must not close the menu that replaced it.
let menuFrom = null;
let menuGen = 0;

function closeMenu(animate = true) {
  const gen = ++menuGen;
  const origin = menuFrom;
  const from = animate ? origin : null;
  menuFrom = null;
  const hide = () => {
    // Whatever supersedes this fold, the island it came from is not hidden by it.
    origin?.classList.remove("pop-open");
    if (origin) origin.style.minWidth = "";
    if (gen !== menuGen) return;
    el.menu.hidden = true;
    el.menu.innerHTML = "";
  };
  if (from) morphPop(from, el.menu, false, hide);
  else hide();
  view.release();
}

function isMenuOpen() {
  return !el.menu.hidden;
}

function menuItems({ node, zone }) {
  // On a card of the selection, the menu is about the selection: the one
  // right-clicked is how it was reached, not what it is about.
  if (node && isMultiOpen() && multiIds().includes(node.id)) {
    const n = multiIds().length;
    const datasets = multiIds().filter((id) => {
      const m = state.nodeById.get(id);
      return m && m.kind === "dataset" && !m.foreign;
    }).length;
    return [
      { head: `${n} objets sélectionnés` },
      // Reading all of them at once: the recipe a selection of tables asks for
      // is the one that joins or stacks them.
      ...(datasets
        ? [{ label: datasets > 1 ? `Nouvelle recipe sur ces ${datasets} datasets` : "Nouvelle recipe sur ce dataset", hint: "N", run: () => compose("recipe") }]
        : []),
      { label: "Construire ce qui manque…", hint: "⇧B", run: () => buildMulti("RECURSIVE_BUILD") },
      { label: "Changer de zone…", run: () => focusMultiZone() },
      { label: "Vider la sélection", hint: "Échap", run: () => setSelection([]) },
      { sep: true },
      { label: `Supprimer les ${n}…`, hint: "Suppr", danger: true, run: () => deleteMulti() },
    ];
  }
  if (node) {
    const [canBuild, why] = buildability(node);
    // The right-click selects nothing, so an entry that acts on the selection
    // selects its card first — only then, and only for those: copying a name
    // should not open the inspector any more than the right-click should.
    const on = (fn) => () => {
      if (view.selected?.id !== node.id) view.select(node.id);
      fn();
    };
    return [
      { head: node.name },
      { label: "Cadrer le lineage", hint: "L", run: on(() => showLineage()) },
      {
        label: "Isoler le lineage",
        hint: "I",
        run: on(() => {
          showLineage();
          enterIsolation();
        }),
      },
      { sep: true },
      {
        label: "Construire cet objet",
        hint: "B",
        disabled: !canBuild,
        title: why,
        run: on(() => runBuild("NON_RECURSIVE_FORCED_BUILD", node)),
      },
      {
        label: "Construire ce qui manque",
        hint: "⇧B",
        disabled: !canBuild,
        title: why,
        run: on(() => runBuild("RECURSIVE_BUILD", node)),
      },
      // The widest one is in the menu too, and it still arms rather than
      // running: the ellipsis says a confirmation follows, and the confirming
      // press lands on the panel's button, where what is about to happen is
      // written out. A menu entry that started hours of compute on one click,
      // right under the two cheap ones, would be the easiest mistake here.
      {
        label: "Tout reconstruire en amont…",
        hint: "⌥B",
        disabled: !canBuild,
        title: why,
        run: on(() => forcedBuildSelected()),
      },
      { sep: true },
      // What only makes sense for this kind of object is left out on the
      // others rather than greyed: a recipe's menu with three dataset entries
      // in it reads as three things the recipe cannot do yet. The palette
      // already offers per kind, and the two should agree.
      ...(node.kind === "recipe"
        ? [{ label: "Éditer le code", hint: "E", run: on(() => editSelected()) }]
        : []),
      ...(node.kind === "dataset" && !node.foreign
        ? [
            { label: "Réglages du dataset", hint: "S", run: on(() => settingsForSelected()) },
            { label: "Premières lignes", hint: "D", run: on(() => settingsForSelected({ data: true })) },
            // Only for a table the console can name: one entry, and the reason
            // it cannot, if there is one, is said by the console itself.
            ...(node.subType === "Snowflake"
              ? [{ label: "Interroger…", run: () => queryTable(node.name) }]
              : []),
            // Creating, from the object it would read.
            { label: "Nouvelle recipe à partir d'ici", hint: "N", run: on(() => compose("recipe")) },
          ]
        : []),
      // One entry, not a list. The zones of a real project are a dozen lines,
      // and a right-click that answers with a dozen lines is a right-click you
      // have to read — while the thing it was opened for is two entries above.
      // So the menu points at the control instead of reproducing it. An object
      // of another project is not in this flow's zones to move.
      ...(node.foreign ? [] : [{ label: "Changer de zone…", run: on(() => focusZone()) }]),
      // One entry, not a list: when several scenarios build the object, it
      // opens the first and the panel shows the others.
      ...(scenariosBuilding(node.id).length
        ? [{
            label: `Voir le scénario ${scenariosBuilding(node.id)[0]}`,
            run: () => openScenario(scenariosBuilding(node.id)[0]),
          }]
        : []),
      { label: "Ouvrir dans DSS", run: () => window.open(dssURL(node), "_blank", "noopener") },
      { label: "Copier le nom", run: () => copyText(node.name) },
      // A line for a terminal or a message: `dku flow` opens on the object.
      ...(node.foreign ? [] : [{ label: "Copier le lien dku", run: () => copyText(linkTo(node)) }]),
      // Last, and on its own: the one entry here that destroys something should
      // not sit between two it could be mistaken for. It opens the panel rather
      // than deleting — there is nowhere to arm in a menu. Another project's
      // object is not this project's to delete.
      ...(node.foreign
        ? []
        : [
            { sep: true },
            { label: "Supprimer…", hint: "Suppr", danger: true, run: on(() => deleteSelected()) },
          ]),
    ];
  }
  if (zone) {
    const editable = (state.flow?.zones || []).some((z) => z.id === zone.id);
    const items = [
      { head: zone.name || "Zone par défaut" },
      { label: "Modifier la zone…", disabled: !editable, run: () => editZone(zone) },
      { label: "Sélectionner ses objets", run: () => setSelection(zoneMembers(zone.id).map((n) => n.id)) },
      { label: "Ouvrir la zone", run: () => view.openZone(zone) },
      { label: "Voir tout le projet", hint: "F", run: () => view.fit() },
    ];
    // Pressed on the empty part of a zone in the flow, the menu keeps what it
    // offers on the empty canvas: on a zoned project that is nearly all of it.
    if (!view.zoneMode) {
      items.push({ sep: true },
        { label: "Nouvelle recipe", hint: "N", run: () => compose("recipe") },
        { label: "Nouveau dataset", hint: "⇧N", run: () => compose("dataset") });
    }
    return items;
  }
  return [
    { label: "Nouvelle recipe", hint: "N", run: () => compose("recipe") },
    { label: "Nouveau dataset", hint: "⇧N", run: () => compose("dataset") },
    { sep: true },
    { label: "Ajuster la vue", hint: "F", run: () => view.fit() },
    { label: "Rafraîchir le flow", hint: "R", run: () => state.project && loadFlow(state.project, { refresh: true }) },
    { label: "Variables du projet", hint: "V", run: () => openProjectVariables() },
  ];
}

function openMenu(target) {
  // A caller may bring its own entries. The menu is a way of putting a short
  // list of actions at a point on the screen; what those actions are is not
  // always a question about an object.
  const items = target.items || menuItems(target);
  el.menu.innerHTML = items
    .map((it, i) => {
      if (it.sep) return `<div class="menu-sep"></div>`;
      if (it.head) return `<div class="menu-head">${escapeHTML(it.head)}</div>`;
      const hint = it.hint ? `<kbd class="kbd-hint">${escapeHTML(it.hint)}</kbd>` : "";
      return `<button class="menu-item${it.danger ? " menu-item-danger" : ""}" type="button" role="menuitem" data-i="${i}"
        ${it.disabled ? "disabled" : ""} title="${escapeHTML(it.title || "")}">
        <span>${escapeHTML(it.label)}</span>${hint}</button>`;
    })
    .join("");

  // Placed at the pointer, then pulled back inside the window: a menu that
  // opens half off the screen is worse than one that opens slightly beside
  // where you clicked.
  const gen = ++menuGen;
  menuFrom = target.from ? islandOf(target.from) : null;
  const show = () => {
    if (gen !== menuGen) return;
    // A menu from a button takes the place of its island and is at least as
    // wide; one at a point on the canvas goes where it was asked.
    el.menu.style.minWidth = "";
    el.menu.hidden = false;
    el.menu.style.left = "0px";
    el.menu.style.top = "0px";
    let box = el.menu.getBoundingClientRect();
    let place = target;
    if (menuFrom) {
      // The island grows to the menu's width, so that nothing beside it is
      // covered: the menu is what the island has become, not a lid over it.
      menuFrom.style.minWidth = `${Math.ceil(box.width)}px`;
      place = menuFrom.getBoundingClientRect();
      el.menu.style.minWidth = `${Math.max(Math.ceil(box.width), place.width)}px`;
      box = el.menu.getBoundingClientRect();
      place = { x: place.left, y: place.top };
    }
    const x = Math.min(place.x, window.innerWidth - box.width - 8);
    const y = Math.min(place.y, window.innerHeight - box.height - 8);
    el.menu.style.left = `${Math.max(8, x)}px`;
    el.menu.style.top = `${Math.max(8, y)}px`;
  };
  if (menuFrom) morphPop(menuFrom, el.menu, true, show);
  else show();

  el.menu.onclick = (e) => {
    const btn = e.target.closest(".menu-item");
    if (!btn || btn.disabled) return;
    closeMenu(false);
    morph(() => items[Number(btn.dataset.i)].run());
  };
}

view.on("menu", openMenu);

// Anything that moves the world under the menu closes it: it is anchored to a
// point on the screen, and that point stops meaning what it meant. Losing focus
// is not one of those things — and listening for it closes the menu before it
// has been seen, since a right click takes focus on its way in.
//
// A press inside the menu is spared, and that exemption is the whole of the
// thing working. The listener captures, so it runs before the click it is about
// to make impossible: closing tears the buttons out of the document, and the
// click then lands on nothing. The menu would shut with nothing having happened.
for (const event of ["wheel", "resize"]) {
  window.addEventListener(event, () => { if (isMenuOpen()) closeMenu(); }, true);
}
window.addEventListener("pointerdown", (e) => {
  if (isMenuOpen() && !(e.target instanceof Element && e.target.closest("#menu"))) closeMenu();
}, true);

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast(`Copié : ${text}`);
  } catch {
    toast("Copie impossible dans ce navigateur.");
  }
}

// ---- inspector ----

view.on("select", (node) => {
  if (isZonePanelOpen()) {
    closeZonePanel();
    view.setZoneSelection([]);
  }
  // A click on one card, or on nothing, is a selection of one or none: the
  // selection of several ends there, as it does in any editor.
  if (isMultiOpen()) {
    hideMulti();
    view.setMulti([]);
  }
  // The storage panel is about that set, and goes with it.
  if (isStorageOpen()) closeStoragePanel();
  if (!node) { closeInspector(); return; }

  // L'inspecteur montre peut-être un scénario : le rendre à son autre contenu
  // avant de le remplir, sinon les champs de l'objet seraient écrits sous une
  // liste d'étapes restée à l'écran.
  closeScenario();
  el.inspector.hidden = false;
  el.inspRun.hidden = true;
  el.inspKind.textContent = node.kind.replace(/_/g, " ");
  el.inspKind.style.setProperty("--badge-color", nodeColor(node.kind));
  // innerHTML plutôt que textContent : le nom porte ses points de coupure.
  el.inspName.innerHTML = softBreak(node.name);

  renderInspectorFields(node);

  el.inspOpen.href = dssURL(node);
  el.inspEdit.hidden = node.kind !== "recipe";
  el.inspSettings.hidden = node.kind !== "dataset" || !!node.foreign;
  el.inspDelete.hidden = !!node.foreign;
  renderZoneBox(node);
  renderInputsBox(node);
  renderBuild(node);
  renderColumnList(node);

  // The lineage comes with the selection. It does not reframe the view and says
  // nothing in the toast: you clicked something you could see, and you should
  // still be looking at it — both of those belong to the explicit ask, not to
  // every click.
  //
  // Except on a card the column's trail crosses: reading a trail is clicking
  // along it — a recipe to open its code, a dataset to see its columns — and a
  // lineage that took the flow at the first click would end the reading at the
  // first card.
  const onTrail = state.columnLineage && !state.columnLineage.loading && view.trail?.has(node.id);
  if (state.jobView) {
    clearLineage();
  } else if (onTrail) {
    state.lineage = null;
  } else {
    state.columnLineage = null;
    state.critical = null;
    state.lineage = { id: node.id };
    state.filter = null;
    state.columnSearch = null;
    state.scenarioLit = null;
    view.setMatches(walkLineage(node.id), { origins: [node.id] });
  }
  // Unconditionally: with no lineage lit (a build is on the flow), clearLineage
  // has nothing to do and returns early, and the pill still has to hear that
  // something is selected — isolating walks a lineage on demand.
  renderPill();
});

// ---- les champs de l'inspecteur ----

// Ce qui se lit d'un objet, et pas ce qui se voit sur le canvas.
//
// Il y avait « Niveau », « Amont » et « Aval » : trois faits sur la *place* de
// l'objet dans la mise en page, qu'un coup d'œil au flow donne déjà, et qui
// tenaient la place de ce qu'on ne peut pas voir — où la table est vraiment, si
// DSS en possède les données, à quoi elle sert.
//
// Rendered once, from what is already in hand: the definition comes with the
// flow, and the metrics and build history are read for the whole project right
// after it (see loadDetails). The panel used to read them on each selection and
// grow its last lines a moment after opening, on every new object.
function renderInspectorFields(node) {
  const fields = [];
  // L'identifiant n'est répété que lorsqu'il dit autre chose que le titre —
  // pour un objet d'un autre projet, il porte la clé de projet devant. Sur un
  // objet d'ici les deux sont le même mot, et la ligne ne faisait que voler
  // deux lignes de hauteur à un nom de trente-cinq caractères.
  if (node.id !== node.name) fields.push(["Identifiant", node.id]);
  if (node.subType) fields.push(["Type", node.subType]);
  if (node.foreign) fields.push(["Projet", node.foreign]);

  for (const row of datasetFields(node)) fields.push(row);

  const read = detailsOf(node.id);
  const timing = read?.timing || null;
  const metrics = read?.metrics || null;
  if (node.state) {
    fields.push(["État", STATE_WORDS[node.state] || node.state]);
  } else if (node.kind !== "recipe" && state.flow && !state.flowHasStates) {
    // Dit, plutôt que laissé absent. Une ligne qui disparaît se lit « rien à
    // signaler », et ce n'est pas ce qui se passe : sur l'instance sondée, le
    // graphe de flow ne porte aucun état et les trois endpoints qui pourraient
    // le rendre répondent 404. C'est un fait sur l'instance, pas sur l'objet.
    fields.push(["État", "non rendu par cette instance", "note"]);
  }
  // La date *et* le temps écoulé. « il y a 3 h » se lit d'un coup et ne se
  // compare à rien ; « 28/09 14:02 » se compare à l'heure du scénario qui aurait
  // dû le construire. Les deux tiennent sur une ligne.
  //
  // Trois sources pour la même question, dans l'ordre où elles méritent d'être
  // crues : la métrique que DSS a calculée sur cet objet-là, puis ce que le
  // flow porte, puis le dernier job qui l'a écrit. La première est la seule qui
  // couvre tout le projet — l'historique s'arrête aux vingt derniers builds, ce
  // qui sur un vrai projet fait trente-deux objets sur cinq cent soixante-six.
  const builtAt = (metrics && metrics.builtAt) || node.lastBuilt || (timing && timing.lastAt);
  if (builtAt) {
    const outcome = metrics && metrics.built === "failed" ? " · en échec"
      : metrics && metrics.built === "ok" ? " · réussi" : "";
    fields.push(["Dernier build", `${stamp(builtAt)} · ${since(builtAt)}${outcome}`]);
  }
  // Une seule source par ligne, jamais deux. La métrique dit la durée du
  // dernier build de cet objet ; l'historique dit celle des vingt derniers
  // builds du projet, moyenne comprise. Coller la moyenne de l'un à la dernière
  // valeur de l'autre ferait une ligne qui se contredit dès qu'ils divergent.
  if (metrics && metrics.buildMs) {
    fields.push(["Durée", humanMS(metrics.buildMs)]);
  } else if (timing && timing.lastMs) {
    const mean = timing.runs > 1
      ? ` · moy. ${humanMS(timing.meanMs)} sur ${timing.runs} builds` : "";
    fields.push(["Durée", humanMS(timing.lastMs) + mean]);
  }
  if (metrics && metrics.recordsPresent) {
    fields.push(["Lignes", metrics.records.toLocaleString("fr-FR")]);
  }
  if (metrics && metrics.warningsPresent && metrics.warnings > 0) {
    fields.push(["Avertissements", String(metrics.warnings), "note"]);
  }
  // Only in the seconds after a project opens, before the project-wide
  // reading has landed — or for good when it failed. Said, rather than lines
  // that are simply missing and would read as "never built".
  if (!state.details && state.detailsOne.get(node.id) === undefined && (node.kind === "dataset" || node.kind === "recipe")) {
    fields.push(["Mesures", state.detailsError
      ? `illisibles : ${state.detailsError}` : "lecture en cours…", "note"]);
    if (!state.detailsError) askDetails(node.id);
  }
  // Qui construit ça. La question qu'on se pose en regardant une table, et une
  // ligne absente quand la réponse est « personne » serait un blanc qu'on
  // lirait comme « pas encore chargé » — elle n'apparaît donc que lorsque les
  // scénarios ont été lus.
  if (scenariosLoaded()) {
    const by = scenariosBuilding(node.id);
    if (by.length) fields.push(["Construit par", by.join(", ")]);
  }

  el.inspFields.innerHTML = fields
    .map(([k, v, kind]) => kind === "prose" || kind === "note"
      ? `<div><dt>${escapeHTML(k)}</dt><dd class="${kind}">${escapeHTML(v)}</dd></div>`
      : `<div><dt>${escapeHTML(k)}</dt><dd>${softBreak(v)}</dd></div>`)
    .join("");
}

// stamp est une date courte : le jour et l'heure, l'année seulement quand ce
// n'est pas celle-ci. Un build a lieu dans la journée ou dans la semaine, et
// l'année en toutes lettres à chaque ligne ne dirait rien de plus.
function stamp(ms) {
  const d = new Date(ms);
  const dm = `${String(d.getDate()).padStart(2, "0")}/${String(d.getMonth() + 1).padStart(2, "0")}`;
  const year = d.getFullYear() === new Date().getFullYear() ? "" : `/${String(d.getFullYear()).slice(2)}`;
  return `${dm}${year} ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// datasetFields est ce que la définition dit d'un dataset, **en résumé** : la
// connexion, et où la table est dessus. Le reste — les étiquettes, le détail du
// stockage, si DSS possède les données — est dans le panneau de réglages, qui
// est fait pour ça ; l'inspecteur répond à « c'est quoi, et où », pas à tout.
//
// Rien n'est inventé : chaque ligne vient d'un champ que l'instance a rendu, et
// une définition illisible le dit au lieu de laisser un blanc qu'on lirait
// comme « rien à signaler ».
function datasetFields(node) {
  if (node.kind !== "dataset") return [];
  const read = detailsOf(node.id);
  if (read?.unread) return [["Définition", read.unread, "note"]];
  // Worked out in Go, from the listing read with the flow — or, for an object
  // of another project, with the rest of the details.
  const lines = node.details || read?.details || [];
  return lines.map((d) => [d.label, d.value, d.kind]);
}

// loadDetails reads what the inspector shows beyond the flow, for the whole
// project, right after the flow. The server started the same reading when it
// fetched the flow, so this mostly waits for one already under way. A panel
// open on a selection when it lands is filled in; one opened after never has
// to be.
async function loadDetails(projectKey, seq) {
  state.details = null;
  state.detailsError = null;
  state.detailsOne = new Map();
  try {
    const res = await api("/api/flow/details", { instance: state.instance, project: projectKey });
    if (seq !== state.requestSeq) return;
    state.details = new Map(Object.entries(res.nodes || {}));
  } catch (err) {
    if (seq !== state.requestSeq) return;
    state.detailsError = err.message;
  }
  if (view.selected && !el.inspector.hidden) renderInspectorFields(view.selected);
}

// detailsOf is what has been read about one object: from the whole project's
// reading once it has landed, from a reading of that object alone before.
function detailsOf(id) {
  return state.details?.get(id) || state.detailsOne.get(id);
}

// askDetails reads one object's details ahead of the project's reading, for
// the inspector open on it. The server answers from what it already has, or
// reads that one dataset in front of the rest. A failure is left to the
// project's reading, which says it in the panel.
function askDetails(id) {
  if (!state.project || state.detailsOne.has(id)) return;
  const seq = state.requestSeq;
  const asked = state.detailsOne;
  asked.set(id, undefined);
  api("/api/flow/details", { instance: state.instance, project: state.project, object: id })
    .then((res) => {
      if (seq !== state.requestSeq || asked !== state.detailsOne) return;
      asked.set(id, res.nodes?.[id] || {});
      if (view.selected?.id === id && !el.inspector.hidden) renderInspectorFields(view.selected);
    }, () => {
      if (asked === state.detailsOne) asked.delete(id);
    });
}

// preloadScenarios reads the project's scenarios right after the flow, so that
// `*nom` in the palette answers at the first letter instead of starting a
// reading of every definition then. Not a refresh: a flow reloaded after a
// build or a save keeps the scenarios it already has, since none of those
// changes a scenario. What lands is what the inspector's « Construit par »
// line waits for, and a failure is kept where the palette would say it.
function preloadScenarios(seq) {
  if (scenariosLoaded()) return;
  const reading = loadScenarios();
  trackLoading("scenarios", "Scénarios", reading);
  reading.then(() => {
    if (seq !== state.requestSeq) return;
    if (view.selected && !el.inspector.hidden) renderInspectorFields(view.selected);
    refreshPalette();
  }, (err) => {
    if (seq !== state.requestSeq) return;
    state.scenariosError = `Scénarios illisibles : ${err.message}`;
    refreshPalette();
  });
}

// humanMS says a duration the way the panel and the server do.
function humanMS(ms) {
  if (!ms || ms <= 0) return "—";
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  if (ms < 3_600_000) {
    return `${Math.floor(ms / 60_000)} min ${String(Math.floor((ms % 60_000) / 1000)).padStart(2, "0")} s`;
  }
  return `${Math.floor(ms / 3_600_000)} h ${String(Math.floor((ms % 3_600_000) / 60_000)).padStart(2, "0")} min`;
}

function closeInspector() {
  closeScenario();
  closeZonePanel();
  view.setZoneSelection([]);
  if (isMultiOpen()) {
    hideMulti();
    view.setMulti([]);
  }
  el.inspector.hidden = true;
  el.inspRun.hidden = true;
  dropObjectChrome();
  el.zoneBox.hidden = true;
  el.build.hidden = true;
  el.columns.hidden = true;
  clearLineage();
  clearColumnLineage();
}

// dropObjectChrome hides what the inspector shows for flow objects outside the
// body a scenario swaps out: the action buttons sit in the shared footer, and
// the zone and multi-selection panels are siblings of that body, not inside it.
// Left alone, a scenario opened over a selected recipe kept its « Éditer le
// code » and « Supprimer » under the steps.
function dropObjectChrome() {
  el.inspEdit.hidden = true;
  el.inspSettings.hidden = true;
  el.inspDelete.hidden = true;
  if (isZonePanelOpen()) {
    closeZonePanel();
    view.setZoneSelection([]);
  }
  if (isMultiOpen()) {
    hideMulti();
    view.setMulti([]);
  }
}

// Deep links into DSS. An object of another project lives there, so the link has
// to follow it rather than 404 in the current one.
function dssURL(node) {
  const inst = state.instances.find((i) => i.name === state.instance);
  if (!inst) return "#";
  const { project, name } = addressOf(node, state.project);
  const base = inst.url.replace(/\/$/, "");
  const encoded = encodeURIComponent(name);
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

// ---- les scénarios ----

// openScenario met le scénario dans l'inspecteur, à la place du corps qui
// décrit un objet du flow. Même aside, même chrome, deux contenus : un scénario
// se lit en regardant le flow, pas dans un panneau qui le recouvre.
function openScenario(id, options = {}) {
  morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeComposer();
    closeRemovePanel();
    closeStoragePanel();
    dropObjectChrome();
    openScenarioId(id, options);
  });
}

// lightScenario met sur le flow ce qu'un scénario construit, par le même canal
// qu'un lineage : c'est la même sorte de réponse, un ensemble d'objets, et la
// pastille doit pouvoir dire lequel des deux est allumé.
function lightScenario(what) {
  const hits = new Set();
  for (const ref of what.refs || []) {
    if (state.nodeById.has(ref)) hits.add(ref);
  }
  state.lineage = null;
  state.columnLineage = null;
  state.critical = null;
  state.columnSearch = null;
  state.filter = null;
  state.scenarioLit = { ...what, count: hits.size, missing: (what.refs || []).length - hits.size };
  view.setMatches(hits);
  view.zoomToMatches();
  renderPill();
  if (state.scenarioLit.missing) {
    // Un scénario peut construire l'objet d'un autre projet, et le flow à
    // l'écran ne l'a pas. Le compte qui rétrécit sans le dire se lirait comme
    // « il en construit moins ».
    toast(`${hits.size} allumés ici sur ${(what.refs || []).length} : le reste est dans d'autres projets.`);
  }
}

function paintCoverage(coverage) {
  if (!coverage) {
    view.setCoverage(null);
    renderLegend();
    return;
  }
  const states = new Map();
  for (const ref of Object.keys(coverage.byObject || {})) states.set(ref, "covered");
  for (const ref of coverage.orphans || []) states.set(ref, "orphan");
  view.setCoverage(states);
  renderLegend();
}

// scenariosBuilding answers the question asked while looking at a table: what
// builds this. Read off the coverage the list already fetched — asking again
// per selection would be one request per click for an answer that does not move.
function scenariosBuilding(ref) {
  return scenariosLoaded()?.coverage?.byObject?.[ref] || [];
}

// ---- the palette ----
//
// Everything here is reachable from a shortcut, which is the problem: a shortcut
// is only reachable by someone who knows it exists. This is the other door, and
// it teaches the shortcuts rather than replacing them — every entry carries its
// own. It is also the only search: the objects of the flow, their columns, the
// projects of the instance and the commands all come out of the same field.
//
// The entries are rebuilt on every keystroke rather than kept, because half of
// them depend on what is selected and a palette offering to build an object that
// is no longer selected would be worse than one that offers less.

initPalette({ source: paletteEntries });

// The framing a search lands on and the C key repeats: the object centred and
// at least at reading size, so that a card found from afar is legible on arrival
// rather than a dot in the middle of the screen.
function focusNode(node) {
  if (node) view.centerOn(node, Math.max(view.scale, 1));
}

function paletteEntries({ kind, q }) {
  // Columns are read right after the flow (preloadColumns); this covers the
  // moment before they land, and a reading that failed. It is told to wait
  // rather than shown nothing, and re-read when the index lands.
  if (kind === "column") {
    if (!state.project) return { notice: "Ouvrez un projet pour chercher une colonne." };
    if (!state.columns || state.columnsFor !== columnsKey(state.project)) {
      ensureColumns().then(refreshPalette, (err) => toast(err.message, true));
      return { notice: "Lecture des schémas…" };
    }
  }

  // Scenarios are read right after the flow (preloadScenarios); this only
  // covers the seconds before that reading lands, and a project whose reading
  // was lost. Without the sigil they are searched as soon as they are there.
  if (kind === "scenario") {
    if (!state.project) return { notice: "Ouvrez un projet pour chercher un scénario." };
    if (!scenariosLoaded()) {
      // Une lecture qui a échoué est dite, pas retentée à chaque frappe : le
      // même endpoint répondrait la même erreur autant de fois qu'on tape.
      if (state.scenariosError) return { notice: state.scenariosError };
      loadScenarios().then(refreshPalette, (err) => {
        state.scenariosError = `Scénarios illisibles : ${err.message}`;
        refreshPalette();
      });
      return { notice: "Lecture des scénarios…" };
    }
    // « Aucun ne correspond » et « il n'y en a aucun » ne sont pas la même
    // réponse, et seule la seconde vaut d'arrêter de chercher. Les illisibles
    // comptent : ils existent, et ils sont dans la liste plus bas.
    const loaded = scenariosLoaded();
    if (!loaded.scenarios?.length && !loaded.lost?.length) {
      return { notice: "Ce projet n'a aucun scénario : rien n'y tourne tout seul." };
    }
  }

  // The code search is asked of the server, not of what is already loaded, and
  // a one-letter query would ask it of every recipe of the instance for an
  // answer nobody wants.
  if (kind === "code") {
    if (q.length < 2) return { notice: "Tapez au moins deux caractères à chercher dans le code." };
    runCodeSearch(q);
    const notice = codeNotice(state.codeSearch);
    if (notice) return { notice };
  }

  const node = view.selected;
  const out = [];
  const add = (label, hint, run, sub = "") =>
    out.push({ kind: "command", label, hint, run, sub, weight: 1.15 });

  // The same for a selection of several, which is then what "selected" means.
  if (isMultiOpen()) {
    const sub = `${multiIds().length} objets sélectionnés`;
    add("Construire ce qui manque…", "⇧B", () => buildMulti("RECURSIVE_BUILD"), sub);
    add("Changer de zone…", "", () => focusMultiZone(), sub);
    add("Supprimer la sélection…", "Suppr", () => deleteMulti(), sub);
    add("Vider la sélection", "Échap", () => setSelection([]), sub);
  }

  // What can be done to the selected object comes first and says which object it
  // means: the palette is opened mid-thought, and "Construire cet objet" with no
  // object named is a question rather than an answer.
  if (node) {
    const [canBuild] = buildability(node);
    if (canBuild) {
      add("Construire cet objet", "B", () => runBuild("NON_RECURSIVE_FORCED_BUILD", node), node.name);
      add("Construire ce qui manque", "⇧B", () => runBuild("RECURSIVE_BUILD", node), node.name);
      add("Tout reconstruire en amont…", "⌥B", () => forcedBuildSelected(), node.name);
    }
    if (node.kind === "recipe") add("Éditer le code", "E", () => editSelected(), node.name);
    if (node.kind === "dataset" && !node.foreign) {
      add("Réglages du dataset", "S", () => settingsForSelected(), node.name);
      add("Premières lignes", "D", () => settingsForSelected({ data: true }), node.name);
      if (node.subType === "Snowflake") add("Interroger dans la console SQL", "", () => queryTable(node.name), node.name);
      add("Nouvelle recipe à partir d'ici", "N", () => compose("recipe"), node.name);
    }
    if (!node.foreign) {
      add("Copier le lien dku", "", () => copyText(linkTo(node)), "la commande qui ouvre cet objet");
      add("Changer de zone…", "", () => focusZone(), node.name);
      add("Supprimer…", "Suppr", () => deleteSelected(), node.name);
    }
    add("Cadrer le lineage", "L", () => showLineage(), node.name);
    add("Isoler le lineage", "I", () => enterIsolation(), node.name);
    add("Ouvrir dans DSS", "", () => window.open(dssURL(node), "_blank", "noopener"), node.name);
  }

  if (state.project) {
    add("Nouveau dataset", "⇧N", () => compose("dataset"));
    add("Durées de build", "", () => showTimings());
    add("Changements récents", "H", () => showChanges());
    for (const inst of comparableInstances()) {
      add(`Comparer à ${inst.name}`, "", () => startCompare(inst.name), inst.url);
    }
    if (view.matches && view.matches.size > 1) {
      add("Sélectionner les objets allumés", "", () => selectLit(), `${view.matches.size} objets`);
    }
    if (isMultiOpen()) {
      add("Changer le stockage de la sélection", "S", () => storageMulti());
    }
    add("Rafraîchir le flow", "R", () => loadFlow(state.project, { refresh: true }));
    add("Ajuster à l'écran", "F", () => view.fit());
    add("Chercher une colonne…", ":", () => openPalette(":"));
    add("Chercher un scénario…", "*", () => openPalette("*"));
    add("Scénarios du projet", "A", () => openScenariosPanel());
    add("Variables du projet", "V", () => openProjectVariables());
    add("Console SQL", "Q", () => toggleConsole(), "écrire une requête et l'envoyer à Snowflake");
  }
  // Not gated on a project: the code search covers the instance, and it is the
  // one thing here that is worth doing before choosing where to look.
  add("Chercher dans le code…", "$", () => openPalette("$"),
      "dans les recipes de toute l'instance");
  add("Thème clair / sombre", "T", () => toggleTheme());
  add("Raccourcis clavier", "Ctrl+?", () => openShortcuts());
  add("Réglages", "Ctrl+,", () => settings.open());
  add("Accueil", "Échap", () => goHome());

  // Les scénarios du projet. Leur identifiant est dans le sous-titre plutôt que
  // sur la ligne : DSS laisse un scénario s'appeler « Build nocturne » et
  // s'identifier `BUILD_NOCTURNE`, on cherche avec l'un ou l'autre, et c'est le
  // nom qu'on lit. L'état y est aussi, ce qui rend « inactif » cherchable —
  // c'est la question qu'on se pose avant un déploiement.
  for (const s of scenariosLoaded()?.scenarios || []) {
    const trigger = (s.triggers || [])[0];
    const bits = [];
    if (s.id !== s.name) bits.push(s.id);
    if (!s.active) bits.push("inactif");
    bits.push(trigger ? (trigger.summary || trigger.type) : "sans déclencheur");
    if ((s.builds || []).length) bits.push(`${s.builds.length} objet(s)`);
    out.push({
      kind: "scenario",
      label: s.name || s.id,
      sub: bits.join(" · "),
      weight: s.active ? 1 : 0.8,
      run: () => openScenario(s.id),
    });
  }
  // Et ceux dont la définition n'a pas pu être lue. Ils existent, ils portent un
  // nom, et les taire ferait répondre « aucun scénario ne correspond » à
  // quelqu'un qui tape le nom d'un scénario qui est là.
  for (const l of scenariosLoaded()?.lost || []) {
    out.push({
      kind: "scenario",
      label: l.ref,
      sub: l.reason,
      weight: 0.7,
      run: () => openScenario(l.ref),
    });
  }

  // What the code search found. These carry their own rank: the server matched
  // inside the recipe's source, which is not on the row, so letting the palette
  // score the row against the query would rank the answer by the wrong string.
  if (kind === "code" && state.codeSearch?.res) {
    const res = state.codeSearch.res;
    const hits = res.hits || [];
    hits.forEach((hit, i) => {
      const line = hit.lines[0];
      const where = line ? `${line.n}: ${line.before}${line.match}${line.after}` : "";
      out.push({
        kind: "code",
        label: hit.ref,
        sub: hit.count > 1 ? `${hit.count} fois · ${where}` : where,
        // The server's order, kept: it ranked these, and the row is not what
        // it matched.
        rank: hits.length - i,
        // Opening the editor is the follow-through: you searched the code, so
        // the code is what you want to be looking at. It waits for the flow,
        // because reaching the object may mean loading another project first.
        run: () => revealRef(hit.ref, hit.project, hit.name).then((node) => node && editSelected(node)),
      });
    });
    // What the search does not cover, said where the search is. There is no
    // other screen that would say it.
    if (res.lost?.length) {
      out.push({
        kind: "code",
        label: `Ce que la recherche ne couvre pas · ${res.lost.length}`,
        sub: res.lost.slice(0, 2).map((l) => `${l.ref} — ${l.reason}`).join(" · "),
        rank: 0.4,
        run: () => toast(res.lost.map((l) => `${l.ref} : ${l.reason}`).join("\n"), true),
      });
    }
    if (res.matched > hits.length) {
      out.push({
        kind: "code",
        label: `${res.matched} recipes contiennent « ${q} »`,
        sub: `les ${hits.length} premières sont listées`,
        rank: 0.5,
        run: () => lightCodeHits(res),
      });
    }
    if (hits.length > 1) {
      out.push({
        kind: "code",
        pinned: true,
        label: `Allumer sur le flow les ${res.matched} recipes qui contiennent « ${q} »`,
        sub: res.progress.done ? "" : `index incomplet : ${res.progress.read} recipes sur ${res.progress.total}`,
        run: () => lightCodeHits(res),
      });
    }
  }

  // The objects of the flow on screen. Weighted just under the commands so that
  // a word matching both shows the verb first — there is one "Supprimer" and
  // there may be four hundred datasets.
  for (const n of state.flow?.nodes || []) {
    out.push({
      kind: n.kind === "recipe" ? "recipe" : "dataset",
      label: n.id,
      sub: (n.operation || n.subType || n.kind) + (n.foreign ? " · d'un autre projet" : ""),
      weight: 1,
      run: () => {
        view.select(n.id);
        focusNode(state.nodeById.get(n.id));
      },
    });
  }

  // And the query itself, left on the flow: when it matches more than one
  // object, the palette's footer offers to light them all rather than pick
  // one — the old filter field, as a part of the search that replaced it.
  // Only when a kind of object is what is being searched: a command or a
  // project is not something the flow can be filtered on.
  if (q && (kind === null || kind === "dataset" || kind === "recipe")) {
    const count = filterNodes(q, kind).size;
    if (count > 1) {
      out.push({
        pinned: true,
        label: `Allumer tout ce qui répond à « ${q} »`,
        sub: `${count} objets`,
        run: () => showFilter(q, kind),
      });
    }
  }

  // Columns, one entry per name rather than per dataset: what the flow can
  // show is the datasets a column runs through, and that is one answer for
  // `montant`, not eleven.
  if (kind === "column") {
    const datasets = new Map();
    for (const [dataset, columns] of state.columns.byDataset) {
      for (const c of columns) {
        const name = c.name || "";
        if (!name) continue;
        const key = name.toLowerCase();
        let hit = datasets.get(key);
        if (!hit) datasets.set(key, (hit = { name, type: c.type || "", in: [] }));
        hit.in.push(dataset);
      }
    }
    for (const c of datasets.values()) {
      out.push({
        kind: "column",
        label: c.name,
        sub: c.in.length === 1 ? c.in[0] : `${c.in.length} datasets`,
        weight: 1,
        // A column in one dataset has one trail to follow; in several, what
        // there is to show is where the name is.
        run: c.in.length === 1
          ? () => showColumnLineage(c.in[0], c.name, { keep: true })
          : () => showColumnSearch(c.name),
      });
    }
  }

  for (const p of state.projects) {
    out.push({
      kind: "project",
      label: p.projectKey,
      sub: p.name || "",
      weight: p.projectKey === state.project ? 0.5 : 0.9,
      run: () => loadFlow(p.projectKey),
    });
  }
  return out;
}

// The two panels whose init went out with the palette rewrite. Without them the
// editor's "Ouvrir dans DSS" led nowhere and closing it left the inspector
// hidden, and a rename or a settings save did not reload the flow it had just
// changed — all silently, because an uninitialised module still renders.
initEditor({
  dssURL,
  onClosed: returnToInspector,
  // The editor compares one recipe to another instance on its own, without a
  // flow comparison having to run. What it does not own is the instance list or
  // the menu to pick from it, so both are handed to it.
  instancesToCompare: comparableInstances,
  openInstanceMenu: openMenu,
  trailFor: trailSitesFor,
  onFollowColumn: followFromEditor,
  // The band under the code names the variables it uses; the project's own
  // panel is one click from there, and closing it comes back to the recipe.
  onOpenVariables: () => {
    const node = state.editorNode;
    openProjectVariables(node ? () => editSelected(node) : null);
  },
});

// A rename changes every id in the flow that named the dataset, and a new
// connection changes how its card is drawn — so both end in a reload rather than
// in a patched-up view. It is one request, and it is the only way the window can
// be sure it is showing the project rather than its memory of it.
initDatasetPanel({
  onDismissed: returnToInspector,
  onRenamed: (oldName, newName) => {
    toast(`${oldName} renommé en ${newName}`);
    // The reload reads the definitions again with the flow: the inspector
    // shows the new address under the new name, not the old one.
    if (state.project) loadFlow(state.project, { refresh: true });
  },
  onSaved: () => {
    if (state.project) loadFlow(state.project, { refresh: true });
  },
  // The same two things the editor needs to compare against another instance:
  // the list, and the menu to pick from it. Neither belongs to a panel about one
  // object.
  instancesToCompare: comparableInstances,
  openInstanceMenu: openMenu,
  // A column of the rows on screen can be followed from its heading.
  onFollowColumn: (target, column) => {
    if (target.project === state.project && state.nodeById.has(target.name)) {
      showColumnLineage(target.name, column, { keep: true });
    }
  },
});

function editSelected(node = view.selected, { history = false } = {}) {
  if (!node || node.kind !== "recipe") return;
  state.editorNode = node;
  morph(() => {
    closeDatasetPanel();
    closeVariablesPanel();
    closeComposer();
    el.inspector.hidden = true;
    openEditor(node, { history });
  });
}

// openProjectVariables puts the project's variables in the seat. `back` is
// what closing it returns to, when that is not the inspector.
function openProjectVariables(back = null) {
  if (!state.project) {
    toast("Ouvrez un projet d'abord.");
    return;
  }
  morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeComposer();
    closeRemovePanel();
    closeStoragePanel();
    el.inspector.hidden = true;
    openVariablesPanel({ from: back });
  });
}

initVariables({
  onDismissed: returnToInspector,
  // A recipe open behind the panel resolves its variables again when it
  // comes back; nothing else on screen shows a value.
  onSaved: () => refreshVariables(),
});

// returnToInspector gives the seat back to what a working panel was opened
// from: one object, or the selection. Every way out of the settings, the
// composer and the removal panel ends here — the cross used to leave an empty
// seat where Escape brought the inspector back.
function returnToInspector() {
  if (view.selected || isMultiOpen()) el.inspector.hidden = false;
}

// ---- creating ----
//
// The composer takes the same place as the editor and the settings panel, and
// for the same reason they take it from each other: three panels stacked over
// the same flow would leave it unclear which one the next keystroke belongs to.
//
// It opens on the selection. Asking for a recipe with a dataset selected means
// deriving from that dataset — there is no other thing it could mean — so the
// selection arrives as the first input rather than as a question.
async function compose(kind) {
  if (!state.project) {
    toast("Ouvrez un projet d'abord.");
    return;
  }
  // A selection of several composes from all its datasets at once.
  const from = isMultiOpen()
    ? multiIds().map((id) => state.nodeById.get(id)).filter(Boolean)
    : view.selected;
  // The morph goes to the panel's final shape only if the draft is in it, so
  // the draft is given a moment to arrive first. A moment and no more: a slow
  // instance should not make N feel dead, and past it the panel opens on
  // « Proposition… » and grows when the answer comes, as it did before.
  const pending = draftFor(kind, from);
  if (pending) await Promise.race([pending.catch(() => {}), new Promise((r) => setTimeout(r, 400))]);
  framePending = true;
  morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    el.inspector.hidden = true;
    openComposer({ kind, from, existing: ownDatasets(), pending });
  });
}

// The first proposal of a composition is framed, the ones that follow are not:
// it arrives with the server's draft, after the panel has opened, and every
// later one answers a keystroke or a shift-click — moving the view under
// someone typing a name or picking cards would take the canvas from them.
let framePending = false;

// ownDatasets is what the output field can name: this project's own datasets,
// each with the recipe that writes it when there is one. DSS gives a dataset
// exactly one producer, so that second half is what tells the panel, before
// anything is sent, that a name is spoken for.
function ownDatasets() {
  const flow = state.flow;
  if (!flow) return [];
  const writers = new Map();
  for (const e of flow.edges || []) {
    const from = state.nodeById.get(e.from);
    if (from && from.kind === "recipe") writers.set(e.to, from.name);
  }
  return (flow.nodes || [])
    .filter((n) => n.kind === "dataset" && !n.foreign)
    .map((n) => ({ name: n.id, writtenBy: writers.get(n.id) || "" }));
}

initComposer({
  onDismissed: returnToInspector,
  // A creation changes the shape of the flow, so the flow is fetched again
  // rather than patched: what was created has a place in a layout this window
  // has not computed. The new object is then selected, because the next thing
  // anyone does with it is look at it.
  onCreated: async (created) => {
    // Three different things can have happened, and the toast is the only place
    // they are told apart: a dataset alone, a dataset and the recipe that writes
    // it, or a recipe that writes a dataset which was already there.
    // A dataset imported from a table has its columns read from the table; when
    // that could not be done the toast says why, in the warning colour.
    toast(
      created.reused
        ? `${created.recipe} créée, elle écrit ${created.name}`
        : created.recipe
        ? `${created.name} et ${created.recipe} créés`
        : created.schemaNote
        ? `${created.name} ${created.schemaNote}`
        : created.columns
        ? `${created.name} créé · ${created.columns} colonnes lues dans la table`
        : `${created.name} créé`,
      !!created.schemaNote
    );
    view.setGhosts(null);
    await loadFlow(state.project, { refresh: true });
    view.select(created.name);
    const node = state.nodeById.get(created.name);
    if (node) view.centerOn(node);
  },
  // Every keystroke in the panel moves what the flow is showing: the ghost is
  // the proposal, and it has to be the current one to be worth drawing.
  onChanged: () => {
    view.setGhosts(composerPreview());
    if (!isComposerOpen()) framePending = false;
    else if (framePending && view.frameGhosts()) framePending = false;
  },

  // Which zone the new objects will be filed into: the flow's pick among their
  // inputs' zones (the same one it draws the ghosts in). `mixed` says the inputs
  // disagreed, so the panel can say the choice was made for them.
  zoneOf: (ids) => {
    const nodes = (ids || []).map((id) => state.nodeById.get(id)).filter(Boolean);
    const id = view.outputZone(nodes);
    if (!id) return null;
    const mixed = nodes.some((n) => (n.zone || "default") !== id);
    const zone = (view.zones || []).find((z) => z.id === id);
    return { id, mixed, name: zone ? zone.name || id : id };
  },
});

// Shift-click on the flow adds or removes an object from whichever panel is
// asking for a set — the composer's inputs, or what a deletion would take. When
// neither is open it is an ordinary click, so the gesture costs nothing the rest
// of the time.
// The card follows the pointer from card to card while a trail is up, and
// answers with nothing anywhere else: it is about one trail, and a tooltip that
// appeared over an object with nothing to say would be a tooltip in the way.
view.on("hover", (node) => {
  showTrailCard(node);
  previewNodeLineage(node);
});

// Pointing at a card draws its lineage in waves, as pointing at a zone does,
// but only as far as its zone and the shortcuts on its border: the click is
// what follows it out.
// The walk is kept per object for as long as the flow it was walked on.
const nodeReach = { adj: null, byId: new Map() };
function previewNodeLineage(node) {
  // A proxy stands in a zone that is not its object's: previewing its lineage
  // would light the other zone, which is what this preview keeps out of.
  if (!node || node.proxy || state.jobView) {
    view.setNodePreview(null);
    return;
  }
  if (nodeReach.adj !== state.adj) {
    nodeReach.adj = state.adj;
    nodeReach.byId.clear();
  }
  let ids = nodeReach.byId.get(node.id);
  if (!ids) {
    ids = walkLineage(node.id, node.zone || "");
    nodeReach.byId.set(node.id, ids);
  }
  view.setNodePreview(node, ids);
}

view.on("pick", (node) => {
  if (toggleInput(node)) {
    view.setGhosts(composerPreview());
    return;
  }
  if (toggleTarget(node)) {
    view.setDoomed(removePreview());
    return;
  }
  if (toggleStorageTarget(node)) return;
  if (!node) return;
  // Otherwise shift-click builds a selection of several, starting from the
  // one already selected: selecting a card and then shift-clicking a second
  // is how anyone picks two.
  const ids = currentSelection();
  const i = ids.indexOf(node.id);
  if (i >= 0) ids.splice(i, 1);
  else ids.push(node.id);
  setSelection(ids);
});

// A shift-drag boxes cards. While a deletion is being prepared the box feeds
// it, as a shift-click does; otherwise it joins the selection.
view.on("marquee", (nodes) => {
  if (!nodes.length) return;
  if (addTargets(nodes)) return;
  if (addStorageTargets(nodes)) return;
  const ids = currentSelection();
  for (const n of nodes) if (!ids.includes(n.id)) ids.push(n.id);
  setSelection(ids);
});

// ---- several objects at once ----

function currentSelection() {
  if (isMultiOpen()) return multiIds();
  return view.selected ? [view.selected.id] : [];
}

// setSelection is the one way the selection changes size. Two or more is the
// multi panel; one is an ordinary selection; none is nothing selected.
function setSelection(ids) {
  if (ids.length >= 2) {
    // The panels that are about one object step aside, as they do when
    // another object is selected.
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeScenario();
    closeZonePanel();
    view.setZoneSelection([]);
    view.setMulti(ids);
    showMulti(ids);
    lightSelectionLineage(ids);
    return;
  }
  if (isMultiOpen()) {
    hideMulti();
    view.setMulti([]);
  }
  view.select(ids[0] || null);
}

// selectLit takes what the flow has lit — a filter, a lineage, a scenario's
// objects — as the selection: the way to "every dataset of this study" is to
// find them first, then act on them.
function selectLit() {
  const lit = view.matches ? [...view.matches].filter((id) => state.nodeById.has(id)) : [];
  if (lit.length < 2) {
    toast("Allumez d'abord au moins deux objets — un filtre, un lineage, un scénario.");
    return;
  }
  setSelection(lit);
  toast(`${lit.length} objets sélectionnés`);
}

initMulti({
  nodeById: (id) => state.nodeById.get(id),
  zones: () => state.flow?.zones || [],
  colorOf: (kind) => nodeColor(kind),
  onChange: (ids) => morph(() => setSelection(ids)),
  onFocus: (id) => {
    const node = state.nodeById.get(id);
    if (node) view.centerOn(node, Math.max(view.scale, 1));
  },
  onBuild: (mode, ids) => startBuild(mode, ids),
  onCompose: () => compose("recipe"),
  onDelete: (nodes) => morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeComposer();
    el.inspector.hidden = true;
    openRemoveFor(nodes);
  }),
  onStorage: (nodes) => morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeComposer();
    closeRemovePanel();
    el.inspector.hidden = true;
    openStorageFor(nodes);
  }),
  onMoved: async (res, ids) => {
    if (res) {
      const n = res.moved.length;
      const known = (state.flow?.zones || []).find((z) => z.id === res.zone);
      toast(`${n} objet${n > 1 ? "s" : ""} déplacé${n > 1 ? "s" : ""} vers ${res.name || known?.name || res.zone}`);
    }
    // A zone change moves every zone's layout, so this is a reload; the
    // selection is carried across it by loadFlow.
    if (state.project) await loadFlow(state.project, { refresh: true });
  },
  writable: () => {
    const inst = state.instances.find((i) => i.name === state.instance);
    return inst && !inst.writable
      ? [false, `L'instance ${inst.name} est en lecture seule : ses objets se modifient depuis le nœud de design.`]
      : [true, ""];
  },
});

// ---- where datasets live ----

initStoragePanel({
  onDismissed: returnToInspector,
  // complete: every write went through, and the panel has nothing left to
  // say. Otherwise it stays, over the reloaded flow, with what was refused.
  onApplied: async (res, complete) => {
    const n = res.done;
    toast(`Stockage modifié pour ${n} dataset${n > 1 ? "s" : ""}`, !complete);
    if (complete) {
      morph(() => {
        closeStoragePanel();
        returnToInspector();
      });
    }
    if (state.project) await loadFlow(state.project, { refresh: true });
  },
});

// ---- deleting ----

function deleteSelected() {
  if (isMultiOpen()) {
    deleteMulti();
    return;
  }
  const node = view.selected;
  if (!node) {
    toast("Sélectionnez un objet à supprimer.");
    return;
  }
  morph(() => {
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeComposer();
    el.inspector.hidden = true;
    openRemovePanel(node);
  });
}

initRemovePanel({
  onDismissed: returnToInspector,
  onRemoved: async (res) => {
    const n = res.deleted.length;
    toast(`${n} objet${n > 1 ? "s" : ""} supprimé${n > 1 ? "s" : ""}${res.dropData ? ", tables comprises" : ""}`);
    view.setDoomed(null);
    view.select(null);
    if (state.project) await loadFlow(state.project, { refresh: true });
  },
  onChanged: () => view.setDoomed(removePreview()),
});

// ---- a recipe's inputs ----
//
// Read off the flow's edges, which is what the recipe declares; written by the
// server on a fresh read of the recipe. The list on screen is the flow's, so
// after a change the flow is reloaded and the list follows it.

let inputsArmed = null;
let inputsArmTimer = null;

function recipeInputs(node) {
  return (state.flow?.edges || []).filter((e) => e.to === node.id).map((e) => e.from);
}

function renderInputsBox(node) {
  const show = node && node.kind === "recipe" && !node.foreign;
  el.inputsBox.hidden = !show;
  if (!show) return;
  disarmInputs();
  const inst = state.instances.find((i) => i.name === state.instance);
  const writable = !inst || inst.writable !== false;
  const inputs = recipeInputs(node);
  el.inputsList.innerHTML = inputs.map((ref) => {
    const n = state.nodeById.get(ref);
    return `<li class="multi-item" data-ref="${escapeHTML(ref)}">
      <span class="multi-dot" style="background:${nodeColor(n?.kind || "dataset")}" aria-hidden="true"></span>
      <button class="multi-name" type="button">${softBreak(n?.name || ref)}</button>
      ${writable && inputs.length > 1 ? `<button class="btn-icon multi-drop" type="button" aria-label="Retirer ${escapeHTML(ref)} des entrées">
        <svg width="10" height="10" viewBox="0 0 12 12" aria-hidden="true">
          <path d="M3 3l6 6M9 3l-6 6" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>
        </svg>
      </button>` : ""}
    </li>`;
  }).join("");
  // Only what can be read without making a loop: not an input already, not
  // the recipe's own outputs or anything downstream of them.
  const below = downstream(node.id);
  el.inputsDatasets.innerHTML = (state.flow?.nodes || [])
    .filter((n) => n.kind === "dataset" && !inputs.includes(n.id) && !below.has(n.id))
    .map((n) => `<option value="${escapeHTML(n.id)}"></option>`).join("");
  el.inputsAdd.value = "";
  el.inputsAdd.disabled = !writable;
  el.inputsAdd.closest(".zone-row").hidden = !writable;
  setInputsNote("");
}

function downstream(id) {
  const next = new Map();
  for (const e of state.flow?.edges || []) {
    if (!next.has(e.from)) next.set(e.from, []);
    next.get(e.from).push(e.to);
  }
  const seen = new Set();
  const stack = [id];
  while (stack.length) {
    for (const m of next.get(stack.pop()) || []) {
      if (!seen.has(m)) { seen.add(m); stack.push(m); }
    }
  }
  return seen;
}

function disarmInputs() {
  inputsArmed = null;
  clearTimeout(inputsArmTimer);
  for (const li of el.inputsList.querySelectorAll(".armed")) li.classList.remove("armed");
}

function setInputsNote(text, kind = "") {
  el.inputsNote.hidden = !text;
  el.inputsNote.textContent = text;
  el.inputsNote.className = "build-note" + (kind ? " " + kind : "");
}

async function changeInputs({ add = [], remove = [] }) {
  const node = view.selected;
  if (!node) return;
  setInputsNote("Enregistrement…", "running");
  try {
    const res = await apiPost("/api/recipe/inputs", {
      instance: state.instance, project: state.project, name: node.id, add, remove,
    });
    const what = add.length ? `${add.join(", ")} ajouté aux entrées` : `${remove.join(", ")} retiré des entrées`;
    toast(`${node.name} : ${what}`);
    await loadFlow(state.project, { refresh: true });
    view.select(node.id);
    // After the reload re-rendered the box: what the write left to do.
    if (res.notes?.length) setInputsNote(res.notes.join(" "), "");
  } catch (err) {
    setInputsNote(err.message, "failed");
  }
}

el.inputsList.addEventListener("click", (e) => {
  const li = e.target.closest(".multi-item");
  if (!li) return;
  const ref = li.dataset.ref;
  if (!e.target.closest(".multi-drop")) {
    const n = state.nodeById.get(ref);
    if (n) view.centerOn(n, Math.max(view.scale, 1));
    return;
  }
  // Armed, then done: the code may well still read it.
  if (inputsArmed !== ref) {
    disarmInputs();
    inputsArmed = ref;
    li.classList.add("armed");
    setInputsNote(`Cliquer encore sur × pour retirer ${ref} des entrées de la recipe. Son code n'est pas modifié.`, "failed");
    inputsArmTimer = setTimeout(() => { disarmInputs(); setInputsNote(""); }, 6000);
    return;
  }
  disarmInputs();
  changeInputs({ remove: [ref] });
});

el.inputsAdd.addEventListener("keydown", (e) => {
  if (e.key !== "Enter") return;
  e.preventDefault();
  const ref = el.inputsAdd.value.trim();
  if (!ref) return;
  if (!state.nodeById.has(ref)) {
    setInputsNote(`${ref} n'est pas un dataset de ce flow.`, "failed");
    return;
  }
  changeInputs({ add: [ref] });
});

// ---- zones ----
//
// A zone is a partition the project's authors made on purpose, and the layout
// follows it to the letter — so an object in the wrong zone is laid out with
// work that is not its own, and the dependency that matters is demoted to a thin
// line between two boxes. Which makes this a one-gesture fix, in the place where
// the object is being looked at.

function renderZoneBox(node) {
  const zones = state.flow?.zones || [];
  const movable = node && !node.foreign;
  el.zoneBox.hidden = !movable;
  el.zoneNote.hidden = true;
  el.zoneNewRow.hidden = true;
  if (!movable) return;

  const current = node.zone || "";
  el.zoneEdit.hidden = !zones.some((z) => z.id === current);
  const options = zones
    .map((z) => `<option value="${escapeHTML(z.id)}"${z.id === current ? " selected" : ""}>${escapeHTML(z.name || z.id)}</option>`)
    .join("");
  // A project with no zones still gets the control: the first zone has to be
  // creatable from somewhere, and this is where someone is standing when they
  // decide two halves of a flow are two things.
  const none = current ? "" : `<option value="" selected>Zone par défaut</option>`;
  el.zoneSelect.innerHTML = none + options + `<option value="__new__">Nouvelle zone…</option>`;
}

async function moveToZone({ zone = "", newZone = "" }) {
  const node = view.selected;
  if (!node) return;
  el.zoneSelect.disabled = true;
  el.zoneNote.hidden = false;
  el.zoneNote.className = "build-note";
  el.zoneNote.textContent = "Déplacement…";
  try {
    const res = await apiPost("/api/zone/move", {
      instance: state.instance,
      project: state.project,
      zone,
      newZone,
      objects: [node.id],
    });
    // Named rather than identified: a zone's id is a slug nobody chose, and the
    // toast is the only confirmation this move gets.
    const known = (state.flow?.zones || []).find((z) => z.id === res.zone);
    toast(`${node.name} déplacé vers ${res.name || known?.name || res.zone}`);
    // The whole layout changes when an object changes zone — every zone is laid
    // out on its own and then placed against the others — so this is a reload,
    // not a repaint. The selection is restored on the other side.
    const keep = node.id;
    await loadFlow(state.project, { refresh: true });
    view.select(keep);
  } catch (err) {
    el.zoneNote.className = "build-note warn";
    el.zoneNote.textContent = err.message;
  } finally {
    el.zoneSelect.disabled = false;
  }
}

// ---- editing a zone ----

// zoneMembers is what a zone holds, read off the flow on screen. The default
// zone is spelled "" by the objects DSS lists in no zone and "default" by an
// instance that lists it: both are the same box.
function zoneMembers(id) {
  const nodes = state.flow?.nodes || [];
  return nodes.filter((n) => !n.foreign &&
    ((n.zone || "") === id || (id === "default" && !n.zone)));
}

function editZone(zone) {
  if (!zone) return;
  selectZones([zone.id || ""]);
}

// selectZones is the zone selection's one way in: one zone to edit, several to
// act on at once, none to close. It is to the map what setSelection is to the
// cards, and the two never hold anything at the same time — the inspector
// shows one or the other.
function selectZones(ids) {
  const boxes = state.flow?.zones || [];
  const known = [...new Set(ids)].map((id) => boxes.find((z) => (z.id || "") === id)).filter(Boolean);
  if (!known.length) {
    view.setZoneSelection([]);
    if (isZonePanelOpen()) closeInspector();
    return;
  }
  closeEditor();
  closeDatasetPanel();
  closeVariablesPanel();
  closeComposer();
  closeRemovePanel();
  closeStoragePanel();
  // Nothing selected among the cards while zones are: the inspector is about
  // the zones.
  if (view.selected || isMultiOpen()) setSelection([]);
  closeScenario();
  view.setZoneSelection(known.map((z) => z.id || ""));
  openZonePanel(known);
  lightZoneLineage(known);
}

// lightZoneLineage does for zones what a click does for a card: it lights the
// lineage of everything they hold, and
// greys the rest. On the map the map stays: the zones it reaches keep their
// strength, the links it runs along carry it, and the others recede.
function lightZoneLineage(zones, { announce = false } = {}) {
  const ids = zones.flatMap((z) => zoneMembers(z.id || "").map((n) => n.id));
  if (state.jobView || !ids.length) {
    clearLineage();
    return;
  }
  state.columnLineage = null;
  state.critical = null;
  state.filter = null;
  state.columnSearch = null;
  state.scenarioLit = null;
  state.lineage = {
    id: ids[0], ids,
    zones: zones.map((z) => z.name || "Zone par défaut"),
  };
  const count = view.setMatches(walkLineages(ids), { keepMap: true, origins: ids });
  renderPill();
  if (announce) {
    toast(`${count - ids.length} objet(s) en amont et en aval de ${zones.length > 1 ? `${zones.length} zones` : zones[0].name}`);
  }
}

function zoneSelection() {
  return isZonePanelOpen() ? openedZones() : [];
}

// Hovering a zone on the map previews what a click on it lights. The walk is
// lightZoneLineage's, kept per zone for as long as the flow it was walked on:
// the pointer crosses the same few boxes over and over.
const zoneReach = { adj: null, byZone: new Map() };
view.on("zonehover", (zone) => {
  if (!zone || state.jobView) {
    view.setZonePreview(null);
    return;
  }
  if (zoneReach.adj !== state.adj) {
    zoneReach.adj = state.adj;
    zoneReach.byZone.clear();
  }
  const id = zone.id || "";
  let ids = zoneReach.byZone.get(id);
  if (!ids) {
    ids = walkLineages(zoneMembers(id).map((n) => n.id));
    zoneReach.byZone.set(id, ids);
  }
  view.setZonePreview(zone, ids);
});

view.on("zoneselect", (zone) => selectZones(zone ? [zone.id || ""] : []));
view.on("zonepick", (zone) => {
  const ids = zoneSelection();
  const id = zone.id || "";
  const i = ids.indexOf(id);
  if (i >= 0) ids.splice(i, 1);
  else ids.push(id);
  selectZones(ids);
});
view.on("zonemarquee", (zones) => {
  const ids = zoneSelection();
  for (const z of zones) if (!ids.includes(z.id || "")) ids.push(z.id || "");
  selectZones(ids);
});

initZonePanel({
  palette: () => state.flow?.zonePalette || [],
  members: (id) => zoneMembers(id),
  editable: (id) => !!id && (state.flow?.zones || []).some((z) => z.id === id),
  writable: () => {
    const inst = state.instances.find((i) => i.name === state.instance);
    return inst && !inst.writable
      ? [false, `L'instance ${inst.name} est en lecture seule : ses zones se modifient depuis le nœud de design.`]
      : [true, ""];
  },
  // A name or a colour is drawn on the flow, and a longer name changes the
  // box's width: a reload, and the panel stays on the same zones.
  onSaved: async (res, ids) => {
    if (res.changed) {
      toast(ids.length > 1 ? `${ids.length} zones recolorées` : `Zone ${res.name} enregistrée`);
    }
    const keep = zoneSelection();
    if (state.project) await loadFlow(state.project, { refresh: true });
    selectZones(keep);
  },
  onDeleted: async (names) => {
    if (names) {
      toast(names.length > 1
        ? `${names.length} zones supprimées — leurs objets sont dans la zone par défaut`
        : `Zone ${names[0]} supprimée — ses objets sont dans la zone par défaut`);
    }
    closeInspector();
    if (state.project) await loadFlow(state.project, { refresh: true });
  },
  // What the zones hold, as a selection: moving it all elsewhere, building it
  // or deleting it is then the selection panel's work.
  onSelect: (ids) => morph(() => {
    closeZonePanel();
    view.setZoneSelection([]);
    setSelection(ids);
  }),
  onChange: (ids) => morph(() => selectZones(ids)),
});

el.zoneEdit.addEventListener("click", () => {
  const id = view.selected?.zone;
  const zone = (state.flow?.zones || []).find((z) => z.id === id);
  editZone(zone);
});

// focusZone puts the cursor on the zone control rather than opening a copy of it
// somewhere else. The inspector is where the object is already being looked at,
// and there is exactly one place in this window where an object's zone is set.
function focusZone() {
  if (isMultiOpen()) {
    focusMultiZone();
    return;
  }
  if (!view.selected || view.selected.foreign) return;
  closeEditor();
  closeDatasetPanel();
  closeVariablesPanel();
  closeComposer();
  closeRemovePanel();
  closeStoragePanel();
  el.inspector.hidden = false;
  el.zoneSelect.scrollIntoView({ block: "nearest" });
  el.zoneSelect.focus();
}

el.zoneSelect.addEventListener("change", () => {
  const value = el.zoneSelect.value;
  if (value === "__new__") {
    el.zoneNewRow.hidden = false;
    el.zoneNew.value = "";
    el.zoneNew.focus();
    return;
  }
  el.zoneNewRow.hidden = true;
  if (value === (view.selected?.zone || "")) return;
  moveToZone({ zone: value });
});

el.zoneCreate.addEventListener("click", () => {
  const name = el.zoneNew.value.trim();
  if (!name) {
    el.zoneNew.focus();
    return;
  }
  moveToZone({ newZone: name });
});
el.zoneNew.addEventListener("keydown", (e) => {
  if (e.key === "Enter") { e.preventDefault(); el.zoneCreate.click(); }
});

// The settings panel and the editor sit in the same place, so one opening closes
// the other. Two stacked panels over the same object would leave it unclear
// which of them the next keystroke belongs to.
function settingsForSelected({ data = false, history = false } = {}) {
  // Several objects: what they have in common to be set is where they live.
  if (isMultiOpen()) {
    storageMulti();
    return;
  }
  const node = view.selected;
  if (!node) {
    toast("Sélectionnez un dataset.");
    return;
  }
  if (node.kind !== "dataset") {
    toast(`${node.name} n'est pas un dataset : ses réglages ne s'ouvrent pas ici.`);
    return;
  }
  morph(() => {
    closeEditor();
    closeComposer();
    el.inspector.hidden = true;
    openDatasetPanel(node, { data, history });
  });
}

// The instance picker. Changing instance changes everything the window is about
// — the projects, the flow, and every answer computed from them — so it goes
// back to the project list rather than carrying a selection across to an
// instance where it may not exist.
el.instance.addEventListener("change", () => switchInstance());

async function switchInstance() {
  state.instance = el.instance.value;
  // Before anything can be opened against the new instance. A panel still
  // holding the old one would write a recipe to the box you just left, and a
  // design/automation pair shares project keys by construction, so the request
  // would succeed.
  setPanelContexts(null);
  // The code index was built from the other instance's recipes, and its hits
  // name projects that may not exist here.
  state.codeSearch = null;
  try {
    await loadProjects();
    state.project = null;
    state.flow = null;
    // What is on screen was about the other instance. The comparison and the
    // durations are the two that would otherwise survive the change and go on
    // answering about a pair of instances that is no longer the one selected.
    clearColumnLineage();
    clearDiff();
    clearTiming();
    clearChanges();
    closeEditor();
    closeDatasetPanel();
    closeVariablesPanel();
    closeComposer();
    closeRemovePanel();
    closeStoragePanel();
    closeInspector();
    view.setData({ nodes: [], edges: [], width: 0, height: 0 });
    document.title = "Dataiku — flow";
    el.stats.textContent = "";
    renderPill();
    goHome();
  } catch (err) {
    showOverlay("Chargement des projets impossible", err.message, { hint: err.hint, error: true });
  }
}

// The three topbar controls that go with it, and that went the same way: the
// project button opens the palette — which is the project chooser now that it
// mixes projects, objects and commands — and the two on the right do what F and
// R do, for whoever reaches for the button rather than the key.
el.fit.addEventListener("click", () => view.fit());
el.refresh.addEventListener("click", () => {
  if (state.project) loadFlow(state.project, { refresh: true });
});

el.inspEdit.addEventListener("click", () => editSelected());
el.inspSettings.addEventListener("click", () => settingsForSelected());
el.inspDelete.addEventListener("click", deleteSelected);
el.compare.addEventListener("click", openCompareMenu);
el.timingBtn.addEventListener("click", () => showTimings({ toggle: true }));
el.changesBtn.addEventListener("click", () => showChanges({ toggle: true }));

// The bar's overflow, and the rule that makes it trustworthy: it holds **exactly
// what the bar had to hide**, worked out from what is off screen at the moment
// it opens rather than from a list kept in step by hand — one that would go
// stale the first time a breakpoint moved.
//
// Each entry presses the control it stands for instead of repeating what that
// control does, so the two can never disagree. The shortcuts are spelled out
// because this is also where someone finds out there is one.
const OVERFLOW = [
  ["Comparer à une autre instance…", "", () => el.compare],
  ["Durées de build", "", () => el.timingBtn],
  ["Changements récents", "H", () => el.changesBtn],
  ["Ajuster à l'écran", "F", () => el.fit],
  ["Recharger depuis DSS", "R", () => el.refresh],
  ["Thème clair / sombre", "T", () => el.theme],
  ["Réglages", "Ctrl+,", () => $("settings-btn")],
];

el.more.addEventListener("click", () => {
  const items = OVERFLOW.filter(([, , node]) => node() && !node().offsetParent).map(
    ([label, hint, node]) => ({ label, hint, run: () => node().click() })
  );
  if (!items.length) return;
  const box = el.more.getBoundingClientRect();
  openMenu({
    // The menu pulls itself back inside the window on its own, so this only has
    // to say where it belongs: under the button it came out of.
    x: box.left,
    y: box.bottom + 6,
    items,
    from: el.more,
  });
});

el.trailPill.addEventListener("click", () => {
  el.trailPanel.hidden = !el.trailPanel.hidden;
  el.trailPill.setAttribute("aria-expanded", String(!el.trailPanel.hidden));
});
$("trail-close").addEventListener("click", () => { el.trailPanel.hidden = true; });
closeOnOutside({
  isOpen: () => !el.trailPanel.hidden,
  inside: "#trail-panel, #trail-pill",
  close: () => { el.trailPanel.hidden = true; },
});

el.theme.addEventListener("click", toggleTheme);

// No stylesheet rule reaches the canvas, so it does not follow a theme change on
// its own: it has to be told to re-read the palette and repaint.
onThemeChange(() => view.refreshColors());
onWipe((w) => view.setWipe(w));

el.inspClose.addEventListener("click", () => morph(() => view.select(null)));
el.zoomIn.addEventListener("click", () => view.zoomBy(1.25));
el.zoomOut.addEventListener("click", () => view.zoomBy(0.8));

view.on("viewport", (scale) => {
  el.zoomLevel.textContent = Math.round(scale * 100) + "%";
});

// The field in the bar is a door to the palette, and its hint names the key the
// machine actually has: ⌘ where there is one, Ctrl elsewhere.
el.searchBtn.addEventListener("click", () => openPalette());
if (/Mac|iPhone|iPad/.test(navigator.platform)) el.searchKbd.textContent = "⌘K";

// The settings sheet owns the keyboard while it is up, so its own inputs keep
// working and the flow shortcuts cannot fire behind it.
const settings = initSettings({
  onSaved: async (saved) => {
    setStartTheme(saved?.theme || "");
    try {
      await afterSettingsSaved();
    } catch (err) {
      toast(err.message, true);
    }
  },
});

// initHome runs before boot() so that boot can show the landing page. The home
// screen knows nothing about loading a flow; it hands back a project key.
// Les scénarios : la liste sous une pastille, un scénario ouvert à droite.
initScenarios({
  onOpen: (id) => openScenario(id),
  onLight: (what) => lightScenario(what),
  onCoverage: (coverage) => paintCoverage(coverage),
  onCreate: ({ from, id }) => apiPost("/api/scenario/create", {
    instance: state.instance, project: state.project, from, id, name: id,
  }),
});

initScenario({
  // Ce qu'une étape nomme, allumé sur le flow : c'est le pont entre la liste et
  // le canvas, et la seule raison de lire un scénario ici plutôt que dans DSS.
  onLight: (what) => lightScenario(what),
  onClosed: () => { if (state.scenarioLit) clearHighlight(); },
  instancesToCompare: comparableInstances,
  openInstanceMenu: openMenu,
  // Who runs this scenario, and what it sets off: read from the project's
  // listing, which is read once and shared with the panel and the palette.
  loadMap: () => loadScenarios().then((res) => res?.map || null),
  openMap: (id) => openScenarioMap(id),
});

// The right-hand slot: draggable, and known to the canvas. The panels float
// over it, so framing something in the middle of the window puts it behind
// whichever panel is open — at the exact moment one went looking for it. The
// width is handed over as a function, read at framing time; see setInsetSource.
initSlot();
initLoading();
// The flow is read once; this says when others have worked in the project since.
initStale({
  current: () => (state.project && !isHomeOpen() ? { instance: state.instance, project: state.project } : null),
  reload: () => state.project && loadFlow(state.project, { refresh: true }),
});
view.setInsetSource(slotWidth);
// The console covers the bottom the way the panels cover the right, and is
// handed over the same way: read when framing, not pushed when it opens.
view.setInsetBottomSource(consoleInset);
initConsole({
  openSettings: () => settings.open(),
  // The menu primitive, for the cells and headers of a result.
  openMenu,
});

// What is worked in closes only on the canvas: that is the one click meaning "I
// am looking at the flow now". The editor flushes what it has not saved before
// closing, so nothing is lost.
//
// Neither the composer nor the removal panel is in this: their gesture *is* a
// click on the canvas, and closing them on it would break them. Nor is the
// inspector — it already follows the selection, and an emptied selection
// closes it. Nor is the SQL console: it is written in while looking at the
// flow, to find the table a query needs, so a click there is part of using it.
// Ctrl+J, Q and Escape close it.
closeOnCanvas({ isOpen: isEditorOpen, close: () => morph(() => closeEditor()) });
// Back to the inspector, as the editor goes: the same release usually selects,
// and it then lands in the inspector already on its way instead of cutting the
// morph short.
closeOnCanvas({
  isOpen: isDatasetPanelOpen,
  close: () => morph(() => {
    closeDatasetPanel();
    closeVariablesPanel();
    returnToInspector();
  }),
});
closeOnCanvas({ isOpen: isVariablesOpen, close: () => morph(dismissVariablesPanel) });
closeOnCanvas({ isOpen: () => !el.jobPanel.hidden, close: closeJobPanel });

const home = initHome({
  onOpen: (projectKey) => loadFlow(projectKey),
  // The landing page can be reached straight from its own brand button, which
  // never goes through goHome() — so the project label has to clear here too,
  // or it would go on naming a project the canvas behind it no longer shows.
  onShow: () => {
    el.projectLabel.hidden = true;
    arrive({ home: true });
  },
});


// ---- places ----
//
// Back and forward are the browser's own (places.js); this says where a place is
// and how the window gets to one. A selection is a place, so is a project and
// so is the landing page. Anything else on screen — a panel, the lineage — is a
// view of the object and not part of where one is.

view.on("select", (node) => {
  // The foreign proxies of another project and a cut of the flow are not places
  // a bare address could name.
  if (!node || node.foreign || !state.project || state.isolated) return;
  arrive({ instance: state.instance, project: state.project, node: node.id });
});

async function restorePlace(place) {
  if (place.home) {
    if (!isHomeOpen()) goHome();
    return;
  }
  if (place.instance && place.instance !== state.instance &&
      state.instances.some((i) => i.name === place.instance && i.hasKey)) {
    el.instance.value = place.instance;
    await switchInstance();
  }
  const loaded = state.project === place.project && state.flow && !state.isolated;
  if (!loaded) {
    await openProjectFlow(place.project, place.node);
    return;
  }
  home.hide();
  if (place.node && state.nodeById.has(place.node)) {
    view.select(place.node);
    view.centerOn(place.node);
  } else if (!place.node) {
    view.select(null);
  }
}

initPlaces({ restore: restorePlace });

// linkTo is what `dku flow` opens on the object: the instance only when it is
// not the one a bare `dku flow` would use.
function linkTo(node) {
  const instance = state.instance && state.instance !== state.defaultInstance ? ` -instance ${state.instance}` : "";
  return `dku flow${instance} ${state.project}/${node.id}`;
}

// The panels that take the right-hand seat for working in. Escape pressed in
// one of their fields is for the layers, not for the field.
const WORKING_PANELS = "#editor, #dsettings, #variables, #compose, #remove, #storage";
const WALK_KEYS = { ArrowLeft: 1, ArrowRight: 1, ArrowUp: 1, ArrowDown: 1 };

// Declared in the order they used to close; see layers.js for what that now means.
defineLayers([
  { isOpen: isMenuOpen, close: () => closeMenu() },
  { isOpen: () => !el.jobsPanel.hidden, close: () => setJobsPanel(false) },
  { isOpen: () => !el.trailPanel.hidden, close: () => { el.trailPanel.hidden = true; } },
  // Before the editor: opened in the same instant, the result goes first.
  { isOpen: isEditorResultOpen, close: closeEditorResult },
  { isOpen: isEditorOpen, close: () => morph(() => closeEditor({ cancellable: true })) },
  { isOpen: isVariablesOpen, close: () => morph(dismissVariablesPanel) },
  {
    isOpen: isDatasetPanelOpen,
    close: () => morph(() => {
      closeDatasetPanel();
      closeVariablesPanel();
      returnToInspector();
    }),
  },
  // Backing out of a pending deletion has to be the easiest thing in the room.
  {
    isOpen: isRemoveOpen,
    close: () => morph(() => {
      closeRemovePanel();
      view.setDoomed(null);
      returnToInspector();
    }),
  },
  {
    isOpen: isStorageOpen,
    close: () => morph(() => {
      closeStoragePanel();
      returnToInspector();
    }),
  },
  // Closing the composer takes the ghost off the flow with it.
  {
    isOpen: isComposerOpen,
    close: () => morph(() => {
      closeComposer();
      view.setGhosts(null);
      returnToInspector();
    }),
  },
  { isOpen: isDiffPanelOpen, close: closeDiffPanel },
  { isOpen: isChangesPanelOpen, close: closeChangesPanel },
  { isOpen: isTimingPanelOpen, close: closeTimingPanel },
  { isOpen: isDiffOn, close: clearDiff },
  { isOpen: isChangesOn, close: clearChanges },
  { isOpen: isTimingOn, close: clearTiming },
  { isOpen: () => !el.jobPanel.hidden, close: closeJobPanel },
  { isOpen: isScenariosPanelOpen, close: closeScenariosPanel },
  { isOpen: isScenarioOpen, close: () => morph(closeScenario) },
  { isOpen: isCoveragePainted, close: clearCoverage },
  { isOpen: () => !!state.isolated, close: leaveIsolation },
  { isOpen: isZonePanelOpen, close: () => morph(closeInspector) },
  {
    isOpen: () => !!view.pickedZone,
    close: () => {
      view.pickedZone = null;
      view.schedule();
    },
  },
  { isOpen: isMultiOpen, close: () => morph(() => setSelection([])) },
  {
    // Not the lineage: it is the selection's, and Escape ends it by ending that.
    isOpen: () => !!(state.columnLineage || state.filter || state.columnSearch),
    close: clearHighlight,
  },
  // The selection, not the box: a working panel hides the inspector while it
  // holds the seat, and the inspector coming back must not count as opened last.
  { isOpen: () => !el.inspector.hidden || !!view.selected, close: () => morph(() => view.select(null)) },
  // Declared before the console: opened in the same instant, the result goes first.
  { isOpen: isConsoleResultOpen, close: closeConsoleResult },
  { isOpen: isConsoleOpen, close: toggleConsole },
]);

document.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === ",") {
    e.preventDefault();
    if (!isSettingsOpen()) settings.open();
    return;
  }
  // Read from the character, with the physical key as a fallback: "?" is
  // Maj+, on an AZERTY keyboard and Maj+/ on a QWERTY one. Ahead of the typing
  // guard, since the text area of the editor is where this is wanted most.
  if ((e.ctrlKey || e.metaKey) && (e.key === "?" || (e.shiftKey && e.code === "Slash"))) {
    e.preventDefault();
    toggleShortcuts();
    return;
  }
  if (isSettingsOpen() || isShortcutsOpen() || isLeaving()) return;

  // The console is written in while looking at the flow, and closed by what
  // opened it: an Escape pressed in it is not for the panels beside it, which
  // would close under the hand that was only leaving a text field. Ctrl+J is
  // its switch, before the typing guard — it is wanted most from the field.
  if (e.key === "Escape" && e.target instanceof Element && e.target.closest("#console")) return;
  if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === "j" && !isHomeOpen()) {
    e.preventDefault();
    toggleConsole();
    return;
  }

  // The palette floats over every panel, so its Escape is the topmost one: it
  // must not fall through to the editor or panel underneath and close that too.
  if (isPaletteOpen() && e.key === "Escape") {
    e.preventDefault();
    closePalette();
    return;
  }
  // Escape closes what was opened last (layers.js). It is read ahead of the
  // typing guard below because the text areas of the working panels are where
  // it is wanted most; a field anywhere else keeps its Escape for itself.
  if (e.key === "Escape") {
    const typed = e.target instanceof HTMLInputElement ||
      e.target instanceof HTMLSelectElement ||
      e.target instanceof HTMLTextAreaElement;
    if (isHomeOpen() || (typed && !e.target.closest(WORKING_PANELS))) return;
    // Held down, the key would run through every layer and out of the project;
    // the landing page is one deliberate press away, not a repeat.
    if (closeTopLayer()) e.preventDefault();
    else if (!e.repeat) goHome();
    return;
  }

  // A text area is somewhere you type: without it here, writing "refresh" in a
  // Python recipe would reload the flow six times.
  const typing = e.target instanceof HTMLInputElement ||
    e.target instanceof HTMLSelectElement ||
    e.target instanceof HTMLTextAreaElement;

  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
    e.preventDefault();
    togglePalette();
    return;
  }
  // The landing page has its own search field and its own arrow-key handling, so
  // the flow shortcuts stay out of its way — Ctrl+K above is the one exception,
  // since the palette is useful from anywhere.
  if (isHomeOpen()) return;
  if (typing) return;

  // Building, by keyboard. Read from e.code rather than e.key because Alt+B on a
  // Mac types ∫ — the physical key is the shortcut, not the character it makes.
  //
  //   B        this object and nothing else
  //   Maj+B    what has changed upstream, then this object
  //   Alt+B    everything upstream, rebuilt whether it needs it or not
  //
  // The bare key is the narrowest build, and the modifiers widen it: one more
  // key, one more amount of compute. The widest one arms rather than firing,
  // exactly as its button does — it can run for hours on a real project, and a
  // keystroke is not a decision anyone made on purpose. A second Alt+B launches it.
  // Deleting. Both keys, because they are the same key: the one at the top right
  // of a Mac keyboard is labelled delete and reports Backspace, and a shortcut
  // that only answered to the other one would be a shortcut that does not exist
  // on half the machines this runs on. Neither fires anything by itself — they
  // open the panel, where the button then has to be armed.
  if ((e.key === "Delete" || e.key === "Backspace") && !e.ctrlKey && !e.metaKey && !e.altKey) {
    e.preventDefault();
    deleteSelected();
    return;
  }

  // Creating. N is the step that follows what is selected — a recipe reading it
  // — and Maj+N is the other kind of creation, a table this project does not
  // compute. Read from e.code for the same reason the build keys are: the
  // physical key is the shortcut.
  if (e.code === "KeyN" && !e.ctrlKey && !e.metaKey && !e.altKey) {
    e.preventDefault();
    compose(e.shiftKey ? "dataset" : "recipe");
    return;
  }
  if (e.code === "KeyB" && !e.ctrlKey && !e.metaKey) {
    e.preventDefault();
    if (e.altKey) forcedBuildSelected();
    else buildSelected(e.shiftKey ? "RECURSIVE_BUILD" : "NON_RECURSIVE_FORCED_BUILD");
    return;
  }

  // Walking the flow (FlowView.walk). Not from a panel being worked in, nor
  // from anything that already took the key — a table's row cursor, a list
  // that scrolls — and not over a selection of several, which an arrow would
  // silently drop for one of them.
  if (e.key in WALK_KEYS && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey) {
    if (e.defaultPrevented || !state.project || view.multi.size) return;
    if (e.target instanceof Element && e.target.closest(`${WORKING_PANELS}, #console, .sheet, [role=dialog]`)) return;
    e.preventDefault();
    view.walk(e.key);
    return;
  }

  switch (e.key) {
    // The same door as Ctrl+K, for the hand that reaches for the key the old
    // filter field answered to.
    case "/":
      e.preventDefault();
      openPalette();
      break;
    case "f": case "F":
      view.fit();
      break;
    case "c": case "C":
      focusNode(view.selected);
      break;
    case "r": case "R":
      if (state.project) loadFlow(state.project, { refresh: true });
      break;
    case "a": case "A":
      if (state.project) openScenariosPanel();
      break;
    case "t": case "T":
      toggleTheme();
      break;
    case "l": case "L":
      if (view.selected) showLineage();
      break;
    case "e": case "E":
      editSelected();
      break;
    case "s": case "S":
      settingsForSelected();
      break;
    case "h": case "H":
      showChanges({ toggle: true });
      break;
    case "d": case "D":
      settingsForSelected({ data: true });
      break;
    case "v": case "V":
      openProjectVariables();
      break;
    case "q": case "Q":
      // The console focuses its field on opening; without this the keypress
      // that follows this keydown lands in it and types the letter.
      e.preventDefault();
      toggleConsole();
      break;
    case "i": case "I":
      if (state.isolated) leaveIsolation();
      else enterIsolation();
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
  if (hash === "#settings") return { settings: true, project: "", node: "", instance: "" };
  try {
    const place = placeOf(hash);
    if (place) return { settings: false, ...place };
  } catch {
    // A malformed escape is not worth failing the whole start over; the
    // landing page is the right place to land when we cannot tell what was
    // asked for.
  }
  return { settings: false, project: "", node: "", instance: "" };
}

// The theme is already on screen — index.html stamps it before the first paint.
// initTheme hands it to the two places a stylesheet rule cannot reach: the
// native window's title bar, and the canvas.
initTheme();

boot({ project: start.project, object: start.node, instance: start.instance });
