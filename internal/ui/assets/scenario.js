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
import { highlight, isHighlightable } from "./highlight.js";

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
  grip: $("insp-grip"),
  compare: $("scen-compare"),
  modeRead: $("scen-mode-read"),
  modeDiff: $("scen-mode-diff"),
  diff: $("scen-diff"),
};

let ctx = { instance: null, project: null, dssURL: () => "#" };
let hooks = {
  onLight: () => {},
  onClosed: () => {},
  // Supplied by app.js, which owns the instance list and the menu — the same
  // arrangement as the recipe editor's and the dataset panel's.
  instancesToCompare: () => [],
  openInstanceMenu: null,
};
let current = null;
// Le jeton de requête : ouvrir un scénario puis un autre avant que le premier
// réponde afficherait le premier par-dessus le second.
let token = 0;
// The comparison asked on this scenario: which instance, and what came back.
// Dropped whenever another scenario is opened — it is an answer about one
// scenario on one pair of instances.
let compare = null;
// The steps and triggers whose fields are folded away, as "steps:3". Kept
// outside the markup so that going back and forth between the scenario and its
// comparison does not unfold what was folded; dropped with the comparison.
let folded = new Set();

export function initScenario(options = {}) {
  hooks = { ...hooks, ...options };
  el.run.addEventListener("click", runScenario);
  el.modeRead.addEventListener("click", showRead);
  el.modeDiff.addEventListener("click", () => {
    // Already read against the one instance there is: show it again rather
    // than read it twice.
    if (compare && !compare.loading && hooks.instancesToCompare().length === 1) {
      showDiff();
      return;
    }
    askForComparison();
  });
  // Folding is laid out on the markup already there rather than by rendering
  // again: a re-render would put the panel back at the top of a long list,
  // under the step that was just folded.
  el.diff.addEventListener("click", (e) => {
    const all = e.target.closest("[data-fold-all]");
    if (all) {
      const list = all.closest(".scen-sec").querySelectorAll("[data-fold]");
      const fold = [...list].some((b) => b.getAttribute("aria-expanded") === "true");
      for (const b of list) setFolded(b, fold);
      syncFoldAll(all.closest(".scen-sec"));
      return;
    }
    const toggle = e.target.closest("[data-fold]");
    if (!toggle) return;
    setFolded(toggle, toggle.getAttribute("aria-expanded") === "true");
    syncFoldAll(toggle.closest(".scen-sec"));
  });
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
  el.aside.classList.remove("inspector-wide", "inspector-code");
  el.grip.hidden = true;
  compare = null;
  el.run.hidden = true;
  el.aside.hidden = true;
  current = null;
  token++;
  hooks.onClosed();
}

