// Where the night goes.
//
// A flow says what depends on what. It does not say what any of it costs, and on
// a project that builds for four hours that is the question — one that DSS can
// answer and nobody asks, because asking means opening twenty jobs and adding
// up. The server does the adding up; this shows it in the two forms it is worth
// having.
//
// **The heat.** Every card is painted by how long it took, on a ramp from the
// theme's green to its red. It settles an argument rather than starting one: the
// expensive corner of a project is almost never where people say it is, and one
// look ends the discussion.
//
// **The critical path.** The longest chain of durations through the flow, which
// is what a full run actually waits on. It is the only part of the list that
// says what to *do* — an hour shaved off anything not on that chain changes the
// end time by nothing at all. It is shown by lighting the chain on the flow,
// with the same mechanism a lineage uses, because it is the same kind of answer:
// a route through the project.

import { api, escapeHTML } from "./api.js";
import { closeOnOutside } from "./dismiss.js";

const $ = (id) => document.getElementById(id);

const el = {
  pill: $("timing-pill"),
  pillText: $("timing-pill-text"),
  panel: $("timing-panel"),
  title: $("timing-title"),
  summary: $("timing-summary"),
  critical: $("timing-critical"),
  coverage: $("timing-coverage"),
  list: $("timing-list"),
  close: $("timing-close"),
};

let ctx = { instance: null, project: null };
let onPainted = () => {};
let onPick = () => {};
let onCritical = () => {};
let current = null;
// La même lecture, faite en silence pour l'inspecteur. Séparée de `current`
// exprès : `current` veut dire « la vue Durées est allumée » — elle peint le
// flow, montre la pastille, ouvre le panneau —, et sélectionner un objet ne doit
// rien allumer de tout ça. Les deux répondent à timingOf().
let history = null;
let quiet = null;

export function initTiming(options = {}) {
  onPainted = options.onPainted || onPainted;
  onPick = options.onPick || onPick;
  onCritical = options.onCritical || onCritical;
}

export function setTimingContext({ instance, project }) {
  if (ctx.project !== project || ctx.instance !== instance) {
    history = null;
    quiet = null;
  }
  ctx.instance = instance;
  ctx.project = project;
}

export function isTimingOn() {
  return !!current;
}

// heatLevels is what the flow paints itself with: ref → 0..1 against the slowest
// object.
//
// The square root is the whole of the scale's design. Against a linear one, a
// project whose worst step is twelve minutes draws every three-second step at
// the very bottom of the ramp and the picture is two hot cards on a green field
// — true, and unreadable. The root lifts the middle without flattening the top,
// so the handful that matter still stand alone.
export function heatLevels() {
  if (!current || !current.slowest) return null;
  const out = new Map();
  for (const o of current.objects) {
    out.set(o.ref, Math.sqrt(o.lastMs / current.slowest));
  }
  return out;
}

// zoneHeat is the same answer for the zoom where the cards are gone.
//
// Against the *heaviest zone* rather than against the project's total, because
// what a box is being asked at that zoom is "is this the expensive one" — and a
// project split into eight zones would otherwise draw all eight pale.
export function zoneHeat() {
  if (!current || !current.zones || !current.zones.length) return null;
  const heaviest = current.zones[0].total || 1;
  const out = new Map();
  for (const z of current.zones) {
    out.set(z.id || "", {
      level: Math.sqrt(z.total / heaviest),
      share: z.share,
      // Two wordings, longest first: a wide box says what the zone costs *and*
      // how much of the wait is inside it, a narrow one says the cost. Picking
      // rather than truncating, because what gets cut off the end of the long
      // one is the half that says what to do.
      text: z.text,
      long: z.criticalText ? `${z.text} · ${z.criticalText} d'attente` : z.text,
      critical: z.critical > 0,
    });
  }
  return out;
}

// timingOf is what the inspector shows about one object.
export function timingOf(ref) {
  const src = current || history;
  if (!src) return null;
  return src.objects.find((o) => o.ref === ref) || null;
}

// ensureTimings lit l'historique des builds sans rien allumer.
//
// Une lecture par projet, partagée et gardée : l'inspecteur la demande à la
// première sélection, et la vue Durées la refait pour son compte parce qu'elle,
// elle veut aussi peindre.
//
// Et **sans les métriques**, contrairement à la vue Durées. Celle-ci en lit une
// par dataset pour que son total couvre le projet ; l'inspecteur n'a pas besoin
// de ça — il tient déjà la métrique de l'objet qu'il montre, par sa définition —
// et cinq cents lectures déclenchées par un clic sur une carte seraient un coût
// que personne n'a demandé. Ce qu'il vient chercher ici est la moyenne sur
// plusieurs builds, que seule l'historique porte.
export function ensureTimings() {
  if (current || history) return Promise.resolve(current || history);
  if (!ctx.project) return Promise.resolve(null);
  if (quiet) return quiet;
  const project = ctx.project;
  const inflight = api("/api/timing", { instance: ctx.instance, project })
    .then((t) => {
      // Une réponse sur un projet qu'on a quitté n'a rien à dire de celui-ci.
      if (ctx.project !== project) return null;
      history = t;
      return history;
    });
  quiet = inflight;
  inflight.catch(() => {}).finally(() => { if (quiet === inflight) quiet = null; });
  return inflight;
}

