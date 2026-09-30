// A flow zone, edited.
//
// A zone is the one piece of a flow's structure that people made rather than
// the dependency graph, and the whole layout follows it — so its name and its
// colour are what the flow is read by, and a zone that outlived its purpose is
// a box that splits a flow for nothing. This panel renames it, recolours it,
// selects what it holds (to move it elsewhere, build it, delete it — the
// selection panel does the rest) and deletes it.
//
// Two rules shape it, both borrowed. It saves on demand, as the dataset panel
// does: half a name is not a name, and a zone renamed on every keystroke would
// relayout the flow on every keystroke. And deleting arms before it goes, as
// every destructive action here does — with the consequence written out: the
// objects are not deleted, they go back to the default zone.

import { apiDelete, apiPut, escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = {
  aside: $("inspector"),
  node: $("insp-node"),
  scen: $("insp-scen"),
  multi: $("insp-multi"),
  kind: $("insp-kind"),
  headName: $("insp-name"),
  panel: $("insp-zone"),
  summary: $("zn-summary"),
  name: $("zn-name"),
  colors: $("zn-colors"),
  save: $("zn-save"),
  note: $("zn-note"),
  select: $("zn-select"),
  del: $("zn-delete"),
  delNote: $("zn-delete-note"),
};

const ARM_TIMEOUT = 6000;

let ctx = { instance: null, project: null };
let hooks = {
  palette: () => [],
  // The objects the zone holds, by flow id.
  members: () => [],
  onSaved: async () => {},
  onDeleted: async () => {},
  onSelect: () => {},
  writable: () => [true, ""],
};

let zone = null; // {id, name, color} as the flow last had it
let color = "";
let armTimer = null;

export function initZonePanel(options = {}) {
  hooks = { ...hooks, ...options };
}

export function setZoneContext({ instance, project }) {
  ctx.instance = instance;
  ctx.project = project;
}

export function isZonePanelOpen() {
  return !el.panel.hidden;
}

export function openedZone() {
  return isZonePanelOpen() ? zone?.id : null;
}

// openZonePanel shows a zone in the inspector, in place of the object body.
export function openZonePanel(z) {
  if (!z || !z.id) return;
  const same = zone && zone.id === z.id;
  zone = { id: z.id, name: z.name || z.id, color: z.color || "" };
  el.aside.hidden = false;
  el.node.hidden = true;
  el.scen.hidden = true;
  el.multi.hidden = true;
  el.panel.hidden = false;
  el.aside.classList.add("inspector-multi");
  el.kind.textContent = "zone";
  el.kind.style.setProperty("--badge-color", zone.color || "var(--text-faint)");
  el.headName.textContent = zone.name;
  if (!same) {
    el.name.value = zone.name;
    color = zone.color;
    disarm();
    setNote(el.note, "", "");
  }
  render();
}

export function closeZonePanel() {
  if (el.panel.hidden) return;
  el.panel.hidden = true;
  el.node.hidden = false;
  el.aside.classList.remove("inspector-multi");
  zone = null;
  disarm();
}

function render() {
  const members = hooks.members(zone.id);
  const kinds = new Map();
  for (const n of members) kinds.set(n.kind, (kinds.get(n.kind) || 0) + 1);
  const parts = [...kinds].sort((a, b) => b[1] - a[1])
    .map(([k, n]) => `${n} ${k.replace(/_/g, " ")}${n > 1 ? "s" : ""}`);
  el.summary.textContent = members.length ? parts.join(" · ") : "Zone vide.";

  // The palette, plus the zone's own colour when it is not in it: a zone made
  // in DSS with a colour of its own keeps showing it as chosen.
  const palette = hooks.palette();
  const offered = palette.some((c) => c.toLowerCase() === color.toLowerCase()) || !color
    ? palette : [color, ...palette];
  el.colors.innerHTML = offered.map((c) => `
    <button class="zn-swatch" type="button" role="radio" data-color="${escapeHTML(c)}"
      aria-checked="${c.toLowerCase() === color.toLowerCase()}" title="${escapeHTML(c)}"
      style="background-color:${escapeHTML(c)}"></button>`).join("") +
    `<label class="zn-swatch zn-custom" title="Autre couleur">
       <input type="color" value="${escapeHTML(color || "#8a8f98")}" aria-label="Autre couleur">
     </label>`;

  const [can, why] = hooks.writable();
  el.name.disabled = !can;
  el.save.disabled = !can || !dirty();
  if (!can) setNote(el.note, why, "");
  el.select.textContent = members.length
    ? `Sélectionner ses ${members.length} objet${members.length > 1 ? "s" : ""}`
    : "Aucun objet à sélectionner";
  el.select.disabled = members.length < 1;
  el.del.disabled = !can || zone.id === "default";
  el.del.title = zone.id === "default"
    ? "La zone par défaut ne se supprime pas : ses objets n'auraient nulle part où aller." : "";
}

function dirty() {
  return !!zone && (el.name.value.trim() !== zone.name ||
    (color && color.toLowerCase() !== (zone.color || "").toLowerCase()));
}

async function save() {
  if (!zone || !dirty()) return;
  const name = el.name.value.trim();
  if (!name) {
    setNote(el.note, "Une zone a besoin d'un nom.", "failed");
    el.name.focus();
    return;
  }
  el.save.disabled = true;
  setNote(el.note, "Enregistrement…", "running");
  try {
    const res = await apiPut("/api/zone", {
      instance: ctx.instance, project: ctx.project, zone: zone.id, name, color,
    });
    setNote(el.note, "", "");
    await hooks.onSaved(res);
  } catch (err) {
    setNote(el.note, err.message, "failed");
    el.save.disabled = false;
  }
}

// ---- deleting ----

function arm() {
  const n = hooks.members(zone.id).length;
  el.del.dataset.armed = "true";
  el.del.textContent = "Confirmer la suppression";
  setNote(el.delNote, n
    ? `La zone disparaît ; ses ${n} objet${n > 1 ? "s" : ""} rejoignent la zone par défaut, sans être supprimé${n > 1 ? "s" : ""}.`
    : "La zone est vide : elle disparaît, rien d'autre ne change.", "failed");
  clearTimeout(armTimer);
  armTimer = setTimeout(disarm, ARM_TIMEOUT);
}

function disarm() {
  clearTimeout(armTimer);
  armTimer = null;
  el.del.removeAttribute("data-armed");
  el.del.textContent = "Supprimer la zone…";
  setNote(el.delNote, "", "");
}

async function remove() {
  if (!zone) return;
  if (el.del.dataset.armed !== "true") {
    arm();
    return;
  }
  const gone = zone;
  disarm();
  el.del.disabled = true;
  setNote(el.delNote, "Suppression…", "running");
  try {
    await apiDelete("/api/zone", { instance: ctx.instance, project: ctx.project, zone: gone.id });
    await hooks.onDeleted(gone);
  } catch (err) {
    setNote(el.delNote, err.message, "failed");
    el.del.disabled = false;
  }
}

function setNote(node, text, kind) {
  node.hidden = !text;
  node.textContent = text;
  node.className = "build-note" + (kind ? " " + kind : "");
}

// ---- wiring ----

el.name.addEventListener("input", () => { el.save.disabled = !dirty(); });
el.name.addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    save();
  }
});
el.colors.addEventListener("click", (e) => {
  const sw = e.target.closest("[data-color]");
  if (!sw) return;
  color = sw.dataset.color;
  render();
});
el.colors.addEventListener("input", (e) => {
  if (!(e.target instanceof HTMLInputElement)) return;
  color = e.target.value;
  for (const sw of el.colors.querySelectorAll("[data-color]")) sw.setAttribute("aria-checked", "false");
  el.save.disabled = !dirty();
});
el.save.addEventListener("click", save);
el.select.addEventListener("click", () => {
  if (zone) hooks.onSelect(hooks.members(zone.id).map((n) => n.id));
});
el.del.addEventListener("click", remove);