// openScenarioId shows one scenario. compareWith opens it straight on its
// comparison with that instance — the way in from the flow comparison's list,
// where the question being asked is already "what differs".
export async function openScenarioId(id, { compareWith = null } = {}) {
  const mine = ++token;
  compare = null;
  showRead();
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
  if (compareWith) compareAgainst(compareWith);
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
  renderCompareControl();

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

// ---- the same scenario, on another instance ----
//
// What the recipe editor does for code and the dataset panel for columns: the
// flow comparison says a scenario differs, this says how — its state, its
// triggers, its steps down to the field, its script. Everything is computed in
// Go; this lays it out.

function renderCompareControl() {
  const targets = current ? hooks.instancesToCompare() : [];
  el.compare.hidden = !targets.length;
  if (!targets.length) return;
  const on = !el.diff.hidden;
  el.modeRead.setAttribute("aria-pressed", String(!on));
  el.modeDiff.setAttribute("aria-pressed", String(on));
  el.modeDiff.textContent = compare ? compare.instance : "Comparer";
}

function askForComparison() {
  const targets = hooks.instancesToCompare();
  if (!targets.length) return;
  if (targets.length === 1 || !hooks.openInstanceMenu) {
    compareAgainst(targets[0].name);
    return;
  }
  const box = el.modeDiff.getBoundingClientRect();
  hooks.openInstanceMenu({
    x: box.left,
    y: box.bottom + 6,
    items: [
      { head: "Comparer ce scénario à" },
      ...targets.map((inst) => ({
        label: inst.name,
        title: inst.url,
        run: () => compareAgainst(inst.name),
      })),
    ],
  });
}

async function compareAgainst(instance) {
  if (!current) return;
  const id = current.id;
  const mine = token;
  compare = { instance, loading: true };
  folded = new Set();
  showDiff();
  try {
    const answer = await api("/api/diff/scenario", {
      instance: ctx.instance,
      project: ctx.project,
      id,
      against: instance,
    });
    if (mine !== token || !compare || compare.instance !== instance) return;
    compare = { instance, ...answer };
  } catch (err) {
    if (mine !== token || !compare || compare.instance !== instance) return;
    compare = { instance, error: err.hint ? `${err.message} — ${err.hint}` : err.message };
  }
  renderDiff();
  renderCompareControl();
}

// The comparison carries code — a query, a script — so while it is shown the
// inspector takes the width of the panels that carry code, grip included.
function showDiff() {
  for (const sec of [el.when, el.steps, el.runs]) sec.hidden = true;
  el.note.hidden = true;
  el.diff.hidden = false;
  el.aside.classList.add("inspector-code");
  el.grip.hidden = false;
  renderDiff();
  renderCompareControl();
}

function showRead() {
  for (const sec of [el.when, el.steps, el.runs]) sec.hidden = false;
  el.diff.hidden = true;
  el.aside.classList.remove("inspector-code");
  el.grip.hidden = true;
  if (current) {
    const note = current.view?.note || (current.editable ? "" : current.reason);
    el.note.hidden = !note;
  }
  renderCompareControl();
}

// Not the ed-* classes: a part holds field rows that carry those, and a tint
// rule written for a row would reach every row nested under the part.
const KIND_CLASS = { "+": "add", "-": "del", "~": "changed", " ": "same" };

function renderDiff() {
  if (!compare) return;
  const other = escapeHTML(compare.instance);
  if (compare.loading) {
    el.diff.innerHTML = `<p class="scen-empty">Lecture de ${escapeHTML(current?.id || "")} sur ${other}…</p>`;
    return;
  }
  if (compare.error) {
    el.diff.innerHTML = `<p class="scen-diff-summary warn">${escapeHTML(compare.error)}</p>`;
    return;
  }
  const d = compare;
  const out = [
    `<p class="scen-diff-summary${d.identical ? "" : " warn"}">${escapeHTML(d.summary)}</p>`,
    // Which side is which, once: every mark below is read against it.
    `<p class="scen-diff-legend"><span class="scen-lmark add">+</span> ${escapeHTML(d.here)}
       · <span class="scen-lmark del">−</span> ${escapeHTML(d.there)}
       · <span class="scen-lmark changed">~</span> sur les deux, différent</p>`,
  ];

  const state = [];
  const onOff = (on) => (on ? "actif" : "inactif");
  if (d.hereActive !== d.thereActive) {
    state.push(fieldBlock({ kind: "~", path: "active", here: onOff(d.hereActive), there: onOff(d.thereActive) }));
  }
  if (d.hereType !== d.thereType) {
    state.push(fieldBlock({ kind: "~", path: "type", here: d.hereType || "?", there: d.thereType || "?" }));
  }
  if (state.length) {
    out.push(section("État", "", state.join("")));
  }

  out.push(section("Quand", d.triggers.length,
    d.triggers.length
      ? `<ol class="scen-dparts">${d.triggers.map((p, i) => partRow(p, triggerWords, `triggers:${i}`)).join("")}</ol>`
      : `<p class="scen-empty">Aucun déclencheur d'un côté comme de l'autre.</p>`));

  if (d.steps.length || !d.script) {
    out.push(section("Étapes", d.steps.length,
      d.steps.length
        ? `<ol class="scen-dparts">${d.steps.map((p, i) => partRow(p, stepWords, `steps:${i}`)).join("")}</ol>`
        : `<p class="scen-empty">Aucune étape d'un côté comme de l'autre.</p>`));
  }

  if (d.script) out.push(section("Script", "", scriptBlock(d.script)));

  if (d.settings.length) {
    out.push(section("Réglages", d.settings.length,
      `<div class="scen-dfields">${d.settings.map(fieldBlock).join("")}</div>`));
  }

  // What "identiques" did not look at, said rather than implied.
  if (d.ignored?.length) {
    out.push(`<p class="scen-empty">Non comparé : ${d.ignored.map(escapeHTML).join(", ")} — l'historique
      que chaque instance tient de sa propre copie.</p>`);
  }
  // Set aside by a setting rather than by construction: said in those words,
  // since the two sides may well differ there.
  if (d.waived?.length) {
    out.push(`<p class="scen-empty">Écarté dans les réglages : ${d.waived.map(escapeHTML).join(", ")} — l'utilisateur
      sous lequel le scénario s'exécute.</p>`);
  }
  el.diff.innerHTML = out.join("");
}

// section lays out one part of the comparison. When it holds two or more
// foldable rows it offers to fold or unfold them all at once: on a scenario of
// twenty steps, folding them one by one is the chore the control is for.
function section(title, count, body) {
  const n = count === "" ? "" : `<span class="scen-count">${count}</span>`;
  const foldable = (body.match(/data-fold="/g) || []).length;
  const all = foldable >= 2
    ? `<button class="btn btn-quiet btn-tiny scen-fold-all" type="button" data-fold-all="1">${foldAllWord(body)}</button>`
    : "";
  return `<div class="scen-sec"><div class="scen-sec-head">${title}${n}${all}</div>${body}</div>`;
}

// Unfold all when every row is folded, fold all otherwise — the word says what
// a click will do.
function foldAllWord(html) {
  return /aria-expanded="true"/.test(html) ? "Tout replier" : "Tout déplier";
}

function setFolded(toggle, fold) {
  toggle.setAttribute("aria-expanded", String(!fold));
  const fields = toggle.parentElement.querySelector(".scen-dfields");
  if (fields) fields.hidden = fold;
  if (fold) folded.add(toggle.dataset.fold);
  else folded.delete(toggle.dataset.fold);
}

function syncFoldAll(sec) {
  const all = sec?.querySelector("[data-fold-all]");
  if (!all) return;
  const open = [...sec.querySelectorAll("[data-fold]")].some((b) => b.getAttribute("aria-expanded") === "true");
  all.textContent = open ? "Tout replier" : "Tout déplier";
}

function triggerWords(t) {
  return { title: t.summary || t.type, sub: t.active ? "" : "inactif" };
}

function stepWords(s) {
  const sub = [s.summary && s.summary !== s.name ? s.summary : "", s.enabled ? "" : "désactivée"]
    .filter(Boolean).join(" · ");
  return { title: s.name || s.summary || s.type, sub, index: s.index };
}

// partRow is one trigger or step of either side. A part both sides carry the
// same way is kept, dimmed: steps are an order, and the changed one is read
// between the two that frame it.
function partRow(p, words, key) {
  const v = words(p.here || p.there);
  let where = "";
  if (p.kind === "+") where = `seulement sur ${escapeHTML(compare.here)}`;
  if (p.kind === "-") where = `seulement sur ${escapeHTML(compare.there)}`;
  // A step's place on each side, when both have it and it moved.
  let num = "";
  if (v.index !== undefined) {
    const a = p.here?.index;
    const b = p.there?.index;
    num = a && b && a !== b ? `${a}→${b}` : String(a || b);
  }
  const n = (p.fields || []).length;
  const shut = folded.has(key);
  const fields = n
    ? `<div class="scen-dfields"${shut ? " hidden" : ""}>${p.fields.map(fieldBlock).join("")}</div>`
    : "";
  const inner = `
          ${num ? `<span class="scen-dnum">${num}</span>` : ""}
          <span class="scen-action">${softBreak(v.title)}</span>
          ${v.sub ? `<span class="scen-dsub">${escapeHTML(v.sub)}</span>` : ""}
          ${where ? `<span class="scen-dwhere">${where}</span>` : ""}`;
  // Only a row with fields folds, and its head is then the button: the whole
  // line is the target, and the count stays in it so a folded row still says
  // how much it hides.
  const head = n
    ? `<button class="scen-dhead scen-dtoggle" type="button" data-fold="${key}" aria-expanded="${!shut}">
          <svg class="scen-chevron" width="8" height="8" viewBox="0 0 8 8" aria-hidden="true">
            <path d="M2.5 1.5L5.5 4l-3 2.5" fill="none" stroke="currentColor" stroke-width="1.3"
                  stroke-linecap="round" stroke-linejoin="round"/>
          </svg>${inner}
          <span class="scen-dcount">${n} champ${n > 1 ? "s" : ""}</span>
        </button>`
    // The chevron's room is kept on a row that does not fold, or the step
    // numbers step in and out down the list.
    : `<div class="scen-dhead"><span class="scen-chevron" aria-hidden="true"></span>${inner}</div>`;
  return `<li class="scen-dpart ${KIND_CLASS[p.kind] || ""}">
      <span class="scen-dmark">${p.kind === " " ? "" : escapeHTML(p.kind === "-" ? "−" : p.kind)}</span>
      <div class="scen-dbody">
        ${head}
        ${fields}
      </div>
    </li>`;
}

// fieldBlock is one field that differs, under its path. A body of several lines
// — a query, a script — comes back from Go already compared line by line.
function fieldBlock(f) {
  const lang = languageOf(f.path);
  const block = f.lines?.length
    ? numberedBlock(f.lines, lang)
    : codeBlock(valueRows(f.kind, f.here, f.there, lang));
  return `<div class="scen-dfield"><div class="scen-dpath">${softBreak(f.path)}</div>${block}</div>`;
}

function scriptBlock(s) {
  if (s.note) return `<p class="scen-diff-summary warn">${escapeHTML(s.note)}</p>`;
  if (s.identical) return `<p class="scen-empty">Le même script des deux côtés, ligne pour ligne.</p>`;
  if (s.tooLong) {
    return `<p class="scen-diff-summary warn">Les deux scripts diffèrent, mais sont trop longs pour être
      comparés ligne à ligne.</p>`;
  }
  return numberedBlock(s.lines || [], "python");
}

// A path ending in the name of a query or a script is coloured as one; anything
// else is a value, and a value painted as Python would claim to be code.
function languageOf(path) {
  const leaf = path.split(".").pop().toLowerCase();
  if (leaf.includes("sql")) return "sql_query";
  if (leaf === "script" || leaf === "code") return "python";
  return "";
}

function code(text, lang) {
  return lang && isHighlightable(text) ? highlight(text, lang) : escapeHTML(text);
}

function codeBlock(rows, style = "") {
  return `<div class="scen-dcode"${style}><div class="ed-rows">${rows}</div></div>`;
}

// numberedBlock is a line-by-line comparison with both sides' line numbers,
// its gutter as wide as the highest of them — the recipe diff's rule.
function numberedBlock(lines, lang) {
  let widest = 1;
  for (const l of lines) widest = Math.max(widest, l.here || 0, l.there || 0);
  const style = ` style="--gut-w: ${String(widest).length}ch"`;
  return codeBlock(lines.map((l) => lineRow(l, lang)).join(""), style);
}

function valueRows(kind, here, there, lang) {
  const rows = [];
  if (kind !== "-") rows.push(`<div class="ed-line ed-add"><span class="ed-side"><span class="ed-mark">+</span></span><code>${code(here ?? "", lang)}</code></div>`);
  if (kind !== "+") rows.push(`<div class="ed-line ed-del"><span class="ed-side"><span class="ed-mark">−</span></span><code>${code(there ?? "", lang)}</code></div>`);
  return rows.join("");
}

function lineRow(l, lang) {
  const side = (mark) =>
    `<span class="ed-side"><span class="ed-num ed-num-here">${l.here || ""}</span>` +
    `<span class="ed-num ed-num-there">${l.there || ""}</span><span class="ed-mark">${mark}</span></span>`;
  if (l.kind === "@") return `<div class="ed-line ed-fold">${side("")}<span>${escapeHTML(l.text)}</span></div>`;
  const kind = l.kind === "+" ? "ed-add" : l.kind === "-" ? "ed-del" : "ed-keep";
  const mark = l.kind === "-" ? "−" : l.kind.trim();
  return `<div class="ed-line ${kind}">${side(mark)}<code>${code(l.text, lang)}</code></div>`;
}
