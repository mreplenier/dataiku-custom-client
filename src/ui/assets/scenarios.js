// What a project builds on its own.
//
// A scenario is the only thing in DSS that writes in the flow without anyone
// having asked. Hence two questions a flow alone cannot ask: what does this
// scenario build, and — the one nobody can ask today — what does no scenario
// build.
//
// The list answers the first: clicking a row lights on the flow what that
// scenario writes. The coverage answers the second by painting the whole
// flow, and its interest is not what is covered, it is what is not.
//
// And it says it as a question, not as a proof: a scenario one step of which
// could not be read may well write, every night, one of the objects this list
// calls orphans. Those scenarios are therefore named above the list, never
// folded.

import { tr } from "./i18n.js";
import { api, escapeHTML } from "./api.js";
import { closeOnOutside } from "./dismiss.js";
import { morphPop } from "./motion.js";
import { measureEm } from "./flow.js";

const $ = (id) => document.getElementById(id);

const el = {
  btn: $("scenarios-btn"),
  panel: $("scenarios-panel"),
  title: $("scenarios-title"),
  summary: $("scenarios-summary"),
  gap: $("scenarios-gap"),
  list: $("scenarios-list"),
  close: $("scenarios-close"),
  coverage: $("scenarios-coverage"),
  add: $("scenarios-add"),
  newBox: $("scenarios-new"),
  newFrom: $("scen-new-from"),
  newId: $("scen-new-id"),
  newNote: $("scen-new-note"),
  newGo: $("scen-new-go"),
  modeList: $("scenarios-mode-list"),
  modeMap: $("scenarios-mode-map"),
  map: $("scenarios-map"),
  foot: document.querySelector("#scenarios-panel .scenarios-foot"),
};

let ctx = { instance: null, project: null };
// The reading under way, shared. The palette asks for the scenarios again at
// every keystroke while it has none: without this sharing, typing six letters
// asks six times a question that reads the definition of every scenario of the
// project.
let loading = null;
let hooks = { onOpen: () => {}, onLight: () => {}, onCoverage: () => {}, onCreate: async () => null };
let current = null;
let painting = false;
// The map rather than the list, and the node picked on it: what a click lit,
// kept so that a re-render after a reload lights it again.
let mapMode = false;
let picked = null;

export function initScenarios(options = {}) {
  hooks = { ...hooks, ...options };

  // The click loads then opens. Opening without loading is what made an empty
  // panel on a project with a hundred and forty scenarios.
  el.btn.addEventListener("click", () => {
    if (!el.panel.hidden) {
      closeScenariosPanel();
      return;
    }
    openScenariosPanel();
  });
  el.close.addEventListener("click", closeScenariosPanel);
  el.modeList.addEventListener("click", () => setMapMode(false));
  el.modeMap.addEventListener("click", () => setMapMode(true));
  el.map.addEventListener("click", (e) => {
    const node = e.target.closest("[data-node]");
    if (!node) {
      pick(null);
      return;
    }
    onMapNode(node.dataset.node);
  });
  el.coverage.addEventListener("click", toggleCoverage);
  el.add.addEventListener("click", toggleNew);
  el.newGo.addEventListener("click", create);
  el.newId.addEventListener("keydown", (e) => { if (e.key === "Enter") create(); });
  el.list.addEventListener("click", (e) => {
    const row = e.target.closest("[data-scenario]");
    if (!row) return;
    const id = row.dataset.scenario;
    // Open *then* light, and the order matters: lighting frames the flow on what
    // the scenario builds, and framing before the panel was there put half the
    // objects behind it a fraction of a second later.
    hooks.onOpen(id);
    light(id);
  });
  el.gap.addEventListener("click", (e) => {
    if (e.target.closest("[data-orphans]")) lightOrphans();
  });

  // A press elsewhere closes it, like the bar's other panels. Not the wheel:
  // this list has its own scrollbar on a project with a hundred and forty
  // scenarios.
  // On the map, the inspector is part of the gesture: a box clicked opens its
  // scenario there, and reading it must not close the map it was picked on.
  closeOnOutside({
    isOpen: () => !el.panel.hidden,
    inside: "#scenarios-panel, #scenarios-btn, body.scen-map-open #inspector",
    close: closeScenariosPanel,
  });
}

