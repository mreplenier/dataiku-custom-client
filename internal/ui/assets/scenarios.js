// Ce qu'un projet construit tout seul.
//
// Un scénario est la seule chose de DSS qui écrit dans le flow sans que
// personne ne l'ait demandé. D'où deux questions qu'un flow seul ne peut pas
// poser : qu'est-ce que ce scénario construit, et — celle que personne ne peut
// poser aujourd'hui — qu'est-ce qu'aucun scénario ne construit.
//
// La liste répond à la première : cliquer une ligne allume sur le flow ce que
// ce scénario écrit. La couverture répond à la seconde en peignant tout le
// flow, et son intérêt n'est pas ce qui est couvert, c'est ce qui ne l'est pas.
//
// Et elle le dit comme une question, pas comme une preuve : un scénario dont
// une étape n'a pas pu être lue peut très bien écrire, toutes les nuits, un des
// objets que cette liste appelle orphelins. Les scénarios concernés sont donc
// nommés au-dessus de la liste, jamais repliés.

import { api, escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  pill: $("scenarios-pill"),
  pillText: $("scenarios-pill-text"),
  panel: $("scenarios-panel"),
  title: $("scenarios-title"),
  summary: $("scenarios-summary"),
  gap: $("scenarios-gap"),
  list: $("scenarios-list"),
  close: $("scenarios-close"),
  coverage: $("scenarios-coverage"),
};

let ctx = { instance: null, project: null };
let hooks = { onOpen: () => {}, onLight: () => {}, onCoverage: () => {} };
let current = null;
let painting = false;

export function initScenarios(options = {}) {
  hooks = { ...hooks, ...options };

  el.pill.addEventListener("click", () => (el.panel.hidden ? openPanel() : closeScenariosPanel()));
  el.close.addEventListener("click", closeScenariosPanel);
  el.coverage.addEventListener("click", toggleCoverage);
  el.list.addEventListener("click", (e) => {
    const row = e.target.closest("[data-scenario]");
    if (!row) return;
    const id = row.dataset.scenario;
    // Allumer et ouvrir : on a cliqué un scénario, on veut le voir sur le flow
    // *et* pouvoir le lire.
    light(id);
    hooks.onOpen(id);
  });
  el.gap.addEventListener("click", (e) => {
    if (e.target.closest("[data-orphans]")) lightOrphans();
  });
}

export function setScenariosContext({ instance, project }) {
  const moved = ctx.project !== project || ctx.instance !== instance;
  ctx.instance = instance;
  if (project !== undefined) ctx.project = project;
  if (moved) {
    // Une réponse sur un autre projet n'a rien à dire de celui-ci.
    current = null;
    painting = false;
    closeScenariosPanel();
    el.coverage.setAttribute("aria-pressed", "false");
    el.coverage.textContent = "Peindre la couverture";
  }
  // La pastille s'affiche dès qu'il y a un projet, et ne charge rien : c'est
  // une requête par scénario, et la plupart des visites ne la posent jamais.
  el.pill.hidden = !ctx.project;
  if (!current) {
    el.pill.textContent = "";
    el.pill.appendChild(el.pillText);
    el.pillText.textContent = "Scénarios";
    el.pill.dataset.state = "";
  }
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

// load reads the project's scenarios. Called when the panel is first asked for
// rather than with every flow: it is one request per scenario, and most visits
// never ask.
export async function loadScenarios({ refresh = false } = {}) {
  if (current && !refresh) return current;
  if (!ctx.project) return null;
  const res = await api("/api/scenarios", { instance: ctx.instance, project: ctx.project });
  current = res;
  render();
  return current;
}

export async function openScenariosPanel() {
  el.pill.hidden = false;
  el.pillText.textContent = "Scénarios";
  openPanel();
  try {
    await loadScenarios();
  } catch (err) {
    el.list.innerHTML = `<li class="diff-empty">${escapeHTML(err.message)}</li>`;
  }
}

export function closeScenariosPanel() {
  el.panel.hidden = true;
  el.pill.setAttribute("aria-expanded", "false");
}

// clearCoverage puts the flow back. Separate from closing the panel: the paint
// is on the canvas and outlives the list it was asked from.
export function clearCoverage() {
  if (!painting) return;
  painting = false;
  el.coverage.setAttribute("aria-pressed", "false");
  el.coverage.textContent = "Peindre la couverture";
  hooks.onCoverage(null);
}

function openPanel() {
  el.panel.hidden = false;
  el.pill.setAttribute("aria-expanded", "true");
}

function toggleCoverage() {
  if (painting) {
    clearCoverage();
    return;
  }
  if (!current) return;
  painting = true;
  el.coverage.setAttribute("aria-pressed", "true");
  el.coverage.textContent = "Arrêter la couverture";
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

  el.pill.hidden = false;
  el.pillText.textContent = scenarios.length
    ? `Scénarios · ${active}/${scenarios.length}`
    : "Scénarios · aucun";
  el.pill.dataset.state = cov.orphans.length ? "warn" : "";
  el.title.textContent = `Scénarios de ${current.project}`;

  el.summary.innerHTML =
    `<span><b>${active}</b> actif(s) sur ${scenarios.length}</span>` +
    `<span>${Object.keys(cov.byObject).length} objets construits par un scénario</span>`;

  renderGap(cov, current.lost || []);

  el.coverage.hidden = scenarios.length === 0;
  el.list.innerHTML = scenarios.length
    ? scenarios.map(row).join("")
    : `<li class="diff-empty">Ce projet n'a aucun scénario : rien n'y tourne tout seul.</li>`;
}

// renderGap dit ce que la couverture ne prouve pas. Jamais replié : un lecteur
// qui doit cliquer pour savoir ce qui manque lira la liste comme complète.
function renderGap(cov, lost) {
  const bits = [];
  if (cov.orphans.length) {
    bits.push(`<div class="instance-lost-head">
      <button class="scen-orphans" type="button" data-orphans="1">
        ${cov.orphans.length} objet(s) qu'aucun scénario actif ne construit
      </button></div>`);
  }
  if (cov.unsure.length) {
    bits.push(`<div class="instance-lost-item">Sous réserve de
      <b>${escapeHTML(cov.unsure.join(", "))}</b> : une de leurs étapes n'a pas pu être lue,
      et elle écrit peut-être certains de ces objets.</div>`);
  }
  for (const l of lost) {
    bits.push(`<div class="instance-lost-item"><b>${escapeHTML(l.ref)}</b> — ${escapeHTML(l.reason)}</div>`);
  }
  el.gap.hidden = bits.length === 0;
  el.gap.innerHTML = bits.join("");
}

function row(s) {
  const trigger = (s.triggers || [])[0];
  const when = trigger ? (trigger.summary || trigger.type) : "Sans déclencheur";
  const builds = (s.builds || []).length;
  const what = builds
    ? `${builds} objet(s)${s.partial ? " + ce qui n'a pas pu être lu" : ""}`
    : (s.partial ? "rien de lisible" : "aucune construction");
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
