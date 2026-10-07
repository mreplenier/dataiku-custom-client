// Completion in a code field: the recipe's input tables and their columns, with
// their types, offered under the caret as you type.
//
// What can be completed is computed by the server when the recipe is read (the
// inputs' tables as the query has to write them, their declared columns); this
// only filters it against the word being typed and the qualifier before it.
// After `alias.` or `table.` only that input's columns are offered — the alias
// is read off the FROM and JOIN clauses of the text, which is a reading of the
// text and nothing more: an alias it cannot place offers every column rather
// than guessing one table.

import { escapeHTML } from "./api.js";

const MAX_ITEMS = 40;

export function wireCompletion(field, { sources = () => [], wrap = field.parentElement } = {}) {
  const pop = document.createElement("ul");
  pop.className = "cmp-pop";
  pop.hidden = true;
  pop.setAttribute("role", "listbox");
  wrap.appendChild(pop);

  let items = [];
  let cursor = 0;
  let span = null; // [start, end] of the word being replaced

  const close = () => {
    pop.hidden = true;
    items = [];
    span = null;
  };

  function open() {
    const caret = field.selectionStart;
    if (caret !== field.selectionEnd) return close();
    const before = field.value.slice(0, caret);
    const word = /[A-Za-z_][\w$]*$/.exec(before)?.[0] || "";
    const lead = before.slice(0, before.length - word.length);
    const qual = /(?:"([^"\n]+)"|([A-Za-z_][\w$]*))\.$/.exec(lead);
    if (!word && !qual) return close();

    const inputs = sources();
    if (!inputs.length) return close();
    let pool;
    if (qual) {
      const owner = ownerOf(qual[1] || qual[2], field.value, inputs);
      pool = (owner ? [owner] : inputs).flatMap(columnsOf);
    } else {
      pool = [
        ...inputs.flatMap(columnsOf),
        ...inputs.map((i) => ({ label: i.table || i.dataset, detail: i.table ? `table · ${i.dataset}` : "dataset", kind: "table" })),
      ];
    }
    const w = word.toLowerCase();
    const starts = pool.filter((p) => p.label.toLowerCase().startsWith(w));
    const inside = w ? pool.filter((p) => !p.label.toLowerCase().startsWith(w) && p.label.toLowerCase().includes(w)) : [];
    items = dedupe([...starts, ...inside]).slice(0, MAX_ITEMS);
    // Nothing to offer, or the only offer is what is already typed.
    if (!items.length || (items.length === 1 && items[0].label === word)) return close();
    span = [caret - word.length, caret];
    cursor = 0;
    render();
    place();
  }

  function render() {
    pop.innerHTML = items.map((it, i) => `
      <li class="cmp-item${i === cursor ? " is-on" : ""}" role="option" data-i="${i}">
        <span class="cmp-label cmp-${it.kind}">${escapeHTML(it.label)}</span>
        <span class="cmp-detail">${escapeHTML(it.detail || "")}</span>
      </li>`).join("");
    pop.hidden = false;
    pop.querySelector(".is-on")?.scrollIntoView({ block: "nearest" });
  }

  // place puts the list under the caret. The field is monospaced, so the caret
  // is a line and a column times the glyph's size, less the scroll.
  function place() {
    const cs = getComputedStyle(field);
    const lh = parseFloat(cs.lineHeight) || 18;
    const cw = glyphWidth(cs);
    const before = field.value.slice(0, span[0]);
    const line = before.split("\n").length - 1;
    const col = before.length - before.lastIndexOf("\n") - 1;
    let x = field.offsetLeft + parseFloat(cs.paddingLeft) + col * cw - field.scrollLeft;
    let y = field.offsetTop + parseFloat(cs.paddingTop) + (line + 1) * lh - field.scrollTop + 2;
    const maxX = wrap.clientWidth - pop.offsetWidth - 8;
    x = Math.max(4, Math.min(x, maxX));
    // Above the line when there is no room under it.
    if (y + pop.offsetHeight > wrap.clientHeight) y = Math.max(4, y - lh - pop.offsetHeight - 4);
    pop.style.left = `${x}px`;
    pop.style.top = `${y}px`;
  }

  function accept(i = cursor) {
    const it = items[i];
    if (!it || !span) return close();
    field.focus();
    field.selectionStart = span[0];
    field.selectionEnd = span[1];
    if (!document.execCommand("insertText", false, it.label)) {
      const v = field.value;
      field.value = v.slice(0, span[0]) + it.label + v.slice(span[1]);
      field.selectionStart = field.selectionEnd = span[0] + it.label.length;
      field.dispatchEvent(new Event("input"));
    }
    close();
  }

  // Capture, so the list has the keys before the field's own handlers: Enter
  // here picks an item rather than opening a line.
  field.addEventListener("keydown", (e) => {
    if (pop.hidden) {
      if ((e.ctrlKey || e.metaKey) && e.code === "Space") {
        e.preventDefault();
        open();
      }
      return;
    }
    const take = () => { e.preventDefault(); e.stopImmediatePropagation(); };
    if (e.key === "ArrowDown") { take(); cursor = (cursor + 1) % items.length; render(); }
    else if (e.key === "ArrowUp") { take(); cursor = (cursor - 1 + items.length) % items.length; render(); }
    else if (e.key === "Enter" || e.key === "Tab") { take(); accept(); }
    else if (e.key === "Escape") { take(); close(); }
  }, { capture: true });

  field.addEventListener("input", (e) => {
    // Opened by typing, not by a paste or by the completion's own insert.
    if (e.inputType && !e.inputType.startsWith("insertText") && e.inputType !== "deleteContentBackward") return close();
    if (field.readOnly) return close();
    open();
  });
  field.addEventListener("blur", () => setTimeout(close, 120));
  field.addEventListener("click", close);
  field.addEventListener("scroll", () => { if (!pop.hidden) place(); });
  pop.addEventListener("mousedown", (e) => {
    const li = e.target.closest(".cmp-item");
    if (!li) return;
    e.preventDefault();
    accept(Number(li.dataset.i));
  });

  return { close };
}

function columnsOf(input) {
  return (input.columns || []).map((c) => ({
    label: c.name, detail: [c.type, input.dataset].filter(Boolean).join(" · "), kind: "column",
  }));
}

function dedupe(list) {
  const seen = new Set();
  return list.filter((it) => {
    const k = it.kind + "\u0000" + it.label + "\u0000" + it.detail;
    if (seen.has(k)) return false;
    seen.add(k);
    return true;
  });
}

// ownerOf finds the input a qualifier names: its dataset or table name
// directly, or an alias given to one of them in a FROM or JOIN.
function ownerOf(name, text, inputs) {
  const n = name.toLowerCase();
  const tail = (s) => s.toLowerCase().split(".").pop().replace(/"/g, "");
  const direct = inputs.find((i) => i.dataset.toLowerCase() === n || (i.table && tail(i.table) === n));
  if (direct) return direct;
  const alias = new RegExp(`\\b(?:from|join)\\s+([\\w."$\\{\\}]+)\\s+(?:as\\s+)?"?${escapeRe(name)}"?\\b`, "i");
  const m = alias.exec(text);
  if (!m) return null;
  const target = tail(m[1]);
  return inputs.find((i) => i.dataset.toLowerCase() === target || (i.table && tail(i.table) === target)) || null;
}

function escapeRe(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

let measured = null;
function glyphWidth(cs) {
  const font = `${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
  if (measured?.font === font) return measured.w;
  const ctx = document.createElement("canvas").getContext("2d");
  ctx.font = font;
  measured = { font, w: ctx.measureText("0123456789").width / 10 };
  return measured.w;
}