export function setScenariosContext({ instance, project }) {
  const moved = ctx.project !== project || ctx.instance !== instance;
  ctx.instance = instance;
  if (project !== undefined) ctx.project = project;
  if (moved) {
    // An answer about another project has nothing to say about this one.
    current = null;
    loading = null;
    painting = false;
    closeScenariosPanel();
    el.coverage.setAttribute("aria-pressed", "false");
    el.coverage.textContent = tr("Paint the coverage", "Peindre la couverture");
  }
  // The reading itself is started by the flow load (app.js, preloadScenarios),
  // which knows when a project is really on screen.
  el.btn.hidden = !ctx.project;
}

export function isScenariosPanelOpen() {
  return !el.panel.hidden;
}

export function scenariosLoaded() {
  return current;
}

export function isCoveragePainted() {
  return painting;
}

// loadScenarios reads the project's scenarios once, and shares the reading in
// flight: the flow load starts it, and the panel, the palette and the inspector
// that ask meanwhile all wait on that one rather than each reading every
// definition again.
export async function loadScenarios({ refresh = false } = {}) {
  if (current && !refresh) return current;
  if (!ctx.project) return null;
  if (loading && !refresh) return loading;
  const project = ctx.project;
  const inflight = api("/api/scenarios", { instance: ctx.instance, project, em: String(measureEm()) })
    .then((res) => {
      // An answer about a project left in the meantime has nothing to say about the
      // one on screen.
      if (ctx.project !== project) return null;
      current = res;
      render();
      return current;
    });
  loading = inflight;
  // Only if it is still this one: a `refresh` asked during this one started
  // another, and clearing it would make it invisible to the next ones. The
  // `catch` is there for the derived chain, not for the caller, who receives
  // `inflight` and its failure.
  inflight.catch(() => {}).finally(() => { if (loading === inflight) loading = null; });
  return inflight;
}

export async function openScenariosPanel() {
  el.btn.hidden = false;
  openPanel();
  // Only when nothing is loaded yet: loadScenarios answers from `current`
  // without rendering, so a placeholder written over an already rendered list
  // stayed there on every reopen.
  if (!current) el.list.innerHTML = tr(`<li class="diff-empty">Reading the scenarios…</li>`, `<li class="diff-empty">Lecture des scénarios…</li>`);
  try {
    await loadScenarios();
  } catch (err) {
    el.list.innerHTML = `<li class="diff-empty">${escapeHTML(err.message)}</li>`;
  }
}

export function closeScenariosPanel() {
  morphPop(el.btn, el.panel, false, () => {
    el.panel.hidden = true;
    el.btn.setAttribute("aria-expanded", "false");
    document.body.classList.remove("scen-map-open");
  });
}

// openScenarioMap opens the panel on the map, with one scenario picked — the
// way in from a scenario's own dependencies in the inspector.
export async function openScenarioMap(id) {
  setMapMode(true);
  await openScenariosPanel();
  if (id && current?.map) pick(`s:${id}`);
}

// clearCoverage puts the flow back. Separate from closing the panel: the paint
// is on the canvas and outlives the list it was asked from.
export function clearCoverage() {
  if (!painting) return;
  painting = false;
  el.coverage.setAttribute("aria-pressed", "false");
  el.coverage.textContent = tr("Paint the coverage", "Peindre la couverture");
  hooks.onCoverage(null);
}

