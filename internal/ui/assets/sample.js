// Rows on screen: a dataset's first lines, or what a recipe's query returned.
//
// One renderer for both, because it is one question — what does this data
// look like — asked from two places, and two tables would drift apart in the
// details that matter: which columns are numbers, what an empty cell means,
// whether the rows shown are all of them. All of it is decided in Go and
// arrives with the rows — the profile under each column name, the two orders
// each column sorts in, the cells whose value was cut; this draws them and
// rearranges rows by the indices it was given.

import { escapeHTML } from "./api.js";

// The state of each mounted table, by its box: the rows it shows, the sort on
// them and what its owner wants to hear about. A box is re-rendered by
// innerHTML, so its one listener is attached once and reads the state here.
const mounted = new WeakMap();

// sampleHTML is the table and what it covers. `head` is what the caller has to
// say first — where the rows came from — and is plain text. `sort` is the
// order shown, { col, dir }, when there is one; `tools` is markup the caller
// puts at the end of the head line.
export function sampleHTML(s, head = "", sort = null, tools = "") {
  const cols = s.columns || [];
  const rows = s.rows || [];
  const count = rows.length
    ? `${rows.length} ligne${rows.length > 1 ? "s" : ""}${s.more ? ", et d'autres après" : ""}`
    : "Aucune ligne";
  const top = [head, count].filter(Boolean).join(" · ");
  const th = cols.map((c, j) => headHTML(s, c, j, sort)).join("");
  const notes = (s.notes || []).map((n) => `<li>${escapeHTML(n)}</li>`).join("");
  return `<div class="smp-head"><span class="smp-count">${escapeHTML(top)}</span>${tools}</div>` +
    (cols.length
      ? `<div class="smp-scroll"><table class="smp"><thead><tr><th class="smp-n"></th>${th}</tr></thead>` +
        `<tbody>${bodyHTML(s, sort)}</tbody></table></div>`
      : "") +
    (notes ? `<ul class="smp-notes">${notes}</ul>` : "");
}

function headHTML(s, c, j, sort) {
  const p = (s.profiles || [])[j];
  const arrow = sort && sort.col === j ? (sort.dir === "asc" ? " ↑" : " ↓") : "";
  const sorted = arrow ? " sorted" : "";
  return `<th class="${c.numeric ? "num" : ""}${sorted}" data-col="${j}" aria-sort="${
      arrow ? (sort.dir === "asc" ? "ascending" : "descending") : "none"}">` +
    `<button class="smp-colbtn" type="button" data-col="${j}" title="${escapeHTML(profileTitle(s, c, p))}">` +
    `<span class="smp-col">${escapeHTML(c.name)}${arrow}</span>` +
    `${c.type ? `<span class="smp-type">${escapeHTML(c.type)}</span>` : ""}` +
    (p ? profileHTML(s, c, p) : "") +
    `</button></th>`;
}

// profileHTML is the column's shape in one line: a histogram for a number, the
// share of its most frequent values for anything else, and the figure that
// matters most beside it.
function profileHTML(s, c, p) {
  const n = (s.rows || []).length;
  if (!n) return "";
  let graph = "";
  if (p.bins && p.bins.length) {
    const peak = Math.max(...p.bins);
    graph = `<span class="smp-hist" aria-hidden="true">` +
      p.bins.map((b) => `<i style="height:${b ? Math.max(8, Math.round((b / peak) * 100)) : 0}%"></i>`).join("") +
      `</span>`;
  } else {
    const parts = (p.top || []).map((t, k) => `<i class="t${k}" style="width:${(t.count / n) * 100}%"></i>`);
    if (p.empty) parts.push(`<i class="e" style="width:${(p.empty / n) * 100}%"></i>`);
    graph = `<span class="smp-bar" aria-hidden="true">${parts.join("")}</span>`;
  }
  let fig;
  if (p.empty === n) fig = "toujours vide";
  else if (p.bins && p.bins.length) fig = `${p.min} … ${p.max}`;
  else if (p.unique) fig = "toutes différentes";
  else fig = `${p.distinct} valeur${p.distinct > 1 ? "s" : ""}`;
  if (p.empty && p.empty < n) fig += ` · ${p.empty} vide${p.empty > 1 ? "s" : ""}`;
  return `<span class="smp-prof">${p.empty === n ? "" : graph}<span class="smp-fig">${escapeHTML(fig)}</span></span>`;
}

