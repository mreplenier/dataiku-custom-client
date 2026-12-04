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

import { tr } from "./i18n.js";
import { api, escapeHTML } from "./api.js";
import { closeOnOutside } from "./dismiss.js";
import { morphPop, openOnAnswer } from "./motion.js";

const $ = (id) => document.getElementById(id);

const el = {
  btn: $("timing-btn"),
  panel: $("timing-panel"),
  title: $("timing-title"),
  summary: $("timing-summary"),
  critical: $("timing-critical"),
  coverage: $("timing-coverage"),
  list: $("timing-list"),
  clear: $("timing-clear"),
};

let ctx = { instance: null, project: null };
let onPainted = () => {};
let onPick = () => {};
let onCritical = () => {};
let current = null;
// Which read is the live one. A read that comes back after the view was cleared,
// or after a newer one started, must not repaint the flow behind the user.
let seq = 0;

export function initTiming(options = {}) {
  onPainted = options.onPainted || onPainted;
  onPick = options.onPick || onPick;
  onCritical = options.onCritical || onCritical;
}

export function setTimingContext({ instance, project }) {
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
      long: z.criticalText ? tr(`${z.text} · ${z.criticalText} of waiting`, `${z.text} · ${z.criticalText} d'attente`) : z.text,
      critical: z.critical > 0,
    });
  }
  return out;
}

export function clearTiming() {
  seq++;
  current = null;
  el.btn.setAttribute("aria-pressed", "false");
  closeTimingPanel();
  onPainted();
}

export function isTimingPanelOpen() {
  return !el.panel.hidden;
}

export function openTimingPanel() {
  morphPop(el.btn, el.panel, true, () => {
    el.panel.hidden = false;
    el.btn.setAttribute("aria-expanded", "true");
  });
}

export function closeTimingPanel() {
  morphPop(el.btn, el.panel, false, () => {
    el.panel.hidden = true;
    el.btn.setAttribute("aria-expanded", "false");
  });
}

// loadTiming reads the durations and opens the list on them. A failure is
// said in the list, where the eye already is, rather than in a toast.
export async function loadTiming() {
  if (!ctx.project) return;
  // A second press while the first read is out would start it again; the
  // answer is already on its way.
  if (el.btn.getAttribute("aria-busy") === "true") return;
  const mine = ++seq;
  current = null;
  const reading = api("/api/timing", {
    instance: ctx.instance, project: ctx.project, deep: "1",
  });
  // Une lecture par dataset en plus des vingt jobs, d'où l'attente annoncée :
  // c'est ce que coûte un total qui couvre le projet plutôt qu'un cinquième.
  await openOnAnswer({
    mine: () => mine === seq,
    reading, label: tr("Durations", "Durées"), btn: el.btn, panel: el.panel,
    waiting: () => {
      el.title.textContent = tr("Durations", "Durées");
      el.summary.textContent = "";
      el.coverage.hidden = true;
      el.critical.hidden = true;
      el.list.innerHTML = tr(`<li class="diff-empty">Reading the builds and the metrics…</li>`, `<li class="diff-empty">Lecture des builds et des métriques…</li>`);
    },
    open: openTimingPanel,
    fill: (timing) => {
      current = timing;
      el.btn.setAttribute("aria-pressed", "true");
      render();
    },
    fail: (err) => {
      el.list.innerHTML = tr(`<li class="diff-empty">Durations unavailable: ${escapeHTML(err.message)}</li>`, `<li class="diff-empty">Durées indisponibles : ${escapeHTML(err.message)}</li>`);
    },
  });
  onPainted();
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
    el.list.innerHTML = tr(`<li class="diff-empty">DSS keeps no finished build for this project: there is nothing to measure.</li>`, `<li class="diff-empty">DSS ne garde aucun build terminé pour ce projet : il n'y a rien à mesurer.</li>`);
    el.summary.textContent = "";
    el.critical.hidden = true;
    renderCoverage();
    return;
  }
  el.title.textContent = tr(`Durations · ${current.jobs} builds`, `Durées · ${current.jobs} builds`);
  // Two numbers, and the gap between them is the answer to "does this project
  // parallelise": the sum is the work, the chain is the wait.
  el.summary.innerHTML =
    tr(`<span><b>${escapeHTML(current.totalText)}</b> of computing in all</span>`, `<span><b>${escapeHTML(current.totalText)}</b> de calcul en tout</span>`) +
    (current.criticalText
      ? tr(`<span><b>${escapeHTML(current.criticalText)}</b> on the longest path</span>`, `<span><b>${escapeHTML(current.criticalText)}</b> sur le chemin le plus long</span>`)
      : "");

  renderCoverage();

  const chain = current.critical || [];
  el.critical.hidden = !chain.length;
  if (chain.length) {
    el.critical.innerHTML =
      tr(`<span class="ds-hint">The build cannot finish before this chain of
        ${chain.length} objects. Shortening what is not part of it changes nothing.</span>
       <button id="timing-show" class="btn btn-tiny" type="button">Show the chain</button>`, `<span class="ds-hint">Le build ne peut pas finir avant cette chaîne de
        ${chain.length} objets. Raccourcir ce qui n'en fait pas partie ne change rien.</span>
       <button id="timing-show" class="btn btn-tiny" type="button">Montrer la chaîne</button>`);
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
          ? tr("last build, from its metric", "dernier build, d'après sa métrique")
          : tr(`average ${escapeHTML(human(o.meanMs))} over ${o.runs} build${o.runs > 1 ? "s" : ""}`, `moyenne ${escapeHTML(human(o.meanMs))} sur ${o.runs} build${o.runs > 1 ? "s" : ""}`)
        }${onPath ? tr(" · on the longest path", " · sur le chemin le plus long") : ""}</span>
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

el.clear.addEventListener("click", clearTiming);

el.list.addEventListener("click", (e) => {
  const item = e.target.closest(".timing-item");
  if (item) onPick(item.dataset.ref);
});

closeOnOutside({
  isOpen: () => !el.panel.hidden,
  inside: "#timing-panel, #timing-btn",
  close: closeTimingPanel,
});
