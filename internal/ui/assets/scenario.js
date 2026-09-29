// Un scénario lu, dans l'inspecteur.
//
// Un scénario est une suite ordonnée : l'étape 3 ne veut rien dire sans les
// deux qui la précèdent. C'est pour ça que la liste est un rail numéroté et pas
// un formulaire — DSS montre des lignes repliées qu'il faut ouvrir une par une
// pour savoir ce qu'elles touchent, et la question qu'on se pose en ouvrant un
// scénario est justement « qu'est-ce que ça fait, dans quel ordre ».
//
// Ce qui est montré est ce qui a pu être lu, et ce qui n'a pas pu l'être porte
// sa propre marque : sur l'instance mesurée, une étape sur dix est du code dont
// personne ne déclare ce qu'il écrit. Une étape Python affichée comme une étape
// neutre se lirait comme « ne touche à rien », ce qui est faux et serait cru.

import { api, apiPost, escapeHTML, softBreak } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  aside: $("inspector"),
  node: $("insp-node"),
  scen: $("insp-scen"),
  kind: $("insp-kind"),
  name: $("insp-name"),
  run: $("insp-run"),
  open: $("insp-open"),
  head: $("scen-head"),
  when: $("scen-when"),
  steps: $("scen-steps"),
  runs: $("scen-runs"),
  note: $("scen-note"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let hooks = { onLight: () => {}, onClosed: () => {} };
let current = null;
// Le jeton de requête : ouvrir un scénario puis un autre avant que le premier
// réponde afficherait le premier par-dessus le second.
let token = 0;

export function initScenario(options = {}) {
  hooks = { ...hooks, ...options };
  el.run.addEventListener("click", runScenario);
  // Un clic sur un objet nommé dans une étape l'allume sur le flow : c'est le
  // pont entre ce que le scénario dit et ce qu'on a sous les yeux.
  el.steps.addEventListener("click", (e) => {
    // Un scénario appelé s'ouvre : c'est le seul endroit où une chaîne se
    // remonte, et sur une vraie instance la plupart des scénarios sont des
    // sous-routines qu'un autre appelle.
    const chain = e.target.closest("[data-scenario]");
    if (chain) {
      openScenarioId(chain.dataset.scenario);
      return;
    }
    const chip = e.target.closest("[data-ref]");
    if (chip) {
      hooks.onLight({ kind: "step", name: chip.dataset.ref, refs: [chip.dataset.ref] });
      return;
    }
    const step = e.target.closest("[data-step-refs]");
    if (step) {
      const refs = JSON.parse(step.dataset.stepRefs);
      if (refs.length) hooks.onLight({ kind: "step", name: `étape ${step.dataset.stepN}`, refs });
    }
  });
}

export function setScenarioContext({ instance, project, dssURL }) {
  if (dssURL) ctx.dssURL = dssURL;
  if (ctx.instance !== instance || (project !== undefined && ctx.project !== project)) {
    current = null;
    token++;
  }
  ctx.instance = instance;
  if (project !== undefined) ctx.project = project;
}

export function isScenarioOpen() {
  return !el.scen.hidden;
}

export function openedScenario() {
  return current?.id || null;
}

// closeScenario rend l'inspecteur à son autre contenu, et se referme. L'aside
// est partagé : le laisser ouvert sur le corps d'un objet du flow qui n'a pas
// été rempli montrerait les champs du dernier objet sélectionné.
export function closeScenario() {
  if (el.scen.hidden) return;
  el.scen.hidden = true;
  el.node.hidden = false;
  el.aside.classList.remove("inspector-wide");
  el.run.hidden = true;
  el.aside.hidden = true;
  current = null;
  token++;
  hooks.onClosed();
}

export async function openScenarioId(id) {
  const mine = ++token;
  el.aside.hidden = false;
  el.node.hidden = true;
  el.scen.hidden = false;
  el.aside.classList.add("inspector-wide");

  el.kind.textContent = "scénario";
  el.kind.style.setProperty("--badge-color", "var(--accent)");
  el.name.textContent = id;
  el.open.href = `${ctx.dssURL()}/projects/${ctx.project}/scenarios/${encodeURIComponent(id)}/`;
  el.head.innerHTML = "";
  el.when.innerHTML = "";
  el.runs.innerHTML = "";
  el.note.hidden = true;
  el.run.hidden = true;
  el.steps.innerHTML = `<p class="scen-empty">Lecture…</p>`;

  let res;
  try {
    res = await api("/api/scenario", { instance: ctx.instance, project: ctx.project, id });
  } catch (err) {
    if (mine !== token) return;
    el.steps.innerHTML = `<p class="scen-empty">${escapeHTML(err.message)}</p>`;
    return;
  }
  if (mine !== token) return;
  current = res;
  render(res);
}

function render(res) {
  const v = res.view || {};
  el.name.textContent = v.name || res.id;
  el.run.hidden = !res.editable;
  el.run.textContent = "Lancer";
  el.run.disabled = false;

  el.head.innerHTML = [
    `<span class="scen-state ${v.active ? "on" : "off"}">`,
    `<span class="scen-dot${v.active ? "" : " off"}" aria-hidden="true"></span>`,
    `${v.active ? "Actif" : "Inactif"}</span>`,
    `<span class="scen-id" title="Identifiant dans DSS">${escapeHTML(res.id)}</span>`,
  ].join("");

  renderWhen(v.triggers || [], v.active);
  renderSteps(v.steps || []);
  renderRuns(res.runs || [], res.runsNote);

  const note = v.note || (res.editable ? "" : res.reason);
  el.note.hidden = !note;
  el.note.textContent = note || "";
}

// renderWhen : un scénario sans déclencheur n'est pas un scénario cassé. Sur
// l'instance mesurée, la grande majorité n'en a aucun — ce sont des
// sous-routines qu'un autre scénario appelle. Le dire est une information, pas
// un manque, d'où une phrase plutôt qu'une liste vide.
function renderWhen(triggers, active) {
  const rows = triggers.map((t) => {
    const why = t.reason
      ? `<span class="scen-why" title="${escapeHTML(t.reason)}">période non lue</span>`
      : "";
    return `<li class="scen-trigger${t.active ? "" : " off"}">
        <span class="scen-trigger-text">${escapeHTML(t.summary || t.type)}</span>${why}
      </li>`;
  });
  let body;
  if (!rows.length) {
    body = `<p class="scen-empty">Aucun déclencheur : ce scénario ne part que lancé à la
      main, ou appelé par un autre.</p>`;
  } else {
    body = `<ul class="scen-triggers">${rows.join("")}</ul>`;
    // Un déclencheur affiché sur un scénario éteint dit une heure à laquelle
    // rien ne se passe. Ça se lit, donc ça se dit.
    if (!active) {
      body += `<p class="scen-empty">Le scénario est inactif : ces déclencheurs ne partent pas.</p>`;
    }
  }
  el.when.innerHTML = `<div class="scen-sec-head">Quand</div>${body}`;
}

function renderSteps(steps) {
  const head = `<div class="scen-sec-head">Étapes<span class="scen-count">${steps.length}</span></div>`;
  if (!steps.length) {
    el.steps.innerHTML = head +
      `<p class="scen-empty">Aucune étape lisible : ce scénario est peut-être écrit en code.</p>`;
    return;
  }
  el.steps.innerHTML = head + `<ol class="scen-rail">${steps.map(renderStep).join("")}</ol>`;
}

function renderStep(s) {
  const scens = new Set(s.scenarios || []);
  const onFlow = [...(s.builds || []), ...(s.clears || [])];
  const refs = [...onFlow, ...(s.scenarios || [])];
  const chips = refs.map((r) => {
    if (scens.has(r)) {
      return `<button class="scen-chip scen-chip-scenario" type="button"
                data-scenario="${escapeHTML(r)}"
                title="Ouvrir ${escapeHTML(r)}">${softBreak(r)}</button>`;
    }
    return `<button class="scen-chip" type="button" data-ref="${escapeHTML(r)}"
              title="Allumer ${escapeHTML(r)} sur le flow">${softBreak(r)}</button>`;
  }).join("");

  const tags = [];
  if (s.mode) tags.push(`<span class="scen-tag">${escapeHTML(s.mode)}</span>`);
  if (!s.enabled) tags.push(`<span class="scen-tag scen-tag-off">désactivée</span>`);
  // Une étape illisible porte sa raison en clair, pas en info-bulle : repliée,
  // elle se lirait comme « rien à signaler ».
  const why = s.reason ? `<p class="scen-why-line">${escapeHTML(s.reason)}</p>` : "";

  return `<li class="scen-step ${s.effect}${s.enabled ? "" : " off"}"
      data-step-refs="${escapeHTML(JSON.stringify(onFlow))}" data-step-n="${s.index}">
      <span class="scen-n" aria-hidden="true">${s.index}</span>
      <div class="scen-step-body">
        <div class="scen-step-head">
          <span class="scen-action">${escapeHTML(s.action || s.summary || s.type)}</span>
          ${tags.join("")}
        </div>
        ${chips ? `<div class="scen-chips">${chips}</div>` : ""}
        ${why}
      </div>
    </li>`;
}

const OUTCOME_WORDS = {
  SUCCESS: ["ok", "Réussi"],
  WARNING: ["warn", "Avertissement"],
  FAILED: ["fail", "Échec"],
  ABORTED: ["fail", "Interrompu"],
};

function renderRuns(runs, note) {
  const head = `<div class="scen-sec-head">Exécutions</div>`;
  if (!runs.length) {
    // Une liste vide et un historique illisible ne sont pas la même chose.
    el.runs.innerHTML = head +
      `<p class="scen-empty">${escapeHTML(note || "Aucune exécution connue.")}</p>`;
    return;
  }
  const rows = runs.slice(0, 6).map((r) => {
    const [cls, word] = OUTCOME_WORDS[r.outcome] || ["unknown", r.outcome || "issue inconnue"];
    const when = r.start ? since(r.start) : "date inconnue";
    const how = r.start && r.end ? humanMS(r.end - r.start) : (r.start ? "en cours" : "");
    return `<li class="scen-run">
        <span class="scen-run-dot ${cls}" aria-hidden="true"></span>
        <span class="scen-run-when">${escapeHTML(when)}</span>
        <span class="scen-run-how">${escapeHTML(word)}${how ? " · " + how : ""}</span>
      </li>`;
  });
  el.runs.innerHTML = head + `<ul class="scen-runs-list">${rows.join("")}</ul>`;
}

async function runScenario() {
  if (!current) return;
  el.run.disabled = true;
  el.run.textContent = "Lancement…";
  try {
    const res = await apiPost("/api/scenario/run", {
      instance: ctx.instance, project: ctx.project, id: current.id,
    });
    el.run.textContent = "Lancé";
    if (res?.note) {
      el.note.hidden = false;
      el.note.textContent = res.note;
    }
  } catch (err) {
    el.run.disabled = false;
    el.run.textContent = "Lancer";
    el.note.hidden = false;
    el.note.textContent = err.message;
  }
}

function since(ms) {
  const d = Date.now() - ms;
  if (d < 0) return "à venir";
  const min = Math.round(d / 60000);
  if (min < 1) return "à l'instant";
  if (min < 60) return `il y a ${min} min`;
  const h = Math.round(min / 60);
  if (h < 24) return `il y a ${h} h`;
  return `il y a ${Math.round(h / 24)} j`;
}

function humanMS(ms) {
  if (!ms || ms <= 0) return "";
  if (ms < 60_000) return `${(ms / 1000).toFixed(0)} s`;
  if (ms < 3_600_000) return `${Math.floor(ms / 60_000)} min`;
  return `${Math.floor(ms / 3_600_000)} h ${String(Math.floor((ms % 3_600_000) / 60_000)).padStart(2, "0")}`;
}