function profileTitle(s, c, p) {
  if (!p) return c.name;
  const n = (s.rows || []).length;
  const lines = [`Sur ${n} ligne${n > 1 ? "s" : ""} lue${n > 1 ? "s" : ""}, pas sur le dataset :`];
  lines.push(`${p.distinct} valeur${p.distinct > 1 ? "s" : ""} distincte${p.distinct > 1 ? "s" : ""}, ${p.empty} vide${p.empty > 1 ? "s" : ""}`);
  if (p.min !== undefined && p.min !== "") lines.push(`de ${p.min} à ${p.max}`);
  if (p.unreadable) lines.push(`${p.unreadable} cellule${p.unreadable > 1 ? "s" : ""} qui ne sont pas des nombres`);
  for (const t of p.top || []) lines.push(`${t.value} · ${t.count}`);
  lines.push("Cliquer pour trier ou filtrer.");
  return lines.join("\n");
}

function bodyHTML(s, sort) {
  const cols = s.columns || [];
  const rows = s.rows || [];
  const order = sort ? (s.orders || [])[sort.col]?.[sort.dir] : null;
  const cut = new Set((s.cut || []).map(([r, j]) => r + ":" + j));
  return (order || rows.map((_, i) => i))
    .map((i) => {
      const r = rows[i];
      return `<tr data-row="${i}"><td class="smp-n">${i + 1}</td>` + cols
        .map((c, j) => {
          const v = r[j] ?? "";
          const cls = `${c.numeric ? "num" : ""}${v === "" ? " empty" : ""}${cut.has(i + ":" + j) ? " cut" : ""}`;
          return `<td class="${cls.trim()}" data-col="${j}">${escapeHTML(v)}</td>`;
        })
        .join("") + `</tr>`;
    })
    .join("");
}

// wireSample makes a table already in box answer: a column name opens what
// can be done with the column, a cell what can be done with its value. Both
// go through the app's menu, which `openMenu` is. `onFilter(term)` is given
// only where rows can be read again through a filter — a dataset, not a
// query's result — and `onCompose(col)` opens the filter form on a column.
export function wireSample(box, s, { openMenu, onFilter, onCompose, sort = null, onSort, notify = () => {} } = {}) {
  const first = !mounted.has(box);
  mounted.set(box, { s, openMenu, onFilter, onCompose, sort, onSort, notify });
  if (!first) return;
  box.addEventListener("click", (e) => {
    const st = mounted.get(box);
    if (!st || !st.openMenu || !(e.target instanceof Element)) return;
    const head = e.target.closest(".smp-colbtn");
    if (head && box.contains(head)) {
      st.openMenu({ x: e.clientX, y: e.clientY, items: columnItems(box, st, Number(head.dataset.col)) });
      return;
    }
    const td = e.target.closest("td[data-col]");
    // A drag that selected text is someone copying by hand, not asking.
    if (String(window.getSelection?.() || "")) return;
    if (td && box.contains(td)) {
      const row = Number(td.parentElement.dataset.row);
      const col = Number(td.dataset.col);
      st.openMenu({ x: e.clientX, y: e.clientY, items: cellItems(st, row, col, td.classList.contains("cut")) });
    }
  });
}

function setSort(box, st, sort) {
  st.sort = sort;
  const table = box.querySelector(".smp");
  if (!table) return;
  table.querySelector("tbody").innerHTML = bodyHTML(st.s, sort);
  const ths = table.querySelectorAll("thead th[data-col]");
  const cols = st.s.columns || [];
  ths.forEach((th, j) => { th.outerHTML = headHTML(st.s, cols[j], j, sort); });
  if (st.onSort) st.onSort(sort);
}