// Create offers no form when there is nothing to copy: it is an answer, not a
// box to fill in later.
function toggleNew() {
  const models = current?.scenarios || [];
  if (!models.length) {
    el.newBox.hidden = false;
    el.newFrom.innerHTML = "";
    el.newNote.textContent =
      tr("This project has no scenario: the first one is created in DSS, the next ones will follow it.", "Ce projet n'a aucun scénario : le premier se crée dans DSS, les suivants s'en inspireront.");
    el.newGo.disabled = true;
    return;
  }
  el.newBox.hidden = !el.newBox.hidden;
  if (el.newBox.hidden) return;
  el.newGo.disabled = false;
  el.newNote.textContent = "";
  el.newFrom.innerHTML = models
    .map((m) => `<option value="${escapeHTML(m.id)}">${escapeHTML(m.name || m.id)}</option>`)
    .join("");
  el.newId.value = "";
  el.newId.focus();
}

async function create() {
  const id = el.newId.value.trim();
  if (!id) {
    el.newNote.textContent = tr("Give the new scenario an id.", "Donnez un identifiant au nouveau scénario.");
    return;
  }
  el.newGo.disabled = true;
  el.newNote.textContent = tr("Creating…", "Création…");
  try {
    const res = await hooks.onCreate({ from: el.newFrom.value, id });
    el.newBox.hidden = true;
    await loadScenarios({ refresh: true });
    if (res?.id) hooks.onOpen(res.id);
  } catch (err) {
    el.newNote.textContent = err.message;
  } finally {
    el.newGo.disabled = false;
  }
}

function openPanel() {
  morphPop(el.btn, el.panel, true, () => {
    el.panel.hidden = false;
    el.btn.setAttribute("aria-expanded", "true");
    document.body.classList.toggle("scen-map-open", mapMode);
  });
}

function toggleCoverage() {
  if (painting) {
    clearCoverage();
    return;
  }
  if (!current) return;
  painting = true;
  el.coverage.setAttribute("aria-pressed", "true");
  el.coverage.textContent = tr("Stop the coverage", "Arrêter la couverture");
  hooks.onCoverage(current.coverage);
}

function light(id) {
  const scenario = (current?.scenarios || []).find((s) => s.id === id);
  if (!scenario) return;
  hooks.onLight({ kind: "scenario", id, name: scenario.name || id, refs: scenario.builds || [] });
}

function lightOrphans() {
  const orphans = current?.coverage?.orphans || [];
  hooks.onLight({ kind: "orphans", id: "", name: "", refs: orphans });
}

function render() {
  const scenarios = current.scenarios || [];
  const cov = current.coverage || { byObject: {}, orphans: [], unsure: [] };
  const active = scenarios.filter((s) => s.active).length;

  el.btn.hidden = false;
  el.title.textContent = tr(`Scenarios of ${current.project}`, `Scénarios de ${current.project}`);

  el.summary.innerHTML =
    tr(`<span><b>${active}</b> active of ${scenarios.length}</span>`, `<span><b>${active}</b> actif(s) sur ${scenarios.length}</span>`) +
    tr(`<span>${Object.keys(cov.byObject).length} objects built by a scenario</span>`, `<span>${Object.keys(cov.byObject).length} objets construits par un scénario</span>`);

  renderGap(cov, current.lost || []);

  el.coverage.hidden = scenarios.length === 0;
  renderMap();
  el.list.innerHTML = scenarios.length
    ? scenarios.map(row).join("")
    : tr(`<li class="diff-empty">This project has no scenario: nothing runs there on its own.</li>`, `<li class="diff-empty">Ce projet n'a aucun scénario : rien n'y tourne tout seul.</li>`);
}

