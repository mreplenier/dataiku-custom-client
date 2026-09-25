// Un scénario ouvert : ce qu'il fait, quand, et ce qu'on peut en changer.
//
// Trois surfaces pour un seul objet, parce qu'on en pose trois questions.
// **Étapes** le rend lisible — une ligne par étape, dans les mots de ce qu'elle
// fait, et les étapes qu'on n'a pas su lire portent leur raison sur leur
// ligne. **Définition** montre la charge utile telle que DSS l'a rendue, parce
// que c'est là qu'on modifie ce que les contrôles ne couvrent pas. **Comparer**
// la met en regard d'une autre instance.
//
// Les contrôles — actif, l'heure d'un déclencheur, une case d'étape —
// n'envoient pas un corps : ils envoient *un changement nommé*, le serveur
// relit et remplace le champ dans ce qu'il vient d'obtenir. C'est la règle du
// round-trip, et c'est précisément ce qu'un formulaire ne sait pas faire : tout
// ce que cette version du client ignore repart intact.

import { api, apiPut, apiPost, escapeHTML } from "./api.js";
import { highlight } from "./highlight.js";
import { syncGutter, moveGutter, markActive } from "./gutter.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("scenario"),
  type: $("scen-type"),
  name: $("scen-name"),
  modes: $("scen-modes"),
  modeSteps: $("scen-mode-steps"),
  modeRaw: $("scen-mode-raw"),
  modeDiff: $("scen-mode-diff"),
  status: $("scen-status"),
  close: $("scen-close"),
  active: $("scen-active"),
  activeText: $("scen-active-text"),
  triggers: $("scen-triggers"),
  steps: $("scen-steps"),
  rawWrap: $("scen-raw-wrap"),
  gutter: $("scen-gutter"),
  highlight: $("scen-highlight"),
  raw: $("scen-raw"),
  diff: $("scen-diff"),
  runs: $("scen-runs"),
  note: $("scen-note"),
  run: $("scen-run"),
  open: $("scen-open"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let hooks = { onChanged: () => {}, onLit: () => {} };
let current = null; // la dernière réponse du serveur
let mode = "steps";
let armed = false;
let saveTimer = null;

const OUTCOME_WORDS = {
  SUCCESS: "Réussi", FAILED: "Échec", WARNING: "Avertissement",
  ABORTED: "Interrompu", RUNNING: "En cours",
};

export function initScenario(options = {}) {
  hooks = { ...hooks, ...options };

  el.close.addEventListener("click", closeScenario);
  el.modeSteps.addEventListener("click", () => setMode("steps"));
  el.modeRaw.addEventListener("click", () => setMode("raw"));
  el.modeDiff.addEventListener("click", () => setMode("diff"));
  el.active.addEventListener("click", toggleActive);
  el.run.addEventListener("click", runScenario);

  // Une case d'étape et une heure de déclencheur : déléguées, parce que les
  // deux listes sont reconstruites à chaque réponse du serveur.
  el.steps.addEventListener("click", (e) => {
    const row = e.target.closest("[data-step]");
    if (!row || row.dataset.locked === "1") return;
    change({ step: { index: Number(row.dataset.step), enabled: row.dataset.on !== "1" } });
  });
  el.triggers.addEventListener("change", (e) => {
    const input = e.target.closest("input[data-trigger]");
    if (!input) return;
    const [hour, minute] = input.value.split(":").map(Number);
    if (Number.isNaN(hour) || Number.isNaN(minute)) return;
    change({ trigger: { index: Number(input.dataset.trigger), hour, minute } });
  });

  el.raw.addEventListener("input", () => {
    setStatus("dirty", "Modifié");
    markActive(el.gutter, el.raw);
    paintRaw();
    clearTimeout(saveTimer);
    saveTimer = setTimeout(saveRaw, 900);
  });
  el.raw.addEventListener("scroll", () => moveGutter(el.gutter, el.raw));
  el.raw.addEventListener("keyup", () => markActive(el.gutter, el.raw));
  el.raw.addEventListener("click", () => markActive(el.gutter, el.raw));
}

export function setScenarioContext({ instance, project, dssURL }) {
  ctx.instance = instance;
  if (project !== undefined) ctx.project = project;
  if (dssURL) ctx.dssURL = dssURL;
}

export function isScenarioOpen() {
  return !el.panel.hidden;
}

export function openScenarioId(id) {
  return load(id);
}

export function closeScenario() {
  el.panel.hidden = true;
  current = null;
  disarm();
  clearTimeout(saveTimer);
}

// scenarioBuilds is what the open scenario writes, for the flow to light.
export function scenarioBuilds() {
  return current?.view?.builds || [];
}

async function load(id) {
  el.panel.hidden = false;
  disarm();
  setMode("steps");
  el.name.textContent = id;
  el.type.textContent = "…";
  el.steps.innerHTML = "";
  el.triggers.innerHTML = "";
  el.runs.innerHTML = "";
  el.note.textContent = "";
  setStatus("", "Chargement…");
  try {
    const res = await api("/api/scenario", { instance: ctx.instance, project: ctx.project, id });
    // Un autre scénario ouvert pendant le chargement gagne.
    if (el.panel.hidden || el.name.textContent !== id) return;
    fill(res);
  } catch (err) {
    setStatus("error", "Échec");
    el.note.textContent = err.hint ? `${err.message} — ${err.hint}` : err.message;
  }
}

function fill(res) {
  current = res;
  const v = res.view || {};
  el.name.textContent = v.name || res.id;
  el.type.textContent = v.type || "scénario";
  el.open.href = scenarioURL(res.id);
  el.run.hidden = !res.editable;
  setStatus(res.editable ? "saved" : "", res.editable ? "À jour" : "Lecture seule");
  el.note.textContent = res.editable ? (v.note || "") : (res.reason || "");

  renderActive(v);
  renderTriggers(v);
  renderSteps(v);
  renderRuns(res);

  el.raw.readOnly = !res.editable;
  el.raw.value = JSON.stringify(res.settings || {}, null, 2);
  paintRaw();
  syncGutter(el.gutter, el.raw);

  hooks.onChanged(res);
}

function renderActive(v) {
  el.active.setAttribute("aria-pressed", String(!!v.active));
  el.active.dataset.state = v.active ? "on" : "off";
  el.activeText.textContent = v.active ? "Actif" : "Inactif";
  el.active.disabled = !current?.editable;
  el.active.title = v.active
    ? "Ce scénario tourne sur son déclencheur. Cliquer l'éteint."
    : "Ce scénario ne tourne pas. Il déclare ce qu'il construirait, il ne construit rien.";
}

// Un déclencheur dont la période a été lue montre son heure et se laisse
// changer. Un déclencheur dont elle ne l'a pas est nommé, avec sa raison, et
// n'offre rien à modifier — écrire une heure dans une forme qu'on n'a pas lue
// est la façon dont un déclencheur d'un type inconnu se fait réécrire en un
// type connu.
function renderTriggers(v) {
  const triggers = v.triggers || [];
  if (!triggers.length) {
    el.triggers.innerHTML = `<span class="scen-trigger-none">Aucun déclencheur : ce scénario ne part que lancé à la main.</span>`;
    return;
  }
  el.triggers.innerHTML = triggers
    .map((t, i) => {
      const hour = readableHour(t);
      const editable = hour !== null && current?.editable;
      const time = editable
        ? `<input class="scen-time" type="time" value="${hour}" data-trigger="${i + 1}"
             aria-label="Heure du déclencheur ${i + 1}">`
        : "";
      const why = t.reason
        ? `<span class="scen-trigger-why">${escapeHTML(t.reason)}</span>`
        : "";
      return `<div class="scen-trigger${t.active ? "" : " off"}">
        <span class="scen-trigger-text">${escapeHTML(t.summary || t.type)}</span>${time}${why}
      </div>`;
    })
    .join("");
}

// readableHour pulls HH:MM out of a summary the server put into words, and
// returns null when there is none to pull. The server is what decides whether a
// schedule was read; this only reads back what it wrote.
function readableHour(t) {
  if (t.reason) return null;
  const m = /(\d{2})h(\d{2})/.exec(t.summary || "");
  return m ? `${m[1]}:${m[2]}` : null;
}

function renderSteps(v) {
  const steps = v.steps || [];
  if (!steps.length) {
    el.steps.innerHTML = `<p class="scen-empty">${escapeHTML(v.note
      || "Ce scénario n'a pas d'étapes lisibles.")}</p>`;
    return;
  }
  el.steps.innerHTML = steps
    .map((s) => {
      const why = s.reason ? `<div class="scen-step-why">${escapeHTML(s.reason)}</div>` : "";
      // La case n'est offerte que si l'instance porte elle-même l'état de
      // l'étape. La plupart ne le portent pas, et une case qui a l'air de
      // marcher sans rien écrire est pire que pas de case.
      const locked = !current?.editable || !s.toggleable ? "1" : "0";
      const title = locked === "1"
        ? "Cette instance ne porte pas d'état activé/désactivé sur ses étapes"
        : (s.enabled ? "Désactiver cette étape" : "Activer cette étape");
      return `<div class="scen-step${s.enabled ? "" : " off"}" data-step="${s.index}"
                   data-on="${s.enabled ? 1 : 0}" data-locked="${locked}"
                   role="button" tabindex="0" title="${escapeHTML(title)}">
        <span class="scen-check" aria-hidden="true">${s.toggleable ? (s.enabled ? "☑" : "☐") : "·"}</span>
        <span class="scen-step-n">${s.index}</span>
        <span class="scen-step-body">
          <span class="scen-step-text">${escapeHTML(s.summary || s.type)}</span>
          ${why}
        </span>
      </div>`;
    })
    .join("");
}

// L'historique dit ce qui s'est passé, pas ce qui est prévu. Une exécution sans
// issue reste sans issue : une issue vide lue comme un succès est la façon dont
// un build nocturne en échec passe inaperçu.
function renderRuns(res) {
  const runs = res.runs || [];
  if (res.runsNote) {
    el.runs.innerHTML = `<div class="scen-runs-head">Exécutions</div>
      <p class="scen-empty">${escapeHTML(res.runsNote)}</p>`;
    return;
  }
  if (!runs.length) {
    el.runs.innerHTML = `<div class="scen-runs-head">Exécutions</div>
      <p class="scen-empty">Aucune exécution dans l'historique lu.</p>`;
    return;
  }
  el.runs.innerHTML = `<div class="scen-runs-head">Exécutions</div>` + runs
    .map((r) => {
      const outcome = r.outcome ? (OUTCOME_WORDS[r.outcome] || r.outcome) : "Issue non dite";
      const kind = r.outcome ? r.outcome.toLowerCase() : "unknown";
      return `<div class="scen-run scen-run-${escapeHTML(kind)}">
        <span class="scen-run-dot" aria-hidden="true"></span>
        <span class="scen-run-when">${escapeHTML(whenWords(r.start))}</span>
        <span class="scen-run-took">${escapeHTML(tookWords(r))}</span>
        <span class="scen-run-outcome">${escapeHTML(outcome)}</span>
      </div>`;
    })
    .join("");
}

function whenWords(ms) {
  if (!ms) return "date inconnue";
  const d = new Date(ms);
  const two = (n) => String(n).padStart(2, "0");
  return `${two(d.getDate())}/${two(d.getMonth() + 1)} ${two(d.getHours())}:${two(d.getMinutes())}`;
}

function tookWords(r) {
  if (!r.start) return "";
  if (!r.end) return "en cours";
  const s = Math.round((r.end - r.start) / 1000);
  if (s < 90) return `${s} s`;
  const m = Math.round(s / 60);
  return m < 90 ? `${m} min` : `${(m / 60).toFixed(1)} h`;
}

// ---- écrire ----

async function change(what) {
  if (!current || !current.editable) return;
  setStatus("saving", "Enregistrement…");
  try {
    const res = await apiPut("/api/scenario", {
      instance: ctx.instance, project: ctx.project, id: current.id, ...what,
    });
    fill(res);
    setStatus("saved", "Enregistré");
  } catch (err) {
    setStatus("error", "Échec");
    el.note.textContent = err.hint ? `${err.message} — ${err.hint}` : err.message;
  }
}

function toggleActive() {
  if (!current) return;
  change({ active: !current.view.active });
}

// La définition part telle qu'elle est tapée, après avoir été relue comme du
// JSON : un objet mal formé n'est pas envoyé, et le message dit où ça coince
// plutôt que de laisser DSS refuser un corps qu'il ne comprend pas.
async function saveRaw() {
  if (!current || !current.editable) return;
  let parsed;
  try {
    parsed = JSON.parse(el.raw.value);
  } catch (err) {
    setStatus("error", "JSON invalide");
    el.note.textContent = String(err.message);
    return;
  }
  el.note.textContent = "";
  await change({ settings: parsed });
}

function armLabel() {
  return `Lancer ${current?.view?.name || current?.id || ""} maintenant ?`;
}

// Lancer un scénario fait travailler l'instance sans que personne ne l'ait
// demandé à cet instant : ça s'arme, comme le rebuild complet et la
// suppression.
function runScenario() {
  if (!current) return;
  if (!armed) {
    armed = true;
    el.run.classList.add("armed");
    el.run.textContent = "Confirmer";
    el.note.textContent = armLabel();
    return;
  }
  disarm();
  apiPost("/api/scenario/run", { instance: ctx.instance, project: ctx.project, id: current.id })
    .then((res) => {
      el.note.textContent = res.note || `Lancé.`;
      // L'historique vient de changer : on le relit plutôt que de le deviner.
      setTimeout(() => current && load(current.id), 1200);
    })
    .catch((err) => { el.note.textContent = err.message; });
}

function disarm() {
  armed = false;
  el.run.classList.remove("armed");
  el.run.textContent = "Lancer";
}

// ---- affichage ----

function setMode(next) {
  mode = next;
  for (const [btn, name] of [[el.modeSteps, "steps"], [el.modeRaw, "raw"], [el.modeDiff, "diff"]]) {
    btn.setAttribute("aria-pressed", String(mode === name));
  }
  el.steps.hidden = mode !== "steps";
  el.runs.hidden = mode !== "steps";
  el.rawWrap.hidden = mode !== "raw";
  el.diff.hidden = mode !== "diff";
  if (mode === "raw") syncGutter(el.gutter, el.raw);
}

function paintRaw() {
  // Pas de grammaire JSON ici : celle de Python colore les chaînes et les
  // nombres, qui est tout ce qu'un objet JSON a à colorer.
  el.highlight.firstElementChild.innerHTML = highlight(el.raw.value, "python");
}

function setStatus(state, text) {
  el.status.dataset.state = state || "";
  el.status.textContent = text || "";
}

function scenarioURL(id) {
  const base = ctx.dssURL();
  if (!base || base === "#") return "#";
  return `${base}/projects/${encodeURIComponent(ctx.project)}/scenarios/${encodeURIComponent(id)}/`;
}
