// "Disponible": everything the recipe can name, laid out beside the code for
// when the question is not "complete this word" but "what is there to use".
// It is the same material as the completion — the inputs' tables and declared
// columns, the project's variables — read off the recipe the server sent, so
// there is nothing to compute here: this lists it, filters it, and writes the
// one picked at the caret.

import { escapeHTML } from "./api.js";
import { aliasOf } from "./complete.js";

const SCOPES = {
  local: "locale", standard: "standard", instance: "instance", declared: "réglages", builtin: "DSS",
};

export function wireAvailable(field, { host, sources = () => [], variables = () => [], onToggle = () => {} }) {
  const pane = document.createElement("div");
  pane.className = "avl";
  pane.hidden = true;
  pane.innerHTML = `
    <div class="avl-head">
      <input class="input avl-filter" type="search" placeholder="Filtrer colonnes, tables, variables…"
             aria-label="Filtrer ce qui est disponible" autocomplete="off" spellcheck="false">
    </div>
    <div class="avl-body"></div>`;
  host.appendChild(pane);
  const filter = pane.querySelector(".avl-filter");
  const body = pane.querySelector(".avl-body");

  function render() {
    const q = filter.value.trim().toLowerCase();
    const has = (...s) => !q || s.some((x) => (x || "").toLowerCase().includes(q));
    const inputs = sources();
    const text = field.value;
    const parts = [];

    for (const input of inputs) {
      const cols = (input.columns || []).filter((c) => has(c.name, c.type, c.comment));
      const tableHit = has(input.table, input.dataset);
      if (!cols.length && !(tableHit && !q)) {
        if (!(q && tableHit)) continue;
      }
      const alias = inputs.length > 1 ? aliasOf(input, text) : null;
      const head = `<li class="cmp-group avl-group">${escapeHTML(input.dataset)}${alias ? ` <span class="avl-alias">${escapeHTML(alias)}</span>` : ""}</li>`;
      const table = input.table && tableHit
        ? row("table", input.table, "table", `data-ins="${attr(input.table)}"`, `Insérer la table ${input.table}`)
        : "";
      let colsHTML = cols.map((c) => row("column", c.name, c.type || "", `data-ins="${attr(alias ? `${alias}.${c.name}` : c.name)}"`, c.comment || "")).join("");
      if (!(input.columns || []).length) {
        colsHTML = `<li class="avl-none">Aucune colonne déclarée : schéma du dataset non lisible.</li>`;
      }
      parts.push(head + table + colsHTML);
    }

    const vars = variables().filter((v) => has(v.name, String(v.value ?? "")));
    if (vars.length) {
      parts.push(`<li class="cmp-group avl-group">Variables</li>` + vars.map((v) =>
        row("variable", v.name, String(v.value ?? ""), `data-ins="${attr("${" + v.name + "}")}"`, SCOPES[v.scope] || v.scope || "")).join(""));
    }
    body.innerHTML = parts.length
      ? `<ul class="avl-list">${parts.join("")}</ul>`
      : `<p class="avl-empty">${q ? "Rien ne correspond." : "Cette recipe n'a ni entrée lisible ni variable."}</p>`;
  }

  const CHIP = { column: "C", table: "T", variable: "$" };
  function row(kind, label, side, data, title) {
    return `<li class="cmp-item avl-item" ${data} title="${attr(title)}">
      <span class="cmp-chip cmp-chip-${kind}" aria-hidden="true">${CHIP[kind]}</span>
      <span class="cmp-label cmp-${kind}">${escapeHTML(label)}</span>
      <span class="cmp-detail">${escapeHTML(side)}</span>
    </li>`;
  }

  // A press must not take the caret out of the code: the insert goes where it
  // was, and the code keeps the focus for the next one.
  body.addEventListener("mousedown", (e) => {
    const li = e.target.closest(".avl-item");
    if (!li || field.readOnly) return;
    e.preventDefault();
    const text = li.dataset.ins;
    field.focus();
    if (!document.execCommand("insertText", false, text)) {
      const { selectionStart: a, selectionEnd: b, value: v } = field;
      field.value = v.slice(0, a) + text + v.slice(b);
      field.selectionStart = field.selectionEnd = a + text.length;
      field.dispatchEvent(new Event("input"));
    }
  });
  filter.addEventListener("input", render);
  filter.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.stopPropagation(); if (filter.value) { filter.value = ""; render(); } else toggle(false); }
  });

  function toggle(on = pane.hidden) {
    pane.hidden = !on;
    if (on) { render(); filter.focus(); } else field.focus();
    host.classList.toggle("has-avl", on);
    onToggle(on);
    return on;
  }

  return { toggle, refresh: () => { if (!pane.hidden) render(); }, isOpen: () => !pane.hidden, close: (focus = true) => { pane.hidden = true; host.classList.remove("has-avl"); if (focus) field.focus(); } };
}

function attr(s) {
  return escapeHTML(String(s)).replace(/"/g, "&quot;");
}