// renderGap says what the coverage does not prove. Never folded: a reader who
// has to click to know what is missing will read the list as complete.
function renderGap(cov, lost) {
  const bits = [];
  if (cov.orphans.length) {
    bits.push(tr(`<div class="instance-lost-head">
      <button class="scen-orphans" type="button" data-orphans="1">
        ${cov.orphans.length} object(s) no active scenario builds
      </button></div>`, `<div class="instance-lost-head">
      <button class="scen-orphans" type="button" data-orphans="1">
        ${cov.orphans.length} objet(s) qu'aucun scénario actif ne construit
      </button></div>`));
  }
  if (cov.unsure.length) {
    bits.push(tr(`<div class="instance-lost-item">Subject to
      <b>${escapeHTML(cov.unsure.join(", "))}</b>: one of their steps could not be read,
      and it may write some of these objects.</div>`, `<div class="instance-lost-item">Sous réserve de
      <b>${escapeHTML(cov.unsure.join(", "))}</b> : une de leurs étapes n'a pas pu être lue,
      et elle écrit peut-être certains de ces objets.</div>`));
  }
  for (const l of lost) {
    bits.push(`<div class="instance-lost-item"><b>${escapeHTML(l.ref)}</b> — ${escapeHTML(l.reason)}</div>`);
  }
  el.gap.hidden = bits.length === 0 || mapMode;
  el.gap.innerHTML = bits.join("");
}

function row(s) {
  const trigger = (s.triggers || [])[0];
  const when = trigger ? (trigger.summary || trigger.type) : tr("No trigger", "Sans déclencheur");
  const builds = (s.builds || []).length;
  const what = builds
    ? tr(`${builds} object(s)${s.partial ? " + what could not be read" : ""}`, `${builds} objet(s)${s.partial ? " + ce qui n'a pas pu être lu" : ""}`)
    : (s.partial ? tr("nothing readable", "rien de lisible") : tr("no build", "aucune construction"));
  return `<li class="diff-item scen-row${s.active ? "" : " off"}" data-scenario="${escapeHTML(s.id)}"
             role="button" tabindex="0">
      <div class="diff-row">
        <span class="scen-dot${s.active ? "" : " off"}" aria-hidden="true"></span>
        <span class="diff-name">${escapeHTML(s.name || s.id)}</span>
        <span class="ds-count">${builds}</span>
      </div>
      <div class="diff-reason">${escapeHTML(when)} · ${escapeHTML(what)}</div>
    </li>`;
}

// ---- the map ----
//
// What sets off what between the scenarios: a step that runs another, and a
// dataset one scenario builds and another watches. Laid out in Go by the same
// layered layout as the flow; this draws the coordinates it was given, as SVG,
// because it is a few dozen boxes and not the thousands the canvas is for.

function setMapMode(on) {
  mapMode = on;
  el.modeList.setAttribute("aria-pressed", String(!on));
  el.modeMap.setAttribute("aria-pressed", String(on));
  el.panel.classList.toggle("scen-map-mode", on);
  document.body.classList.toggle("scen-map-open", on && !el.panel.hidden);
  el.map.hidden = !on;
  for (const part of [el.gap, el.list, el.foot]) part.hidden = on || (part === el.gap && !el.gap.innerHTML);
  if (on) el.newBox.hidden = true;
  if (on && current) renderMap();
}

// The words for a dependency that does not fire, and for what may be missing.
const OFF_WORDS = tr("declared but off: step disabled, trigger cut or scenario inactive", "déclaré mais éteint : étape désactivée, déclencheur coupé ou scénario inactif");

