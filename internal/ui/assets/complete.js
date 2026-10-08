// Completion in a code field: the recipe's input tables, their columns with
// their types, and the project's variables, offered under the caret as you type.
// The list is grouped by what the entries are (the columns of one dataset, the
// tables, the variables) and a line under it says what the highlighted one is.
//
// What can be completed is computed by the server when the recipe is read (the
// inputs' tables as the query has to write them, their declared columns); this
// only filters it against the word being typed and the qualifier before it.
// After `alias.` or `table.` only that input's columns are offered — the alias
// is read off the FROM and JOIN clauses of the text, which is a reading of the
// text and nothing more: an alias it cannot place offers every column rather
// than guessing one table. A `:` asks for the columns and a `::` for the tables,
// when nothing is typed to ask by. After `${` only variables are offered; a bare
// word is matched against them too, and the one taken is wrapped in `${…}`.

import { escapeHTML } from "./api.js";

const MAX_ITEMS = 60;

// What a column or a table is expected after, once a space follows it.
const KEYWORD = /(?:^|[\s(,])(select|where|and|or|on|by|having|from|join)\s$/i;

// What each kind of entry is called in the list's headings and its chip.
const CHIP = { column: "C", table: "T", variable: "$" };
const SCOPES = {
  local: "locale au projet",
  standard: "standard du projet",
  instance: "de l'instance",
  declared: "déclarée dans les réglages",
  builtin: "fournie par DSS",
};

export function wireCompletion(field, { sources = () => [], variables = () => [], wrap = field.parentElement } = {}) {
  const pop = document.createElement("div");
  pop.className = "cmp-pop";
  pop.hidden = true;
  const list = document.createElement("ul");
  list.className = "cmp-list";
  list.setAttribute("role", "listbox");
  const foot = document.createElement("div");
  foot.className = "cmp-foot";
  pop.append(list, foot);
  wrap.appendChild(pop);

  let items = [];
  let cursor = 0;
  let span = null; // [start, end] of the word being replaced
  let typed = ""; // what is in that span, for the highlight
  // Opened by a keyword rather than by typing: Enter is then a new line, not a pick.
  let offered = false;
  // Set while the completion writes its own pick, whose input event must not reopen the list.
  let inserting = false;

  const close = () => {
    pop.hidden = true;
    items = [];
    span = null;
  };

  // `hint` is set when the list opens by itself after a keyword: with nothing
  // typed yet, only what that keyword takes is offered.
  function open(hint = null) {
    const caret = field.selectionStart;
    if (caret !== field.selectionEnd) return close();
    const before = field.value.slice(0, caret);

    // `${na` — a variable, and nothing else is meant there.
    const asVariables = () => variables().map((r) => ({ kind: "variable", label: r.name, row: r, group: "Variables" }));
    const v = /\$\{([\w.\-]*)$/.exec(before);
    if (v) return show(rank(asVariables(), v[1]), [caret - v[1].length, caret], v[1], true);

    // `:` columns, `::` tables. Only after a space, a `(` or a `,`: a cast
    // (`montant::int`) follows its expression with nothing between, and is left alone.
    const k = /(?:^|[\s(,])(::?)([A-Za-z_][\w$]*)?$/.exec(before);
    if (k) {
      const inputs = sources();
      const text = field.value;
      const found = k[1] === "::"
        ? inputs.map((i) => ({ kind: "table", label: i.table || i.dataset, group: "Tables", dataset: i.dataset, readsFrom: !!i.table }))
        : inputs.flatMap((i) => {
          // Prefixed by the alias the FROM gives the input, when it gives one.
          const alias = inputs.length > 1 ? aliasOf(i, text) : null;
          return columnsOf(i).map((c) => ({ ...c, insert: alias ? `${alias}.${c.label}` : c.label }));
        });
      const w = k[2] || "";
      return show(rank(found, w), [caret - k[1].length - w.length, caret], w, true);
    }

    const word = /[A-Za-z_][\w$]*$/.exec(before)?.[0] || "";
    const lead = before.slice(0, before.length - word.length);
    const qual = /(?:"([^"\n]+)"|([A-Za-z_][\w$]*))\.$/.exec(lead);
    if (!word && !qual && !hint) return close();

    const inputs = sources();
    if (!inputs.length && !variables().length) return close();
    let found;
    if (qual) {
      const owner = ownerOf(qual[1] || qual[2], field.value, inputs);
      found = rank((owner ? [owner] : inputs).flatMap((i) => columnsOf(i)), word);
    } else {
      const tables = inputs.map((i) => ({
        kind: "table", label: i.table || i.dataset, group: "Tables", dataset: i.dataset, readsFrom: !!i.table,
      }));
      const cols = inputs.flatMap((i) => rank(columnsOf(i), word));
      if (hint === "tables") found = tables;
      else if (hint === "columns") found = cols;
      else found = [
        ...cols,
        ...rank(tables, word),
        // Recognised without their `${`; taking one writes it.
        ...(word || hint ? rank(asVariables(), word) : []),
      ];
    }
    // Ctrl+Space asks for everything: the cap would cut the tables and variables
    // off behind a long column list.
    show(found, [caret - word.length, caret], word, false, hint === "tables" || hint === "columns", hint === "all" && !word ? Infinity : MAX_ITEMS);
  }

  function show(found, at, word, inVar, quiet = false, limit = MAX_ITEMS) {
    items = dedupe(found).slice(0, limit);
    // Nothing to offer, or the only offer is what is already typed.
    if (!items.length || (items.length === 1 && items[0].label === word && !inVar)) return close();
    span = at;
    cursor = 0;
    typed = word;
    offered = quiet;
    render();
    place();
  }

  function render() {
    let group = null;
    list.innerHTML = items.map((it, i) => {
      const head = it.group !== group ? `<li class="cmp-group" role="presentation">${escapeHTML(it.group)}</li>` : "";
      group = it.group;
      return `${head}
      <li class="cmp-item${i === cursor ? " is-on" : ""}" role="option" data-i="${i}">
        <span class="cmp-chip cmp-chip-${it.kind}" aria-hidden="true">${CHIP[it.kind]}</span>
        <span class="cmp-label cmp-${it.kind}">${hit(it.label, typed)}</span>
        <span class="cmp-detail">${escapeHTML(sideOf(it))}</span>
      </li>`;
    }).join("");
    foot.innerHTML = `<span class="cmp-what">${aboutHTML(items[cursor])}</span><span class="cmp-keys">${offered ? "tab" : "↵"} insérer · esc fermer</span>`;
    pop.hidden = false;
    list.querySelector(".is-on")?.scrollIntoView({ block: "nearest" });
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
    // A variable is written as DSS reads it: wrapped when it was typed bare,
    // and closing its own brace after a `${` unless one is already there.
    let text = it.insert || it.label;
    if (it.kind === "variable") {
      if (field.value.slice(span[0] - 2, span[0]) !== "${") text = "${" + it.label + "}";
      else {
        // The brace the editor closed on its own is replaced, so the caret ends after it.
        text += "}";
        if (field.value[span[1]] === "}") field.selectionEnd = span[1] + 1;
      }
    }
    inserting = true;
    if (!document.execCommand("insertText", false, text)) {
      const v = field.value;
      field.value = v.slice(0, span[0]) + text + v.slice(span[1]);
      field.selectionStart = field.selectionEnd = span[0] + text.length;
      field.dispatchEvent(new Event("input"));
    }
    inserting = false;
    close();
  }

  // Capture, so the list has the keys before the field's own handlers: Enter
  // here picks an item rather than opening a line.
  field.addEventListener("keydown", (e) => {
    if (pop.hidden) {
      if ((e.ctrlKey || e.metaKey) && e.code === "Space") {
        e.preventDefault();
        open("all");
      }
      return;
    }
    const take = () => { e.preventDefault(); e.stopImmediatePropagation(); };
    if (e.key === "ArrowDown") { take(); offered = false; cursor = (cursor + 1) % items.length; render(); }
    else if (e.key === "ArrowUp") { take(); offered = false; cursor = (cursor - 1 + items.length) % items.length; render(); }
    else if (e.key === "Tab" || (e.key === "Enter" && !offered)) { take(); accept(); }
    else if (e.key === "Enter") close();
    else if (e.key === "Escape") { take(); close(); }
  }, { capture: true });

  field.addEventListener("input", (e) => {
    if (inserting) return;
    // Opened by typing, not by a paste or by the completion's own insert.
    if (e.inputType && !e.inputType.startsWith("insertText") && e.inputType !== "deleteContentBackward") return close();
    if (field.readOnly) return close();
    // A space after a keyword that is followed by a column or a table: the list
    // opens on its own, for when the next word is not known yet.
    const space = e.inputType === "insertText" && e.data === " ";
    // After the key's own handling: typing `{` writes `{}` and only then puts the
    // caret between, so reading it now would see `${}` with the caret past the brace.
    queueMicrotask(() => {
      if (document.activeElement !== field) return;
      const after = space ? KEYWORD.exec(field.value.slice(0, field.selectionStart)) : null;
      open(after ? (/from|join/i.test(after[1]) ? "tables" : "columns") : null);
    });
  });
  field.addEventListener("blur", () => setTimeout(close, 120));
  field.addEventListener("click", close);
  field.addEventListener("scroll", () => { if (!pop.hidden) place(); });
  pop.addEventListener("mousedown", (e) => {
    // The footer is not an entry, but a press on it must not take the focus.
    if (!e.target.closest(".cmp-item")) return e.preventDefault();
    const li = e.target.closest(".cmp-item");
    if (!li) return;
    e.preventDefault();
    accept(Number(li.dataset.i));
  });

  return { close };
}

// columnsOf are an input's columns. The group names the dataset, and the list
// pins that heading while its columns scroll by.
function columnsOf(input) {
  return (input.columns || []).map((c) => ({
    kind: "column", label: c.name, type: c.type, comment: c.comment, dataset: input.dataset,
    group: `Colonnes · ${input.dataset}`,
  }));
}

// rank keeps what matches the word, the ones that start with it first.
function rank(pool, word) {
  const w = word.toLowerCase();
  const at = (p) => p.label.toLowerCase().indexOf(w);
  return [...pool.filter((p) => at(p) === 0), ...(w ? pool.filter((p) => at(p) > 0) : [])];
}

// hit marks the part of a label the typed word matched.
function hit(label, word) {
  const i = word ? label.toLowerCase().indexOf(word.toLowerCase()) : -1;
  if (i < 0) return escapeHTML(label);
  const j = i + word.length;
  return `${escapeHTML(label.slice(0, i))}<mark class="cmp-hit">${escapeHTML(label.slice(i, j))}</mark>${escapeHTML(label.slice(j))}`;
}

// sideOf is the short thing on the right of an entry: a column's type, a
// table's dataset, a variable's value.
function sideOf(it) {
  if (it.kind === "column") return it.type || "";
  if (it.kind === "table") return it.readsFrom ? it.dataset : "dataset";
  return it.row.value ?? "";
}

// aboutHTML is the line under the list, about the highlighted entry alone: the
// full value, the comment, where it comes from — what the row had no room for.
function aboutHTML(it) {
  if (!it) return "";
  const e = escapeHTML;
  if (it.kind === "column") {
    return [`<b>${e(it.type || "type inconnu")}</b>`, e(it.dataset), it.comment ? e(it.comment) : ""].filter(Boolean).join(" · ");
  }
  if (it.kind === "table") {
    return it.readsFrom ? `table du dataset <b>${e(it.dataset)}</b>` : `dataset <b>${e(it.dataset)}</b> : aucun nom de table lisible`;
  }
  const r = it.row;
  const scope = SCOPES[r.scope] || r.scope || "";
  const hides = r.shadows?.length ? ` · masque ${r.shadows.map((s) => e(SCOPES[s.scope] || s.scope)).join(", ")}` : "";
  return `= <b>${e(r.value ?? "")}</b> · variable ${e(scope)}${hides}`;
}

function dedupe(list) {
  const seen = new Set();
  return list.filter((it) => {
    const k = [it.kind, it.group, it.label].join("\u0000");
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

// aliasOf is the name an input goes by in this text: the alias given to it in a
// FROM or JOIN. Null when it has none, or when the text does not use it yet —
// it is not made up.
export function aliasOf(input, text) {
  const names = [input.dataset, input.table && input.table.split(".").pop().replace(/"/g, "")]
    .filter(Boolean).map(escapeRe);
  const re = new RegExp(`\\b(?:from|join)\\s+(?:[\\w."$\\{\\}]*\\.)?"?(?:${names.join("|")})"?\\s+(?:as\\s+)?"?([A-Za-z_]\\w*)"?`, "i");
  const m = re.exec(text);
  return m && !RESERVED.test(m[1]) ? m[1] : null;
}
const RESERVED = /^(on|where|left|right|inner|outer|full|cross|join|group|order|having|limit|union|using|natural|and|or|select|from|qualify|window)$/i;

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