export function clearTiming() {
  current = null;
  // history survit : éteindre la vue Durées n'est pas oublier ce qu'on a lu, et
  // l'inspecteur continue de dire combien de temps un objet met.
  el.pill.hidden = true;
  el.panel.hidden = true;
  onPainted();
}

export async function loadTiming() {
  if (!ctx.project) return;
  el.pill.hidden = false;
  // Une lecture par dataset en plus des vingt jobs, d'où l'attente annoncée :
  // c'est ce que coûte un total qui couvre le projet plutôt qu'un cinquième.
  el.pillText.textContent = "Lecture des builds et des métriques…";
  try {
    const timing = await api("/api/timing", {
      instance: ctx.instance, project: ctx.project, deep: "1",
    });
    current = timing;
    render();
    onPainted();
  } catch (err) {
    current = null;
    el.pillText.textContent = "Durées indisponibles";
    el.pill.title = err.message;
    onPainted();
    throw err;
  }
}

// renderCoverage dit ce que le total couvre.
//
// Jamais replié, et jamais absent : l'historique s'arrête aux vingt derniers
// builds du projet, les métriques comblent le reste, et il reste des objets
// qu'aucune des deux ne date — ceux qui n'ont jamais été construits. Un total
// qui porte sur une partie du projet et ressemble à un total complet est un
// chiffre autour duquel on planifie une nuit de calcul.
function renderCoverage() {
  const text = current?.coverage || "";
  el.coverage.hidden = !text;
  if (!text) return;
  el.coverage.innerHTML = `<span class="ds-hint">${escapeHTML(text)}</span>`;
}

function render() {
  if (!current.objects || !current.objects.length) {
    el.pillText.textContent = "Aucun build dans l'historique";
    el.pill.title = "";
    el.list.innerHTML = `<li class="diff-empty">DSS ne garde aucun build terminé pour ce projet : il n'y a rien à mesurer.</li>`;
    el.summary.textContent = "";
    el.critical.hidden = true;
    renderCoverage();
    return;
  }
  el.pillText.textContent = `Durées · ${current.totalText}`;
  el.pill.title = `${current.jobs} builds lus`;

  el.title.textContent = `Durées · ${current.jobs} builds`;
  // Two numbers, and the gap between them is the answer to "does this project
  // parallelise": the sum is the work, the chain is the wait.
  el.summary.innerHTML =
    `<span><b>${escapeHTML(current.totalText)}</b> de calcul en tout</span>` +
    (current.criticalText
      ? `<span><b>${escapeHTML(current.criticalText)}</b> sur le chemin le plus long</span>`
      : "");

  renderCoverage();

  const chain = current.critical || [];
  el.critical.hidden = !chain.length;
  if (chain.length) {
    el.critical.innerHTML =
      `<span class="ds-hint">Le build ne peut pas finir avant cette chaîne de
        ${chain.length} objets. Raccourcir ce qui n'en fait pas partie ne change rien.</span>
       <button id="timing-show" class="btn btn-tiny" type="button">Montrer la chaîne</button>`;
    $("timing-show").addEventListener("click", () => onCritical(chain));
  }

  const slowest = current.slowest || 1;
  el.list.innerHTML = current.objects
    .slice(0, 40)
    .map((o) => {
      const share = Math.max(2, Math.round((o.lastMs / slowest) * 100));
      const onPath = chain.includes(o.ref);
      return `<li class="timing-item${onPath ? " timing-critical" : ""}" data-ref="${escapeHTML(o.ref)}">
        <div class="timing-row">
          <span class="timing-name">${escapeHTML(o.ref)}</span>
          <span class="timing-ms">${escapeHTML(human(o.lastMs))}</span>
        </div>
        <div class="timing-bar"><span style="width:${share}%"></span></div>
        <span class="timing-sub">${o.fromMetric
          ? "dernier build, d'après sa métrique"
          : `moyenne ${escapeHTML(human(o.meanMs))} sur ${o.runs} build${o.runs > 1 ? "s" : ""}`
        }${onPath ? " · sur le chemin le plus long" : ""}</span>
      </li>`;
    })
    .join("");
}

// human says a duration the way the server does. Kept in step with Humanise in
// internal/dss on purpose: the bars are rendered here, and a round trip per row
// to have the server spell them would be absurd.
function human(ms) {
  if (!ms || ms <= 0) return "";
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  if (ms < 3_600_000) {
    return `${Math.floor(ms / 60_000)} min ${String(Math.floor((ms % 60_000) / 1000)).padStart(2, "0")} s`;
  }
  return `${Math.floor(ms / 3_600_000)} h ${String(Math.floor((ms % 3_600_000) / 60_000)).padStart(2, "0")} min`;
}

// ---- wiring ----

el.pill.addEventListener("click", () => {
  if (!current) return;
  el.panel.hidden = !el.panel.hidden;
  el.pill.setAttribute("aria-expanded", String(!el.panel.hidden));
});

el.close.addEventListener("click", () => {
  el.panel.hidden = true;
  el.pill.setAttribute("aria-expanded", "false");
});

el.list.addEventListener("click", (e) => {
  const item = e.target.closest(".timing-item");
  if (item) onPick(item.dataset.ref);
});

closeOnOutside({
  isOpen: () => !el.panel.hidden,
  inside: "#timing-panel, #timing-pill",
  close: () => {
    el.panel.hidden = true;
    el.pill.setAttribute("aria-expanded", "false");
  },
});
