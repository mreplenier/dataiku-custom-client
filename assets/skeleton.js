// What a panel shows while a read is in flight: the shape of what is coming, in
// bars that shimmer, under the sentence that says what is being read.
//
// The shape is a promise only about its kind — a table, a list of saves, lines
// of code — never about its size, which is not known yet. The widths are fixed
// by position rather than drawn at random, so that the same read looks the same
// twice and a repaint does not make the bars jump.

const WIDTHS = [62, 38, 78, 50, 70, 44, 84, 56];
const width = (i) => WIDTHS[i % WIDTHS.length];

// skeleton returns the HTML of a placeholder. `shape` is "table", "list" or
// "code".
export function skeleton(shape) {
  if (shape === "table") {
    const rows = [`<div class="skel-row head">${bars(5, 0)}</div>`];
    for (let r = 1; r <= 7; r++) rows.push(`<div class="skel-row">${bars(5, r)}</div>`);
    return `<div class="skel skel-table" aria-hidden="true">${rows.join("")}</div>`;
  }
  if (shape === "list") {
    let out = "";
    for (let r = 0; r < 4; r++) {
      out += `<div class="skel-save"><i class="skel-bar skel-dot"></i><div>
        <i class="skel-bar" style="--w:${width(r)}%"></i><i class="skel-bar thin" style="--w:${width(r + 3) / 2}%"></i></div></div>`;
    }
    return `<div class="skel" aria-hidden="true">${out}</div>`;
  }
  let lines = "";
  for (let r = 0; r < 9; r++) lines += `<i class="skel-bar" style="--w:${width(r * 3)}%; margin-left:${(r % 3) * 14}px"></i>`;
  return `<div class="skel skel-code" aria-hidden="true">${lines}</div>`;
}

function bars(n, row) {
  let out = "";
  for (let c = 0; c < n; c++) out += `<i class="skel-bar" style="--w:${row === 0 ? 55 : width(row * 2 + c * 3)}%"></i>`;
  return out;
}