function renderMap() {
  if (!mapMode || !current) return;
  const m = current.map;
  if (!m) {
    el.map.innerHTML = `<p class="diff-empty">Carte indisponible.</p>`;
    return;
  }
  const alone = m.alone || [];
  const notes = [];
  if (alone.length) {
    notes.push(tr(`<span>${alone.length} scenario${alone.length > 1 ? "s" : ""} with no link to another — neither run,
      nor running, nor triggered by what another builds: ${alone.map(escapeHTML).join(", ")}.</span>`, `<span>${alone.length} scénario${alone.length > 1 ? "s" : ""} sans lien avec un autre — ni lancé${alone.length > 1 ? "s" : ""},
      ni lançant, ni déclenché${alone.length > 1 ? "s" : ""} par ce qu'un autre construit : ${alone.map(escapeHTML).join(", ")}.</span>`));
  }
  // What the reading cannot see, said once under the picture rather than left
  // for the picture to deny.
  notes.push(tr(`<span>Only declared links are drawn: a code step
    (<span class="scen-map-partial">≈</span>) can run other scenarios without saying so, and a
    recursive build can rebuild upstream a dataset a trigger watches.</span>`, `<span>Seuls les liens déclarés sont tracés : une étape en code
    (<span class="scen-map-partial">≈</span>) peut lancer d'autres scénarios sans le dire, et une
    construction récursive peut reconstruire en amont un dataset qu'un déclencheur surveille.</span>`));
  if (!m.nodes.length) {
    el.map.innerHTML = tr(`<p class="diff-empty">No scenario runs or triggers another here.</p>
      <div class="scen-map-notes">${notes.join("")}</div>`, `<p class="diff-empty">Aucun scénario n'en lance un autre ni n'en déclenche un autre ici.</p>
      <div class="scen-map-notes">${notes.join("")}</div>`);
    return;
  }

  const pad = 16;
  const W = m.width + pad * 2;
  const H = m.height + pad * 2;
  // Shrunk to fit the panel's width, down to a floor past which a name is no
  // longer read: beyond it, the map scrolls instead.
  const room = el.map.clientWidth || el.panel.clientWidth - 18;
  const k = Math.max(0.9, Math.min(1, room / W));
  const links = m.links.map((l) => {
    const d = pathOf(l.points, pad);
    return `<path class="scen-map-link ${l.kind}${l.off ? " off" : ""}" d="${d}"
              data-from="${escapeHTML(l.from)}" data-to="${escapeHTML(l.to)}" marker-end="url(#scen-map-arrow)">
              ${l.off ? `<title>${OFF_WORDS}</title>` : ""}</path>`;
  }).join("");
  const nodes = m.nodes.map((n) => nodeSVG(n, pad)).join("");
  el.map.innerHTML = `
    <div class="scen-map-legend">
      <span><i class="scen-map-key runs"></i>${tr("runs", "lance")}</span>
      <span><i class="scen-map-key watches"></i>${tr("builds / triggers", "construit / déclenche")}</span>
      <span><i class="scen-map-key off"></i>${tr("off", "éteint")}</span>
    </div>
    <div class="scen-map-scroll">
      <svg class="scen-map-svg" width="${W * k}" height="${H * k}" viewBox="0 0 ${W} ${H}" role="img"
           aria-label="${tr("Scenarios map", "Carte des scénarios")}">
        <defs>
          <marker id="scen-map-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7"
                  orient="auto-start-reverse">
            <path d="M0 0.5L7.5 4L0 7.5z" fill="context-stroke"/>
          </marker>
        </defs>
        <g class="scen-map-links">${links}</g>
        <g class="scen-map-nodes">${nodes}</g>
      </svg>
    </div>
    <div class="scen-map-notes">${notes.join("")}</div>`;
  if (picked) lightPicked();
}

// pathOf turns the layout's polyline into the flow's kind of curve: horizontal
// tangents at each bend, so a long link reads as one sweep rather than a zigzag.
function pathOf(points, pad) {
  const p = points.map((q) => ({ x: q.x + pad, y: q.y + pad }));
  if (!p.length) return "";
  let d = `M${p[0].x} ${p[0].y}`;
  for (let i = 1; i < p.length; i++) {
    const a = p[i - 1];
    const b = p[i];
    const mx = (a.x + b.x) / 2;
    d += ` C${mx} ${a.y} ${mx} ${b.y} ${b.x} ${b.y}`;
  }
  return d;
}

