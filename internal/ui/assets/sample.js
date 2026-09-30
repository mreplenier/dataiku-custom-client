// Rows on screen: a dataset's first lines, or what a recipe's query returned.
//
// One renderer for both, because it is one question — what does this data
// look like — asked from two places, and two tables would drift apart in the
// details that matter: which columns are numbers, what an empty cell means,
// whether the rows shown are all of them. All three are decided in Go and
// arrive with the rows; this draws them.

import { escapeHTML } from "./api.js";

// sampleHTML is the table and what it covers. `head` is what the caller has to
// say first — where the rows came from — and is plain text.
export function sampleHTML(s, head = "") {
  const cols = s.columns || [];
  const rows = s.rows || [];
  const count = rows.length
    ? `${rows.length} ligne${rows.length > 1 ? "s" : ""}${s.more ? ", et d'autres après" : ""}`
    : "Aucune ligne";
  const top = [head, count].filter(Boolean).join(" · ");
  const th = cols
    .map((c) => `<th class="${c.numeric ? "num" : ""}"><span class="smp-col">${escapeHTML(c.name)}</span>` +
      `${c.type ? `<span class="smp-type">${escapeHTML(c.type)}</span>` : ""}</th>`)
    .join("");
  const body = rows
    .map((r, i) => `<tr><td class="smp-n">${i + 1}</td>` + cols
      .map((c, j) => {
        const v = r[j] ?? "";
        return `<td class="${c.numeric ? "num" : ""}${v === "" ? " empty" : ""}">${escapeHTML(v)}</td>`;
      })
      .join("") + `</tr>`)
    .join("");
  const notes = (s.notes || []).map((n) => `<li>${escapeHTML(n)}</li>`).join("");
  return `<div class="smp-head">${escapeHTML(top)}</div>` +
    (cols.length
      ? `<div class="smp-scroll"><table class="smp"><thead><tr><th class="smp-n"></th>${th}</tr></thead>` +
        `<tbody>${body}</tbody></table></div>`
      : "") +
    (notes ? `<ul class="smp-notes">${notes}</ul>` : "");
}
