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
import { timingOf } from "./timing.js";

const $ = (id) => document.getElementById(id);

const el = {
  panel: $("scenario"),
  type: $("scen-type"),
  name: $("scen-name"),
  modes: $("scen-modes"),
  modeSteps: $("scen-mode-steps"),
  modeText: $("scen-mode-text"),
  modeDiff: $("scen-mode-diff"),
  textWrap: $("scen-text-wrap"),
  text: $("scen-text"),
  copy: $("scen-copy"),
  rawToggle: $("scen-raw-toggle"),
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
  strip: document.querySelector(".scen-strip"),
  diffWrap: $("scen-diff-wrap"),
  note: $("scen-note"),
  run: $("scen-run"),
  open: $("scen-open"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let hooks = {
  onChanged: () => {}, onLit: () => {}, objectKind: () => "",
  instancesToCompare: () => [], pickInstance: () => {},
};
let current = null; // la dernière réponse du serveur
let mode = "steps";
let armed = false;
let saveTimer = null;

// L'étape qu'on est en train de composer, par son numéro, ou null.
//
// C'est le vrai gain sur l'éditeur de DSS : une étape de construction est une
// *sélection du flow*, et on la compose en désignant sur l'image plutôt qu'en
// cherchant des noms dans une liste modale. L'étape choisie allume ce qu'elle
// construit, et `Maj`+clic sur une carte l'ajoute ou la retire — le geste que
// le composeur et la suppression utilisent déjà.
let activeStep = null;

// La comparaison en cours, comme {instance, …la réponse}, ou null.
let compare = null;

const OUTCOME_WORDS = {
  SUCCESS: "Réussi", FAILED: "Échec", WARNING: "Avertissement",
  ABORTED: "Interrompu", RUNNING: "En cours",
};

export function initScenario(options = {}) {
  hooks = { ...hooks, ...options };

  el.close.addEventListener("click", closeScenario);
  el.modeSteps.addEventListener("click", () => setMode("steps"));
  el.modeText.addEventListener("click", () => setMode("text"));
  el.modeDiff.addEventListener("click", () => askForComparison());
  el.copy.addEventListener("click", copyText);
  el.rawToggle.addEventListener("click", () => setMode(mode === "raw" ? "text" : "raw"));
  el.active.addEventListener("click", toggleActive);
  el.run.addEventListener("click", runScenario);

  // Une case d'étape et une heure de déclencheur : déléguées, parce que les
  // deux listes sont reconstruites à chaque réponse du serveur.
  el.steps.addEventListener("click", onStepClick);
  el.steps.addEventListener("change", (e) => {
    const select = e.target.closest("select[data-mode]");
    if (select) change({ mode: { index: Number(select.dataset.mode), mode: select.value } });
  });
  el.triggers.addEventListener("change", (e) => {
    const input = e.target.closest("input[data-trigger]");
    if (!input) return;
    const [hour, minute] = input.value.split(":").map(Number);
    if (Number.isNaN(hour) || Number.isNaN(minute)) return;
    change({ trigger: { index: Number(input.dataset.trigger), hour, minute } });
  });

  // Le texte s'enregistre à la pause, comme le code d'une recipe. Ce qui part
  // n'est pas le texte : c'est la liste des changements nommés qui mènent de la
  // définition relue à celle-ci.
  el.text.addEventListener("input", () => {
    setStatus("dirty", "Modifié");
    clearTimeout(saveTimer);
    saveTimer = setTimeout(saveText, 1100);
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
  activeStep = null;
  disarm();
  clearTimeout(saveTimer);
}

// scenarioBuilds is what the open scenario writes, for the flow to light.
export function scenarioBuilds() {
  return current?.view?.builds || [];
}

async function load(id) {
  el.panel.hidden = false;
  activeStep = null;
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
  // L'étape en cours de composition reste celle qu'on avait choisie, si elle
  // existe encore après le changement qu'on vient d'enregistrer.
  if (activeStep !== null && !stepAt(activeStep)) activeStep = null;
  renderSteps(v);
  renderRuns(res);
  if (activeStep !== null) hooks.onLit(stepAt(activeStep)?.builds || []);

  el.text.value = res.text || "";
  el.raw.readOnly = !res.editable;
  el.raw.value = JSON.stringify(res.settings || {}, null, 2);
  paintRaw();
  syncGutter(el.gutter, el.raw);
  renderCompareControl();
  // Une comparaison portait sur la définition d'avant : on la relit au clic
  // plutôt que de montrer une réponse sur un scénario qui a changé depuis.
  if (compare) compare = null;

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

// BUILD_MODES sont les modes qu'on propose, avec leurs mots. Un mode affiché
// sous sa constante DSS serait un contrôle qui demande de connaître DSS.
const BUILD_MODES = [
  ["RECURSIVE_BUILD", "ce qui manque en amont"],
  ["RECURSIVE_FORCED_BUILD", "tout l'amont, de force"],
  ["NON_RECURSIVE_FORCED_BUILD", "cet objet seul"],
];

function onStepClick(e) {
  const row = e.target.closest("[data-step]");
  if (!row) return;
  const index = Number(row.dataset.step);

  const chip = e.target.closest("[data-drop]");
  if (chip) {
    change({ objects: { index, drop: chip.dataset.drop } });
    return;
  }
  const act = e.target.closest("[data-act]");
  if (act) {
    switch (act.dataset.act) {
      case "up": change({ move: { index, to: index - 1 } }); return;
      case "down": change({ move: { index, to: index + 1 } }); return;
      case "copy": change({ copy: { index } }); return;
      case "drop": change({ remove: { index } }); return;
      case "toggle": change({ step: { index, enabled: row.dataset.on !== "1" } }); return;
      case "raw": toggleRaw(index); return;
    }
  }
  // Sinon : on choisit l'étape. Elle allume ce qu'elle construit, et devient
  // celle que Maj+clic compose.
  setActiveStep(activeStep === index ? null : index);
}

function setActiveStep(index) {
  activeStep = index;
  renderSteps(current?.view || {});
  const step = stepAt(index);
  hooks.onLit(step ? step.builds || [] : null);
}

function stepAt(index) {
  return (current?.view?.steps || []).find((s) => s.index === index) || null;
}

// toggleScenarioObject is Maj+click on the flow, when a build step is being
// composed. Returns true when it took the click.
export function toggleScenarioObject(node) {
  if (el.panel.hidden || !node || activeStep === null || !current?.editable) return false;
  const step = stepAt(activeStep);
  if (!step || step.effect !== "builds") return false;
  const held = (step.builds || []).includes(node.id);
  change(held
    ? { objects: { index: activeStep, drop: node.id } }
    : { objects: { index: activeStep, add: node.id, kind: hooks.objectKind(node) } });
  return true;
}

// stepCost is what this step's objects took, last time they were built. DSS
// keeps the durations in the job history and the steps in the scenario, and
// never puts the two together.
function stepCost(step) {
  let total = 0;
  let known = 0;
  for (const ref of step.builds || []) {
    const t = timingOf(ref);
    if (t) {
      total += t.lastMs;
      known++;
    }
  }
  if (!known) return "";
  const s = Math.round(total / 1000);
  const words = s < 90 ? `${s} s` : s < 5400 ? `${Math.round(s / 60)} min` : `${(s / 3600).toFixed(1)} h`;
  // Le ≈ n'est pas de la modestie : c'est la dernière durée connue de chaque
  // objet, pas une mesure de cette étape, et certains objets peuvent manquer.
  return known === (step.builds || []).length ? `≈ ${words}` : `≈ ${words} (sur ${known})`;
}

function renderSteps(v) {
  const steps = v.steps || [];
  if (!steps.length) {
    el.steps.innerHTML = `<p class="scen-empty">${escapeHTML(v.note
      || "Ce scénario n'a pas d'étapes lisibles.")}</p>`;
    return;
  }
  const editable = !!current?.editable;
  el.steps.innerHTML = steps.map((s) => renderStep(s, steps.length, editable)).join("");
}

function renderStep(s, count, editable) {
  const open = s.index === activeStep;
  const why = s.reason ? `<div class="scen-step-why">${escapeHTML(s.reason)}</div>` : "";
  const cost = stepCost(s);

  // La case n'est offerte que si l'instance porte elle-même l'état de l'étape.
  // La plupart ne le portent pas, et une case qui a l'air de marcher sans rien
  // écrire est pire que pas de case.
  const check = s.toggleable
    ? `<button class="scen-check" type="button" data-act="toggle"
         title="${s.enabled ? "Désactiver" : "Activer"} cette étape">${s.enabled ? "☑" : "☐"}</button>`
    : `<span class="scen-check scen-check-fixed" aria-hidden="true">·</span>`;

  const chips = (s.builds || [])
    .map((ref) => `<span class="scen-chip">${escapeHTML(ref)}${editable
      ? `<button class="scen-chip-x" type="button" data-drop="${escapeHTML(ref)}"
           aria-label="Retirer ${escapeHTML(ref)}">×</button>`
      : ""}</span>`)
    .join("");

  const modeSel = editable && s.effect === "builds"
    ? `<select class="scen-mode" data-mode="${s.index}" aria-label="Mode de construction">${
        BUILD_MODES.map(([value, words]) =>
          `<option value="${value}"${s.summary.includes(words) ? " selected" : ""}>${words}</option>`).join("")
      }</select>`
    : "";

  const tools = editable
    ? `<span class="scen-step-tools">
         <button type="button" data-act="up" ${s.index === 1 ? "disabled" : ""} title="Monter">↑</button>
         <button type="button" data-act="down" ${s.index === count ? "disabled" : ""} title="Descendre">↓</button>
         <button type="button" data-act="copy" title="Dupliquer cette étape">⧉</button>
         <button type="button" data-act="raw" title="Voir la définition de cette étape">⋯</button>
         <button type="button" data-act="drop" class="danger" title="Supprimer cette étape">✕</button>
       </span>`
    : "";

  const hint = open && s.effect === "builds" && editable
    ? `<div class="scen-pick-hint">Maj + clic sur une carte du flow pour l'ajouter ou la retirer</div>`
    : "";

  return `<div class="scen-step${s.enabled ? "" : " off"}${open ? " open" : ""}"
               data-step="${s.index}" data-on="${s.enabled ? 1 : 0}">
    <div class="scen-step-head" role="button" tabindex="0">
      ${check}
      <span class="scen-step-n">${s.index}</span>
      <span class="scen-step-body">
        <span class="scen-step-text">${escapeHTML(stepTitle(s, open))}</span>
        ${why}
      </span>
      ${cost ? `<span class="scen-step-cost" title="Dernière durée connue de ces objets">${escapeHTML(cost)}</span>` : ""}
      ${tools}
    </div>
    ${open ? `<div class="scen-step-open">
      ${chips ? `<div class="scen-chips">${chips}</div>` : ""}
      ${modeSel}
      ${hint}
      <pre class="scen-step-raw" data-raw="${s.index}" hidden></pre>
    </div>` : ""}
  </div>`;
}

// stepTitle est ce que fait l'étape. Repliée, elle nomme ses objets — c'est la
// seule chose qu'on lit d'une liste d'étapes. Ouverte, ils sont en puces juste
// dessous et les répéter ne dirait rien de plus.
function stepTitle(s, open) {
  if (s.effect !== "builds" || !open) return s.summary || s.type;
  const n = (s.builds || []).length;
  return n === 1 ? "Construit 1 objet" : `Construit ${n} objets`;
}

function toggleRaw(index) {
  const box = el.steps.querySelector(`[data-raw="${index}"]`);
  if (!box) return;
  if (!box.hidden) {
    box.hidden = true;
    return;
  }
  const steps = (current?.settings?.params?.steps) || [];
  box.textContent = JSON.stringify(steps[index - 1] ?? {}, null, 2);
  box.hidden = false;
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

// saveText envoie le paragraphe. Le serveur rend la définition telle qu'elle est
// maintenant, compare les deux, et n'applique que des changements nommés — donc
// ce qui atteint DSS reste la charge utile qui a été lue.
//
// Un refus laisse le texte tel quel : c'est ce que l'utilisateur a tapé, et
// l'écraser par le rendu lui reprendrait son édition en même temps qu'on lui
// explique pourquoi elle ne passe pas.
async function saveText() {
  if (!current || !current.editable) return;
  const sent = el.text.value;
  setStatus("saving", "Enregistrement…");
  try {
    const res = await apiPut("/api/scenario", {
      instance: ctx.instance, project: ctx.project, id: current.id, text: sent,
    });
    // Un texte qui n'a rien changé ne doit pas être réécrit sous le curseur.
    const moved = el.text.value !== sent;
    fill(res);
    if (moved) el.text.value = sent;
    setStatus("saved", "Enregistré");
    el.note.textContent = "";
  } catch (err) {
    setStatus("error", "Refusé");
    el.note.textContent = err.hint ? `${err.message} — ${err.hint}` : err.message;
  }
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
  el.modeSteps.setAttribute("aria-pressed", String(mode === "steps"));
  // La définition et le JSON sont la même question posée à deux niveaux de
  // détail, donc le même onglet : le second est derrière un bouton du premier.
  el.modeText.setAttribute("aria-pressed", String(mode === "text" || mode === "raw"));
  el.modeDiff.setAttribute("aria-pressed", String(mode === "diff"));

  el.steps.hidden = mode !== "steps";
  el.runs.hidden = mode !== "steps";
  el.textWrap.hidden = mode !== "text" && mode !== "raw";
  el.text.hidden = mode !== "text";
  el.rawWrap.hidden = mode !== "raw";
  el.diffWrap.hidden = mode !== "diff";
  // L'état et le déclencheur disparaissent pendant la comparaison : ils parlent
  // de cette instance-ci, et la question posée porte sur les deux.
  el.strip.hidden = mode === "diff";
  el.rawToggle.textContent = mode === "raw" ? "Voir la définition" : "Voir le JSON";
  if (mode === "raw") syncGutter(el.gutter, el.raw);
}

function copyText() {
  navigator.clipboard?.writeText(el.text.value || "").then(
    () => { el.note.textContent = "Définition copiée."; },
    () => { el.note.textContent = "Copie impossible."; },
  );
}

// ---- le même scénario, sur une autre instance ----
//
// Comparer deux définitions JSON répondrait par trois cents lignes dont les
// vingt qui comptent sont enterrées : `versionTag` diffère entre deux instances
// quoi qu'il arrive, et chaque `lastModifiedOn` aussi. C'est le paragraphe qu'on
// compare, parce que c'est lui qui est l'objet d'un déploiement.

function renderCompareControl() {
  const targets = current ? hooks.instancesToCompare() : [];
  el.modeDiff.hidden = !targets.length;
  el.modeDiff.textContent = compare ? compare.instance : "Comparer";
}

function askForComparison() {
  if (compare) {
    setMode("diff");
    return;
  }
  const targets = hooks.instancesToCompare();
  if (!targets.length) return;
  if (targets.length === 1) {
    compareAgainst(targets[0].name);
    return;
  }
  hooks.pickInstance(el.modeDiff.getBoundingClientRect(), targets, compareAgainst);
}

async function compareAgainst(instance) {
  if (!current) return;
  compare = { instance, loading: true };
  setMode("diff");
  renderCompareControl();
  el.diff.innerHTML = `<div class="ed-note">Lecture de ${escapeHTML(current.id)} sur ${escapeHTML(instance)}…</div>`;
  try {
    const answer = await api("/api/diff/scenario", {
      instance: ctx.instance, project: ctx.project, id: current.id, against: instance,
    });
    if (!current || compare?.instance !== instance) return;
    compare = { instance, ...answer };
  } catch (err) {
    compare = { instance, error: err.hint ? `${err.message} — ${err.hint}` : err.message };
  }
  renderCompareControl();
  renderScenarioDiff();
}

function renderScenarioDiff() {
  if (!compare) return;
  const other = escapeHTML(compare.instance);
  if (compare.error) {
    el.diff.innerHTML = `<div class="ed-note warn">${escapeHTML(compare.error)}</div>`;
    return;
  }
  if (compare.missing) {
    el.diff.innerHTML = compare.missing === "there"
      ? `<div class="ed-note warn">Ce scénario n'existe pas sur ${other}.</div>`
      : `<div class="ed-note warn">Ce scénario n'existe que sur ${other}.</div>`;
    return;
  }
  if (compare.identical) {
    el.diff.innerHTML = `<div class="ed-note">Même définition sur ${other}, ligne pour ligne.</div>`;
    return;
  }
  // Les mêmes classes que le diff d'une recipe : c'est le même objet à l'écran,
  // deux colonnes de numéros et une marque, et en inventer d'autres donnerait
  // deux diffs qui ne se ressemblent pas dans la même fenêtre.
  const lines = compare.lines || [];
  let widest = 0;
  for (const l of lines) widest = Math.max(widest, l.here || 0, l.there || 0);
  el.diff.style.setProperty("--gut-w", String(Math.max(widest, 1)).length + "ch");

  const gutter = (l, mark) =>
    `<span class="ed-side">` +
    `<span class="ed-num ed-num-here">${l.here || ""}</span>` +
    `<span class="ed-num ed-num-there">${l.there || ""}</span>` +
    `<span class="ed-mark">${mark}</span></span>`;

  el.diff.innerHTML = `<div class="ed-rows">` + lines
    .map((l) => {
      if (l.kind === "@") {
        return `<div class="ed-line ed-fold">${gutter(l, "")}<span>${escapeHTML(l.text)}</span></div>`;
      }
      const kind = l.kind === "+" ? "ed-add" : l.kind === "-" ? "ed-del" : "ed-keep";
      // Pas de coloration syntaxique : ce n'est pas du code, c'est une phrase
      // par ligne, et la grammaire de Python appliquée dessus colorerait des
      // mots français au hasard.
      return `<div class="ed-line ${kind}">${gutter(l, escapeHTML(l.kind.trim()))}` +
        `<code>${escapeHTML(l.text)}</code></div>`;
    })
    .join("") + `</div>`;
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