function nodeSVG(n, pad) {
  const x = n.x + pad;
  const y = n.y + pad;
  const id = escapeHTML(n.id);
  const label = escapeHTML(n.label);
  if (n.kind === "dataset") {
    return `<g class="scen-map-node dataset" data-node="${id}" tabindex="0">
        <title>${label} — ${tr("dataset: a click lights it on the flow", "dataset : un clic l'allume sur le flow")}</title>
        <rect x="${x}" y="${y + 6}" width="${n.w}" height="${n.h - 12}" rx="${(n.h - 12) / 2}"/>
        <text x="${x + 16}" y="${y + n.h / 2 + 4}">${label}</text>
      </g>`;
  }
  if (n.kind === "missing") {
    return `<g class="scen-map-node missing" data-node="${id}">
        <title>${label}${tr(": run by a step, and missing from this project — deleted, renamed, or in another project", " : lancé par une étape, et absent de ce projet — supprimé, renommé, ou dans un autre projet")}</title>
        <rect x="${x}" y="${y}" width="${n.w}" height="${n.h}" rx="6"/>
        <text x="${x + 14}" y="${y + 18}">${label}</text>
        <text class="sub" x="${x + 14}" y="${y + 33}">${tr("not found here", "introuvable ici")}</text>
      </g>`;
  }
  const sub = n.when || "";
  const partial = n.partial
    ? tr(`<text class="partial" x="${x + n.w - 14}" y="${y + 18}" text-anchor="end">≈<title>A code step: this scenario can run others without declaring it</title></text>`, `<text class="partial" x="${x + n.w - 14}" y="${y + 18}" text-anchor="end">≈<title>Une étape en code : ce scénario peut en lancer d'autres sans le déclarer</title></text>`)
    : "";
  return `<g class="scen-map-node scenario${n.active ? "" : " off"}" data-node="${id}" tabindex="0">
      <title>${label} — ${tr("a click opens it in the inspector and lights what it runs and what runs it", "un clic l'ouvre dans l'inspecteur et allume ce qu'il lance et ce qui le lance")}</title>
      <rect x="${x}" y="${y}" width="${n.w}" height="${n.h}" rx="6"/>
      <circle class="dot" cx="${x + 12}" cy="${y + 14}" r="3"/>
      <text x="${x + 22}" y="${y + 18}">${label}</text>
      <text class="sub" x="${x + 22}" y="${y + 33}">${escapeHTML(sub)}</text>
      ${partial}
    </g>`;
}

function onMapNode(id) {
  const n = current?.map?.nodes.find((x) => x.id === id);
  if (!n) return;
  pick(id);
  if (n.kind === "scenario") hooks.onOpen(n.ref);
  else if (n.kind === "dataset") hooks.onLight({ kind: "dataset", id: n.ref, name: n.ref, refs: [n.ref] });
}

// pick lights a node with everything upstream and downstream of it, and dims
// the rest: "what sets this off, and what does it set off", in one look.
function pick(id) {
  picked = id;
  lightPicked();
}

function lightPicked() {
  const svg = el.map.querySelector("svg");
  if (!svg) return;
  const n = picked && current?.map?.nodes.find((x) => x.id === picked);
  svg.classList.toggle("picking", !!n);
  if (!n) {
    for (const g of svg.querySelectorAll(".lit, .picked")) g.classList.remove("lit", "picked");
    return;
  }
  const on = new Set([n.id, ...n.up, ...n.down]);
  for (const g of svg.querySelectorAll("[data-node]")) {
    g.classList.toggle("lit", on.has(g.dataset.node));
    g.classList.toggle("picked", g.dataset.node === n.id);
  }
  for (const p of svg.querySelectorAll(".scen-map-link")) {
    p.classList.toggle("lit", on.has(p.dataset.from) && on.has(p.dataset.to));
  }
  const box = svg.querySelector(`[data-node="${CSS.escape(n.id)}"]`);
  box?.scrollIntoView({ block: "nearest", inline: "nearest" });
}