function columnItems(box, st, j) {
  const c = st.s.columns[j];
  const p = (st.s.profiles || [])[j] || {};
  const n = (st.s.rows || []).length;
  const on = st.sort && st.sort.col === j ? st.sort.dir : null;
  const items = [
    { head: c.name + (c.type ? ` · ${c.type}` : "") },
    { label: c.numeric ? "Trier du plus petit au plus grand" : "Trier de A à Z", hint: on === "asc" ? "✓" : "",
      run: () => setSort(box, st, { col: j, dir: "asc" }) },
    { label: c.numeric ? "Trier du plus grand au plus petit" : "Trier de Z à A", hint: on === "desc" ? "✓" : "",
      run: () => setSort(box, st, { col: j, dir: "desc" }) },
  ];
  if (st.sort) items.push({ label: "Ordre de lecture", title: "L'ordre dans lequel DSS a rendu les lignes",
    run: () => setSort(box, st, null) });
  if (!st.onFilter) return items;
  // The most frequent values are at most three, so the menu stays short;
  // their counts are about the rows read, and the heading says it.
  items.push({ sep: true }, { head: `Filtrer le dataset · fréquences sur ${n} lignes lues` });
  for (const t of p.top || []) {
    items.push({ label: `= ${short(t.value)}`, hint: String(t.count),
      run: () => st.onFilter({ column: c.name, op: "eq", value: t.value }) });
  }
  if (p.empty) {
    items.push({ label: "est vide", hint: String(p.empty), run: () => st.onFilter({ column: c.name, op: "empty" }) },
      { label: "n'est pas vide", run: () => st.onFilter({ column: c.name, op: "nonempty" }) });
  }
  items.push({ label: "Autre filtre sur cette colonne…", run: () => st.onCompose && st.onCompose(c.name) });
  return items;
}

function cellItems(st, row, j, cut) {
  const c = st.s.columns[j];
  const v = (st.s.rows[row] || [])[j] ?? "";
  const items = [{ head: `${c.name} · ligne ${row + 1}` }];
  const f = st.onFilter;
  if (f) {
    if (v === "") {
      items.push({ label: "Filtrer : est vide", run: () => f({ column: c.name, op: "empty" }) },
        { label: "Exclure : n'est pas vide", run: () => f({ column: c.name, op: "nonempty" }) });
    } else if (cut) {
      // What is on screen is not the value: = would look for another one.
      // The beginning shown is exact, and « commence par » says only that.
      const start = v.replace(/…$/, "");
      items.push({ label: `Commence par « ${short(start)} »`, title: "Valeur coupée à l'affichage : seul son début est sûr",
        run: () => f({ column: c.name, op: "starts", value: start }) });
    } else {
      items.push({ label: `= ${short(v)}`, run: () => f({ column: c.name, op: "eq", value: v }) },
        { label: `≠ ${short(v)}`, run: () => f({ column: c.name, op: "ne", value: v }) });
      if (c.numeric) {
        items.push({ label: `≥ ${short(v)}`, run: () => f({ column: c.name, op: "ge", value: v }) },
          { label: `≤ ${short(v)}`, run: () => f({ column: c.name, op: "le", value: v }) });
      }
    }
    items.push({ sep: true });
  }
  items.push({ label: cut ? "Copier le début affiché" : "Copier la valeur", disabled: v === "",
    run: () => copy(cut ? v.replace(/…$/, "") : v, st.notify) });
  return items;
}

function short(v) {
  return v.length > 40 ? v.slice(0, 39) + "…" : v;
}

async function copy(text, notify) {
  try {
    await navigator.clipboard.writeText(text);
    notify(`Copié : ${short(text)}`, "");
  } catch {
    notify("Copie refusée par le navigateur.", "warn");
  }
}
