// L'instance entière, en un seul flow.
//
// Le flow d'un projet s'arrête à la frontière du projet parce que celui de DSS
// s'y arrête : un objet qu'un autre projet possède arrive comme une référence
// avec rien derrière. Ce qui rend la question qu'on se pose vraiment avant de
// toucher à quoi que ce soit — qui lit cette table — sans réponse depuis
// n'importe quel flow, ici comme dans DSS.
//
// Alors on demande tous les projets d'un coup, et la réponse se prend comme
// celle d'une isolation : un flow à part entière, disposé avec une bande par
// projet. Rien n'est deviné — le lien qui part de SINISTRES.portefeuille vers
// TARIFICATION existe parce que le graphe de TARIFICATION le dit lui-même.
//
// Ce que la vue ne couvre pas a son propre affichage, et il ne se replie pas :
// un flow auquel il manque trois des quatorze projets d'une instance ressemble
// exactement à un flow complet.

import { api, escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  pill: $("instance-pill"),
  pillText: $("instance-pill-text"),
  panel: $("instance-panel"),
  title: $("instance-title"),
  summary: $("instance-summary"),
  lost: $("instance-lost"),
  list: $("instance-list"),
  close: $("instance-close"),
  leave: $("instance-leave"),
};

let ctx = { instance: null, project: null };
let hooks = { onAdopt: () => {}, onLeave: () => {}, onLeaveRequested: () => {}, onOpenProject: () => {} };
let current = null;

export function initInstance(options = {}) {
  hooks = { ...hooks, ...options };

  el.pill.addEventListener("click", () => (el.panel.hidden ? openPanel() : closeInstancePanel()));
  el.close.addEventListener("click", closeInstancePanel);
  // Not this module's leaveInstanceView: that one only drops what is kept here
  // and hides the pill, which would leave the instance flow on the canvas with
  // every guard that depends on this view already switched off. Putting a
  // project's flow back is the caller's to do.
  el.leave.addEventListener("click", () => hooks.onLeaveRequested());
  el.list.addEventListener("click", (e) => {
    const item = e.target.closest("[data-project]");
    if (!item) return;
    closeInstancePanel();
    hooks.onOpenProject(item.dataset.project);
  });
}

export function setInstanceContext({ instance, project }) {
  ctx.instance = instance;
  if (project !== undefined) ctx.project = project;
}

export function isInstanceView() {
  return current !== null;
}

export function isInstancePanelOpen() {
  return !el.panel.hidden;
}

// addressOf is where to send a request about a node.
//
// In an instance-wide flow there is no current project to fall back on: a node
// is nobody's local object, so its owner travels with it and its id is spelt
// PROJECTKEY.name. A project's own flow already spells the objects it borrows
// that way, which is why one rule covers both views.
export function addressOf(node, fallback) {
  const project = node.project || node.foreign || fallback || "";
  const prefix = project + ".";
  const name = project && node.id.startsWith(prefix) ? node.id.slice(prefix.length) : node.id;
  return { project, name };
}

// accept is asked once the answer is in and before anything is shown: the
// caller may have moved on to another flow while this one was in the air, and
// a superseded read must neither paint nor become the view.
export async function enterInstanceView({ refresh = false, accept = () => true } = {}) {
  const params = { instance: ctx.instance };
  if (refresh) params.refresh = "1";
  const flow = await api("/api/instance", params);
  if (!accept()) return null;
  current = { projects: flow.projects || [], lost: flow.lost || [], nodes: flow.nodes.length };
  render();
  hooks.onAdopt(flow);
  return current;
}

export function leaveInstanceView() {
  if (!current) return;
  current = null;
  closeInstancePanel();
  el.pill.hidden = true;
  hooks.onLeave();
}

export function closeInstancePanel() {
  el.panel.hidden = true;
  el.pill.setAttribute("aria-expanded", "false");
}

function openPanel() {
  if (!current) return;
  el.panel.hidden = false;
  el.pill.setAttribute("aria-expanded", "true");
}

function render() {
  const { projects, lost, nodes } = current;
  el.pill.hidden = false;
  // The count of what is *missing* is on the pill itself, not only inside the
  // panel: it is the one thing about this picture that cannot be seen by
  // looking at it.
  el.pillText.textContent = lost.length
    ? `Instance · ${projects.length} projets · ${lost.length} hors vue`
    : `Instance · ${projects.length} projets`;
  // Same channel the job pill uses to go red: a quiet pill says its state
  // through data-state, and a view missing projects is a state, not a style.
  el.pill.dataset.state = lost.length ? "warn" : "";
  el.title.textContent = `Instance ${ctx.instance}`;
  el.leave.textContent = ctx.project ? `Revenir à ${ctx.project}` : "Revenir à l'accueil";

  const datasets = projects.reduce((n, p) => n + p.datasets, 0);
  const recipes = projects.reduce((n, p) => n + p.recipes, 0);
  el.summary.innerHTML =
    `<span><b>${projects.length}</b> projets lus · <b>${nodes}</b> objets</span>` +
    `<span>${datasets} datasets, ${recipes} recipes</span>`;

  renderLost(lost);

  el.list.innerHTML = projects
    .map(
      (p) => `<li class="diff-item" data-project="${escapeHTML(p.key)}" role="button" tabindex="0">
        <div class="diff-row">
          <span class="diff-name">${escapeHTML(p.name || p.key)}</span>
          <span class="ds-count">${p.datasets + p.recipes + p.others}</span>
        </div>
        <div class="diff-reason">${escapeHTML(p.key)} · ${p.datasets} datasets, ${p.recipes} recipes</div>
      </li>`,
    )
    .join("");
}

// renderLost names every project the view does not hold, and why. Never folded
// behind a toggle: a reader who has to click to find out what is missing will
// read the picture as complete, which is the one way this view can mislead.
function renderLost(lost) {
  el.lost.hidden = lost.length === 0;
  if (!lost.length) return;
  el.lost.innerHTML =
    `<div class="instance-lost-head">${lost.length} projet${lost.length > 1 ? "s" : ""} hors de la vue</div>` +
    lost
      .map(
        (l) => `<div class="instance-lost-item">
          <b>${escapeHTML(l.name || l.key)}</b> — ${escapeHTML(l.reason)}
          ${l.referenced ? `<span class="diff-reason">des objets de ce projet sont pourtant lus ici : ils sont dessinés en pointillés, sans ce qui les produit.</span>` : ""}
        </div>`,
      )
      .join("");
}
