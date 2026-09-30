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
import { closeOnOutside } from "./dismiss.js";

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
};

let ctx = { instance: null, project: null };
// La lecture en cours, partagée. La palette redemande les scénarios à chaque
// frappe tant qu'elle n'en a pas : sans ce partage, taper six lettres pose six
// fois une question qui lit la définition de chaque scénario du projet.
let loading = null;
let hooks = { onOpen: () => {}, onLight: () => {}, onCoverage: () => {}, onCreate: async () => null };
let current = null;
let painting = false;

export function initScenarios(options = {}) {
  hooks = { ...hooks, ...options };

  // Le clic charge puis ouvre. Ouvrir sans charger est ce qui faisait un
  // panneau vide sur un projet qui a cent quarante scénarios.
  el.btn.addEventListener("click", () => {
    if (!el.panel.hidden) {
      closeScenariosPanel();
      return;
    }
    openScenariosPanel();
  });
  el.close.addEventListener("click", closeScenariosPanel);
  el.coverage.addEventListener("click", toggleCoverage);
  el.add.addEventListener("click", toggleNew);
  el.newGo.addEventListener("click", create);
  el.newId.addEventListener("keydown", (e) => { if (e.key === "Enter") create(); });
  el.list.addEventListener("click", (e) => {
    const row = e.target.closest("[data-scenario]");
    if (!row) return;
    const id = row.dataset.scenario;
    // Ouvrir *puis* allumer, et l'ordre compte : allumer cadre le flow sur ce
    // que le scénario construit, et cadrer avant que le panneau soit là posait
    // la moitié des objets derrière lui une fraction de seconde plus tard.
    hooks.onOpen(id);
    light(id);
  });
  el.gap.addEventListener("click", (e) => {
    if (e.target.closest("[data-orphans]")) lightOrphans();
  });

  // Une pression ailleurs la ferme, comme les autres panneaux de la barre. Pas
  // la molette : cette liste a sa propre barre de défilement sur un projet qui
  // a cent quarante scénarios.
  closeOnOutside({
    isOpen: () => !el.panel.hidden,
    inside: "#scenarios-panel, #scenarios-btn",
    close: closeScenariosPanel,
  });
}

export function setScenariosContext({ instance, project }) {
  const moved = ctx.project !== project || ctx.instance !== instance;
  ctx.instance = instance;
  if (project !== undefined) ctx.project = project;
  if (moved) {
    // Une réponse sur un autre projet n'a rien à dire de celui-ci.
    current = null;
    loading = null;
    painting = false;
    closeScenariosPanel();
    el.coverage.setAttribute("aria-pressed", "false");
    el.coverage.textContent = "Peindre la couverture";
  }
  // Le bouton s'affiche dès qu'il y a un projet, et ne charge rien : c'est une
  // requête par scénario, et la plupart des visites ne la posent jamais.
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

// load reads the project's scenarios. Called when the panel is first asked for
// rather than with every flow: it is one request per scenario, and most visits
// never ask.
export async function loadScenarios({ refresh = false } = {}) {
  if (current && !refresh) return current;
  if (!ctx.project) return null;
  if (loading && !refresh) return loading;
  const project = ctx.project;
  const inflight = api("/api/scenarios", { instance: ctx.instance, project })
    .then((res) => {
      // Une réponse sur un projet qu'on a quitté entre-temps n'a rien à dire de
      // celui qui est à l'écran.
      if (ctx.project !== project) return null;
      current = res;
      render();
      return current;
    });
  loading = inflight;
  // Seulement si c'est encore celle-ci : un `refresh` demandé pendant celle-ci
  // en a lancé une autre, et l'effacer la rendrait invisible aux suivants.
  // Le `catch` est là pour la chaîne dérivée, pas pour l'appelant, qui reçoit
  // `inflight` et son échec.
  inflight.catch(() => {}).finally(() => { if (loading === inflight) loading = null; });
  return inflight;
}

export async function openScenariosPanel() {
  el.btn.hidden = false;
  openPanel();
  // Only when nothing is loaded yet: loadScenarios answers from `current`
  // without rendering, so a placeholder written over an already rendered list
  // stayed there on every reopen.
  if (!current) el.list.innerHTML = `<li class="diff-empty">Lecture des scénarios…</li>`;
  try {
    await loadScenarios();
  } catch (err) {
    el.list.innerHTML = `<li class="diff-empty">${escapeHTML(err.message)}</li>`;
  }
}

export function closeScenariosPanel() {
  el.panel.hidden = true;
  el.btn.setAttribute("aria-expanded", "false");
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

// Créer n'offre pas de formulaire quand il n'y a rien à copier : c'est une
// réponse, pas une case à remplir plus tard.
function toggleNew() {
  const models = current?.scenarios || [];
  if (!models.length) {
    el.newBox.hidden = false;
    el.newFrom.innerHTML = "";
    el.newNote.textContent =
      "Ce projet n'a aucun scénario : le premier se crée dans DSS, les suivants s'en inspireront.";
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
    el.newNote.textContent = "Donnez un identifiant au nouveau scénario.";
    return;
  }
  el.newGo.disabled = true;
  el.newNote.textContent = "Création…";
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
  el.panel.hidden = false;
  el.btn.setAttribute("aria-expanded", "true");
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

  el.btn.hidden = false;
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
