// A column's trail, in the code.
//
// The trail is drawn on the flow; what it cannot show is the line of a recipe
// that made a hop. Go says where that is (dss/coltracesite.go) as ranges of the
// text, and this module draws them the way lint.js draws a remark: a layer of
// its own, same text and same metrics as the coloured copy, with the words
// marked by a background instead of a wave — so it lines up by construction and
// the text area is not touched.
//
// The ranges are about the text the trail read. Code that has changed since is
// not the code they describe: a site is only drawn where the words it covers
// are still the words it was read on, and a keystroke drops the lot.

import { escapeHTML } from "./api.js";

// wireTrailMarks returns { show, clear, reveal }. show takes the sites of one
// recipe and says how many were drawn; reveal selects one and scrolls to it.
export function wireTrailMarks({ code, hl }) {
  const layer = document.createElement("pre");
  layer.className = "editor-code editor-highlight editor-trailmarks";
  layer.setAttribute("aria-hidden", "true");
  layer.appendChild(document.createElement("code"));
  // Behind the coloured copy, so that the glyphs stay on top of the marks.
  hl.before(layer);

  let drawn = [];

  function sync() {
    layer.firstElementChild.style.transform = `translate(${-code.scrollLeft}px, ${-code.scrollTop}px)`;
  }

  function clear() {
    if (!drawn.length && !layer.firstElementChild.innerHTML) return;
    drawn = [];
    layer.firstElementChild.innerHTML = "";
  }

  function show(sites) {
    const text = code.value;
    drawn = (sites || []).filter((s) => stillThere(text, s));
    layer.firstElementChild.innerHTML = drawn.length ? marksHTML(text, drawn) : "";
    sync();
    return drawn;
  }

  // reveal puts a site in view and selects it, so that the caret is where the
  // eye is going to land.
  function reveal(site) {
    code.focus();
    code.setSelectionRange(site.from, site.to);
    const line = parseFloat(getComputedStyle(code).lineHeight) || 20;
    const want = (site.line - 1) * line - code.clientHeight / 3;
    code.scrollTop = Math.max(0, want);
    code.dispatchEvent(new Event("scroll"));
  }

  code.addEventListener("scroll", sync);
  // Typing makes the ranges about text that is gone.
  code.addEventListener("input", () => {
    if (drawn.length) {
      clear();
      layer.dispatchEvent(new Event("dku:trail-stale"));
    }
  });

  return { show, clear, reveal, layer };
}

// stillThere says the words a site covers are the ones it was read on. A site
// whose text was cut for length is compared by its start.
function stillThere(text, site) {
  const got = text.slice(site.from, site.to);
  return site.truncated ? got.startsWith(site.text) : got === site.text;
}

// marksHTML is the text with a span around each site and a stronger one around
// each column the site reads.
function marksHTML(text, sites) {
  const cuts = new Set([0, text.length]);
  for (const s of sites) {
    cuts.add(s.from);
    cuts.add(s.to);
    for (const r of s.refs || []) {
      cuts.add(r.from);
      cuts.add(r.to);
    }
  }
  const points = [...cuts].filter((p) => p >= 0 && p <= text.length).sort((a, b) => a - b);
  let out = "";
  for (let k = 0; k + 1 < points.length; k++) {
    const a = points[k], b = points[k + 1];
    const body = escapeHTML(text.slice(a, b));
    const inSite = sites.some((s) => s.from <= a && s.to >= b);
    if (!inSite) {
      out += body;
      continue;
    }
    const inRef = sites.some((s) => (s.refs || []).some((r) => r.from <= a && r.to >= b));
    out += `<span class="tm-site${inRef ? " tm-ref" : ""}">${body}</span>`;
  }
  return out + "\n";
}

// siteHTML is a site's text for a card: coloured by the editor's own
// highlighter, with the columns it reads marked. `highlight` is passed in so
// that this module does not decide which language the card speaks.
export function siteHTML(site, highlight, { maxLines = 14 } = {}) {
  let text = site.text;
  let cut = false;
  const lines = text.split("\n");
  if (lines.length > maxLines) {
    text = lines.slice(0, maxLines).join("\n");
    cut = true;
  }
  const box = document.createElement("div");
  box.innerHTML = highlight(text);
  // A highlighter that rewrote the text — it should not — would put the marks
  // on the wrong words; without marks the text is still right.
  if (box.textContent === text) {
    const ranges = (site.refs || [])
      .map((r) => [r.from - site.from, r.to - site.from])
      .filter(([a, b]) => a >= 0 && a < b && b <= text.length);
    wrapRanges(box, ranges);
  }
  return box.innerHTML + (cut || site.truncated ? '<span class="tc-cut">…</span>' : "");
}

// wrapRanges puts a <mark> around each stretch of the text, cutting the
// stretches that cross the highlighter's own elements into one piece per text
// node.
function wrapRanges(root, ranges) {
  if (!ranges.length) return;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const nodes = [];
  for (let at = 0, n = walker.nextNode(); n; n = walker.nextNode()) {
    nodes.push({ node: n, start: at, end: at + n.data.length });
    at += n.data.length;
  }
  for (const { node, start, end } of nodes) {
    const cuts = new Set([0, node.data.length]);
    let touched = false;
    for (const [a, b] of ranges) {
      if (b <= start || a >= end) continue;
      touched = true;
      cuts.add(Math.max(a, start) - start);
      cuts.add(Math.min(b, end) - start);
    }
    if (!touched) continue;
    const points = [...cuts].sort((x, y) => x - y);
    const frag = document.createDocumentFragment();
    for (let k = 0; k + 1 < points.length; k++) {
      const piece = node.data.slice(points[k], points[k + 1]);
      const from = start + points[k];
      if (ranges.some(([a, b]) => a <= from && b >= start + points[k + 1])) {
        const m = document.createElement("mark");
        m.className = "tc-ref";
        m.textContent = piece;
        frag.appendChild(m);
      } else {
        frag.appendChild(document.createTextNode(piece));
      }
    }
    node.replaceWith(frag);
  }
}
