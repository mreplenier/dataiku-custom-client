// Completion in a code field: the tables and CTEs a query can read, the columns
// it can name, and the project's variables, offered under the caret as you type.
// The list is grouped by what the entries are (the columns of one relation, the
// tables, the variables) and a line under it says what the highlighted one is.
//
// What is in scope at the caret is computed by the server (`/api/recipe/scope`),
// from the text as it stands: the relations the enclosing SELECT reads, a CTE's
// columns followed down to the inputs' schemas, the CTEs declared above the
// caret. This only asks, filters the answer against the word being typed, and
// says what the server could not read, in a band under the list. A `:` asks for
// the columns and a `::` for the tables, when nothing is typed to ask by, and
// neither is capped. After `${` only variables are offered, locally; a bare word
// is matched against them too, and the one taken is wrapped in `${…}`. Matching
// is fuzzy (`fuzzy.js`, the palette's): a typo or scattered letters still find a name.

import { tr } from "./i18n.js";
import { apiPost, escapeHTML } from "./api.js";
import { match } from "./fuzzy.js";
import { insertText } from "./codekeys.js";

// The recipe types whose code is a query, as the editor colours them.
const SQL = /sql|hive|impala/i;

// What a column or a table is expected after, once a space follows it.
const KEYWORD = /(?:^|[\s(,])(select|where|and|or|on|by|having|from|join)\s$/i;

// What each kind of entry is called in the list's headings and its chip.
const CHIP = { column: "C", table: "T", variable: "$" };
const SCOPES = {
  local: tr("project-local", "locale au projet"),
  standard: tr("project standard", "standard du projet"),
  instance: tr("instance", "de l'instance"),
  declared: tr("declared in the settings", "déclarée dans les réglages"),
  builtin: tr("provided by DSS", "fournie par DSS"),
};

export function wireCompletion(field, { sources = () => [], variables = () => [], type = () => "", paused = () => false, wrap = field.parentElement } = {}) {
  const pop = document.createElement("div");
  pop.className = "cmp-pop";
  pop.hidden = true;
  const list = document.createElement("ul");
  list.className = "cmp-list";
  list.setAttribute("role", "listbox");
  const warn = document.createElement("div");
  warn.className = "cmp-notes";
  const foot = document.createElement("div");
  foot.className = "cmp-foot";
  pop.append(list, warn, foot);
  wrap.appendChild(pop);

  let items = [];
  let notes = []; // what the server could not read, shown whether or not anything is offered
  let cursor = 0;
  let span = null; // [start, end] of the word being replaced
  let typed = ""; // what is in that span, for the highlight
  // Set while the completion writes its own pick, whose input event must not reopen the list.
  let inserting = false;
  // The question being asked: a newer one, or a close, makes an older answer moot.
  let ticket = 0;
  // An answer is on its way, so the list on screen belongs to what was typed before.
  let waiting = false;

  const close = () => {
    ticket++;
    waiting = false;
    pop.hidden = true;
    items = [];
    notes = [];
    span = null;
  };

  // `hint` is set when the list opens by itself after a keyword: with nothing
  // typed yet, only what that keyword takes is offered.
  function open(hint = null) {
    // Several carets: a pick would land at one of them only.
    if (paused()) return close();
    const caret = field.selectionStart;
    if (caret !== field.selectionEnd) return close();
    const before = field.value.slice(0, caret);

    // `${na` — a variable, and nothing else is meant there.
    const asVariables = () => variables().map((r) => ({ kind: "variable", label: r.name, row: r, group: "Variables" }));
    const v = /\$\{([\w.\-]*)$/.exec(before);
    if (v) {
      close();
      return show(rank(asVariables(), v[1]), [caret - v[1].length, caret], v[1], { inVar: true });
    }

    // `:` columns, `::` tables. Only after a space, a `(` or a `,`: a cast
    // (`montant::int`) follows its expression with nothing between, and is left alone.
    const k = /(?:^|[\s(,])(::?)([A-Za-z_][\w$]*)?$/.exec(before);
    let ask, word, qual = null;
    if (k) {
      ask = k[1] === "::" ? "tables" : "columns";
      word = k[2] || "";
    } else {
      word = /[A-Za-z_][\w$]*$/.exec(before)?.[0] || "";
      const lead = before.slice(0, before.length - word.length);
      qual = /(?:"([^"\n]+)"|([A-Za-z_][\w$]*))\.$/.exec(lead);
      if (!word && !qual && !hint) return close();
      // Outside SQL there is nothing to scope: no inputs and no variables, no list.
      if (!SQL.test(type()) && !sources().length && !variables().length) return close();
      if (hint === "tables" || hint === "columns") ask = hint;
    }
    const at = k ? [caret - k[1].length - word.length, caret] : [caret - word.length, caret];
    const text = field.value;
    const mine = ++ticket;
    waiting = true;
    apiPost("/api/recipe/scope", { type: type(), text, caret, ask: ask || "", inputs: sources() }).then((scope) => {
      if (mine !== ticket) return;
      waiting = false;
      // Moved on while it was being worked out, by an arrow key or a click.
      if (field.value !== text || field.selectionStart !== caret || field.selectionEnd !== caret) return;
      offer(scope, at, word, { k: !!k, ask, qual, hint, asVariables });
    }).catch(() => {
      if (mine === ticket) close();
    });
  }

  // offer turns the server's scope into entries and shows them.
  function offer(scope, at, word, { k, ask, qual, hint, asVariables }) {
    if (scope.want === "none") return close();
    // `::` asks for tables by hand: one the FROM already named is offered under
    // the name it was given, the real one behind it. After a FROM or a JOIN a
    // new table is wanted, and the real names stay.
    const tables = k ? aliased(scope.tables || [], scope.aliases || []) : (scope.tables || []).map(tableItem);
    const columns = (scope.relations || []).flatMap(columnItems);
    let found;
    if (scope.want === "tables") found = rankGroups(tables, word);
    else if (scope.want === "columns") found = rankGroups(columns, word);
    else found = [...rankGroups(columns, word), ...rankGroups(tables, word)];
    // Recognised without their `${`; taking one writes it. Not after a
    // qualifier, and not when the person asked for columns or tables by name.
    if (!ask && !qual && (word || hint === "all")) found.push(...rank(asVariables(), word));
    show(found, at, word, { inVar: k, notes: scope.notes || [], explicit: k || !!hint });
  }

  function show(found, at, word, { inVar = false, notes: said = [], explicit = false } = {}) {
    items = dedupe(found);
    notes = said;
    // Nothing to offer, or the only offer is what is already typed. What could
    // not be read is still said when the list was asked for by name.
    const silent = !items.length || (items.length === 1 && items[0].label === word && !inVar);
    if (silent && !(explicit && notes.length && !items.length)) return close();
    span = at;
    cursor = 0;
    typed = word;
    pop.hidden = false;
    render();
    place();
  }

  function render() {
    let group = null;
    list.hidden = !items.length;
    list.innerHTML = items.map((it, i) => {
      const head = it.group !== group ? `<li class="cmp-group" role="presentation">${escapeHTML(it.group)}</li>` : "";
      group = it.group;
      return `${head}
      <li class="cmp-item${i === cursor ? " is-on" : ""}" role="option" data-i="${i}">
        <span class="cmp-chip cmp-chip-${it.kind}" aria-hidden="true">${CHIP[it.kind]}</span>
        <span class="cmp-label cmp-${it.kind}">${hit(it.label, typed)}${it.tail ? ` <span class="cmp-tail">(${escapeHTML(it.tail)})</span>` : ""}</span>
        <span class="cmp-detail">${escapeHTML(sideOf(it))}</span>
      </li>`;
    }).join("");
    // Never folded away: where the server stopped reading is part of the answer.
    warn.hidden = !notes.length;
    warn.innerHTML = notes.map((n) => `<p>${escapeHTML(n)}</p>`).join("");
    foot.innerHTML = tr(`<span class="cmp-what">${aboutHTML(items[cursor])}</span><span class="cmp-keys">${items.length ? `↵ insert · ` : ""}esc close</span>`, `<span class="cmp-what">${aboutHTML(items[cursor])}</span><span class="cmp-keys">${items.length ? `↵ insérer · ` : ""}esc fermer</span>`);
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
    if (!insertText(field, text)) {
      const v = field.value;
      field.value = v.slice(0, span[0]) + text + v.slice(span[1]);
      field.selectionStart = field.selectionEnd = span[0] + text.length;
      field.dispatchEvent(new Event("input"));
    }
    inserting = false;
    close();
    // An alias is written with its dot: what follows is one of its columns.
    if (it.alias) queueMicrotask(() => open());
  }

  // Capture, so the list has the keys before the field's own handlers: Enter
  // here picks an item rather than opening a line.
  field.addEventListener("keydown", (e) => {
    // Ctrl+Enter is "run", and a list that is open — or on its way — because a
    // word was just typed is no reason to take it for "pick": the list goes and
    // the key carries on.
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      if (!pop.hidden || waiting) close();
      return;
    }
    if (pop.hidden) {
      if ((e.ctrlKey || e.metaKey) && e.code === "Space") {
        e.preventDefault();
        open("all");
      }
      return;
    }
    const take = () => { e.preventDefault(); e.stopImmediatePropagation(); };
    if (e.key === "Escape") return void (take(), close());
    // Nothing to pick from, or the list is about what was typed a moment ago:
    // the key does what it would have done without the list.
    const pick = e.key === "Enter" || (e.code === "Tab" && !e.shiftKey && !e.altKey);
    if (!items.length || (waiting && pick)) {
      if (!["Shift", "Control", "Alt", "Meta"].includes(e.key)) close();
      return;
    }
    if (e.key === "ArrowDown") { take(); cursor = (cursor + 1) % items.length; render(); }
    else if (e.key === "ArrowUp") { take(); cursor = (cursor - 1 + items.length) % items.length; render(); }
    // Enter and Tab pick, also in the list that opened by itself after a keyword.
    // Shift+Tab stays the field's dedent: the list goes and the key carries on.
    else if (pick) { take(); accept(); }
    else if (e.code === "Tab") close();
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

// tableItem is a table or a CTE a FROM can name.
function tableItem(t) {
  return t.kind === "cte"
    ? { kind: "table", label: t.name, cte: true, group: "CTE" }
    : { kind: "table", label: t.name, group: "Tables", dataset: t.dataset, readsFrom: !!t.table };
}

// aliased puts each alias in the place of the table or CTE it stands for, and
// a subquery's, which stands for nothing named, in a group of its own.
function aliased(tables, aliases) {
  const last = (n) => /"?([^".]+)"?$/.exec(n)?.[1] || n;
  const ctes = new Set(tables.filter((t) => t.kind === "cte").map((t) => t.name.toLowerCase()));
  const is = (t, a) => {
    const target = (a.target || "").toLowerCase();
    // A CTE hides the input of the same name, as the FROM reads it.
    if (t.kind !== "cte" && ctes.has(target)) return false;
    return t.kind === "cte" ? t.name.toLowerCase() === target
      : target && (last(t.name).toLowerCase() === target || (t.dataset || "").toLowerCase() === target);
  };
  const used = new Set();
  const out = tables.flatMap((t) => {
    const mine = aliases.filter((a) => is(t, a));
    mine.forEach((a) => used.add(a));
    return mine.length ? mine.map((a) => ({ ...tableItem(t), label: a.name, tail: a.target, alias: true, insert: `${a.name}.` })) : [tableItem(t)];
  });
  for (const a of aliases) {
    if (!used.has(a)) out.push({ kind: "table", label: a.name, alias: true, tail: a.target, group: tr("Subqueries", "Sous-requêtes"), insert: `${a.name}.`, dataset: a.label, readsFrom: true });
  }
  return out;
}

// columnItems are one relation's columns. The group names where they come from,
// and the list pins that heading while they scroll by.
function columnItems(rel) {
  return rel.columns.map((c) => ({
    kind: "column", label: c.name, type: c.type, comment: c.comment, derived: c.derived, via: c.via,
    dataset: rel.label, group: tr(`Columns · ${rel.label}`, `Colonnes · ${rel.label}`),
    // Written after the alias, when several relations are read.
    insert: rel.prefix ? `${rel.prefix}.${c.name}` : c.name,
  }));
}

// rank keeps what the word matches, best first: a typed prefix, then the word
// found inside a name, then letters scattered through it (`cse` for
// `compute_sinistres_export`) or the word with a typo. A stable sort, so what
// matches equally well keeps the order the schema gave it.
function rank(pool, word) {
  const w = word.toLowerCase();
  // Scattered letters from one or two typed is most of any list: not a match
  // but an accident, and it would bury what the word really names.
  const fits = (m) => m.score > 0 && (m.tier !== "scattered" || w.length >= 3);
  return pool
    .map((p) => ({ p, m: match(p.label, w) }))
    .filter(({ m }) => fits(m))
    .sort((a, b) => b.m.score - a.m.score)
    .map(({ p }) => p);
}

// rankGroups ranks inside each group, which keep the order they came in: ranked
// across groups, the heading of one would come back between the entries of another.
function rankGroups(pool, word) {
  const groups = new Map();
  for (const it of pool) groups.set(it.group, [...(groups.get(it.group) || []), it]);
  return [...groups.values()].flatMap((g) => rank(g, word));
}

// hit marks the run of a label the typed word matched. Letters scattered
// through a name are not marked: spread across it they read as noise.
function hit(label, word) {
  const span = word ? match(label, word.toLowerCase()).span : null;
  if (!span) return escapeHTML(label);
  const [i, j] = span;
  return `${escapeHTML(label.slice(0, i))}<mark class="cmp-hit">${escapeHTML(label.slice(i, j))}</mark>${escapeHTML(label.slice(j))}`;
}

// sideOf is the short thing on the right of an entry: a column's type, a
// table's dataset, a variable's value.
function sideOf(it) {
  if (it.kind === "column") return it.type || (it.derived ? tr("computed", "calculée") : "");
  if (it.kind === "table") return it.cte ? "CTE" : it.readsFrom ? it.dataset : "dataset";
  return it.row.value ?? "";
}

// aboutHTML is the line under the list, about the highlighted entry alone: the
// full value, the comment, where it comes from — what the row had no room for.
function aboutHTML(it) {
  if (!it) return "";
  const e = escapeHTML;
  if (it.kind === "column") {
    const kind = it.type ? `<b>${e(it.type)}</b>` : it.derived ? "" : "<b>type inconnu</b>";
    return [kind, e(it.dataset), it.via ? e(it.via) : "", it.comment ? e(it.comment) : ""].filter(Boolean).join(" · ");
  }
  if (it.kind === "table") {
    if (it.alias) return `alias${it.tail ? ` de <b>${e(it.tail)}</b>` : ""}${it.cte ? " · CTE" : ""}`;
    if (it.cte) return tr(`CTE <b>${e(it.label)}</b> declared earlier in this query`, `CTE <b>${e(it.label)}</b> déclarée plus haut dans cette requête`);
    return it.readsFrom ? tr(`dataset table <b>${e(it.dataset)}</b>`, `table du dataset <b>${e(it.dataset)}</b>`) : tr(`dataset <b>${e(it.dataset)}</b>: no readable table name`, `dataset <b>${e(it.dataset)}</b> : aucun nom de table lisible`);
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

let measured = null;
function glyphWidth(cs) {
  const font = `${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
  if (measured?.font === font) return measured.w;
  const ctx = document.createElement("canvas").getContext("2d");
  ctx.font = font;
  measured = { font, w: ctx.measureText("0123456789").width / 10 };
  return measured.w;
}
