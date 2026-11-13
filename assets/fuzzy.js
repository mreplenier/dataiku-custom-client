// Fuzzy matching, shared by the palette and the completion popup in a code
// field: both ask the same thing — how well does this name answer what was
// typed — and a name that ranks one way in one and another way in the other
// would be a surprise.

// match returns how well an entry matches, as {score, tier, span}: a score of
// 0 for no match at all, the tier it matched on, and the span of the text to
// underline when the match is one run. Higher is better; the shape of the
// scale matters more than its numbers.
//
// Four tiers, and a query takes the best one it reaches. An exact match, then
// a typed prefix, then the query found whole inside the text — at the start of
// a word first, since that is what someone means far more often than the
// middle of one. Below those, two ways of being nearly right that a search over
// six hundred names has to allow for: the query with a typo in it, and the
// query as letters scattered through the text. The typo beats the scatter,
// because `sinsitres` is a word someone typed too fast and `cse` is a shape
// someone typed on purpose, and the first is the likelier of the two when both
// fit.
export const NONE = { score: 0, tier: null, span: null };

export function match(text, q) {
  if (!q) return { score: 1, tier: "all", span: null };
  const haystack = text.toLowerCase();
  if (haystack === q) return { score: 1000, tier: "exact", span: [0, text.length] };

  const at = haystack.indexOf(q);
  if (at === 0) return { score: 700 - text.length, tier: "prefix", span: [0, q.length] };
  if (at > 0) {
    const before = haystack[at - 1];
    const boundary = before === " " || before === "_" || before === "." || before === "-";
    return { score: (boundary ? 500 : 300) - text.length - at, tier: "inside", span: [at, at + q.length] };
  }

  const near = approximate(haystack, q);
  if (near) {
    return { score: 220 - text.length - near.at - 60 * near.edits, tier: "near", span: [near.at, near.end] };
  }
  return scattered(haystack, q, text.length);
}

// scattered finds the letters of q in order, anywhere in the text. Worth having:
// it is how `cse` finds `compute_sinistres_export`, and nobody types the
// underscores. No span: marking six letters spread across a name makes it
// harder to read, not easier.
function scattered(haystack, q, length) {
  let i = 0;
  let gaps = 0;
  let last = -1;
  for (let j = 0; j < haystack.length && i < q.length; j++) {
    if (haystack[j] !== q[i]) continue;
    // A gap is a break between two matched letters: fewer breaks means the
    // letters sit closer to how they were typed.
    if (last >= 0 && j !== last + 1) gaps += 1;
    last = j;
    i += 1;
  }
  if (i < q.length) return NONE;
  return { score: 120 - gaps - length / 10, tier: "scattered", span: null };
}

// approximate finds q somewhere in the text with a few mistakes in it: a letter
// missing, one too many, one wrong, or two swapped. It returns where and how
// many, or null when nothing is within budget.
//
// The budget grows with the query — one mistake from five letters, two from
// ten — so that a short query cannot match a third of the flow (at four
// letters and one mistake, `mont` found every `ont`), and a long one survives
// the two typos a long name invites.
//
// The table is the edit distance of q against every substring of the text,
// which costs the two lengths multiplied: at twelve thousand column names of
// thirty characters against a ten-letter query it is a few million steps, and
// a keystroke has sixteen milliseconds to spend. Only the previous two rows are
// kept, with the start of each alignment carried alongside its cost so that
// the span can be underlined without a second pass.
// Three rows of scratch, grown to the longest text seen and never freed: the
// table is rebuilt for every entry on every keystroke, and allocating it each
// time was the cost, not filling it.
let scratch = { size: 0, cost: [], start: [] };

function approximate(haystack, q) {
  const budget = q.length >= 10 ? 2 : q.length >= 5 ? 1 : 0;
  if (!budget || haystack.length + budget < q.length) return null;
  // Cheap refusal first: a text missing more letters of the query than the
  // budget allows cannot hold it, and that is most of the flow for most queries.
  let missing = 0;
  for (const ch of q) if (!haystack.includes(ch) && ++missing > budget) return null;

  const n = haystack.length;
  const m = q.length;
  if (scratch.size < n + 1) {
    scratch = {
      size: n + 1,
      cost: [0, 1, 2].map(() => new Uint16Array(n + 1)),
      start: [0, 1, 2].map(() => new Uint16Array(n + 1)),
    };
  }
  // Row i holds, for each end position j in the text, the cost of matching the
  // first i letters of q ending there, and where that alignment began. Row 0
  // is free everywhere: the match may start at any letter of the text.
  let prev2 = null;
  let prev = { cost: scratch.cost[0], start: scratch.start[0] };
  for (let j = 0; j <= n; j++) { prev.cost[j] = 0; prev.start[j] = j; }
  for (let i = 1; i <= m; i++) {
    const cur = { cost: scratch.cost[i % 3], start: scratch.start[i % 3] };
    cur.cost[0] = i;
    cur.start[0] = 0;
    for (let j = 1; j <= n; j++) {
      const same = haystack[j - 1] === q[i - 1];
      // Substitute (or keep), delete a letter of q, insert a letter of the text.
      let cost = prev.cost[j - 1] + (same ? 0 : 1);
      let start = prev.start[j - 1];
      if (prev.cost[j] + 1 < cost) { cost = prev.cost[j] + 1; start = prev.start[j]; }
      if (cur.cost[j - 1] + 1 < cost) { cost = cur.cost[j - 1] + 1; start = cur.start[j - 1]; }
      // Two letters swapped count as one mistake, not two: it is the typo a
      // fast hand makes most.
      if (prev2 && i > 1 && j > 1 && haystack[j - 1] === q[i - 2] && haystack[j - 2] === q[i - 1]
          && prev2.cost[j - 2] + 1 < cost) {
        cost = prev2.cost[j - 2] + 1;
        start = prev2.start[j - 2];
      }
      cur.cost[j] = cost;
      cur.start[j] = start;
    }
    prev2 = prev;
    prev = cur;
  }
  let best = null;
  for (let j = 1; j <= n; j++) {
    const edits = prev.cost[j];
    if (edits > budget) continue;
    // The earliest of the equally good ends, so that the span is the leftmost
    // occurrence — the same choice indexOf makes above.
    if (!best || edits < best.edits) best = { edits, at: prev.start[j], end: j };
  }
  return best;
}
