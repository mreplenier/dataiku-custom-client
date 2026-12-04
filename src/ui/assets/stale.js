// Whether the flow on screen is still the project's.
//
// The flow is read once, when the project opens, and looks current for as long
// as it stays there. The server says what others did since — the project's
// activity feed, not a guess at what a reload would change — and a pill beside
// the zoom offers the reload when there is something. Asked when the window
// comes back to the front, which is when someone may have been working
// elsewhere, and now and then while it stays there.
//
// The point asked from is the newest action of the feed at the time the flow
// was read, on DSS's clock: this machine's may not agree with the server's.

import { tr } from "./i18n.js";
import { api } from "./api.js";

const EVERY = 120000;

const el = {};
let target = null;
let hooks = { current: () => null, reload: () => {} };
let timer = 0;
let inFlight = false;

export function initStale(options) {
  hooks = { ...hooks, ...options };
  el.btn = document.getElementById("stale-btn");
  el.text = document.getElementById("stale-text");
  el.btn.addEventListener("click", () => {
    el.btn.hidden = true;
    hooks.reload();
  });
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") check();
  });
  window.addEventListener("focus", () => check());
}

// watchStale starts from a flow just read: what happens from now on is what the
// picture does not show. A baseline that cannot be read leaves nothing to
// compare with, and the pill stays away rather than guess.
export async function watchStale(instance, project) {
  clearInterval(timer);
  el.btn.hidden = true;
  const mine = { instance, project, since: 0 };
  target = mine;
  try {
    const res = await api("/api/flow/stale", { instance, project });
    if (target !== mine) return;
    mine.since = res.newest || 0;
  } catch {
    return;
  }
  timer = setInterval(() => check(), EVERY);
}

async function check() {
  const mine = target;
  if (!mine || !mine.since || inFlight || document.visibilityState !== "visible") return;
  const now = hooks.current();
  if (!now || now.project !== mine.project || now.instance !== mine.instance) {
    el.btn.hidden = true;
    return;
  }
  inFlight = true;
  try {
    const res = await api("/api/flow/stale", { instance: mine.instance, project: mine.project, since: String(mine.since) });
    if (target !== mine) return;
    render(res);
  } catch {
    // An unreadable feed leaves the last answer where it was: it is not a claim
    // that nothing changed, and not one that something did.
  } finally {
    inFlight = false;
  }
}

function render(res) {
  const objects = res.objects || [];
  el.btn.hidden = objects.length === 0;
  if (!objects.length) return;
  const n = objects.length;
  el.text.textContent = tr(`${n}${res.more ? "+" : ""} object${n > 1 ? "s" : ""} changed by others`, `${n}${res.more ? "+" : ""} objet${n > 1 ? "s" : ""} modifié${n > 1 ? "s" : ""} par d'autres`);
  const who = (login) => res.people?.[login] || login;
  const lines = objects.slice(0, 8).map((o) =>
    `${o.name} (${o.type.toLowerCase()}) · ${(o.actions || []).join(", ")} · ${(o.users || []).map(who).join(", ")}`);
  if (objects.length > lines.length) lines.push(tr(`… and ${objects.length - lines.length} more`, `… et ${objects.length - lines.length} autres`));
  if (res.meUnread) lines.push(tr(`Your own actions are counted: ${res.meUnread}.`, `Vos propres actions sont comptées : ${res.meUnread}.`));
  lines.push(tr("Click: reload the flow from DSS (R).", "Clic : recharger le flow depuis DSS (R)."));
  el.btn.title = lines.join("\n");
}
