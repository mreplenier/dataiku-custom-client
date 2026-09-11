// Canvas renderer for the flow graph.
//
// Positions arrive already computed from the Go side, so this file only paints.
// Three techniques keep a large flow at frame rate, and each is load-bearing:
//
//   Culling      — only nodes and edges intersecting the viewport are visited.
//   Batching     — draw calls are grouped by colour so fillStyle changes once
//                  per group rather than once per node; state changes are the
//                  expensive part of Canvas2D, not the fills.
//   Level of detail — text is dropped below a zoom threshold. Shaping thousands
//                  of labels costs far more than every rectangle combined, and
//                  at that scale the text is illegible anyway.

const NODE_COLORS = {
  dataset: "--node-dataset",
  recipe: "--node-recipe",
  managed_folder: "--node-folder",
  saved_model: "--node-model",
  model_evaluation_store: "--node-model",
  streaming_endpoint: "--node-streaming",
  unknown: "--node-unknown",
};

// Zoom thresholds. Below TEXT the labels go; below SIMPLE the cards become
// plain rectangles drawn in one batched path per colour.
const LOD = { TEXT: 0.5, SIMPLE: 0.22 };

// A zone's label is drawn in flow coordinates, like everything else, so it stays
// welded to its band: a label sized in screen pixels keeps its size while the
// band grows under it, which reads as the name drifting as you zoom. Below MIN
// it would be a smudge, and is dropped rather than shrunk — the same bargain the
// node labels make.
const ZONE_LABEL = { SIZE: 15, X: 14, BASELINE: 23, MIN: 0.3 };

const MIN_SCALE = 0.02;
const MAX_SCALE = 3;

export class FlowView {
  constructor(canvas) {
    this.canvas = canvas;
    this.ctx = canvas.getContext("2d", { alpha: false });

    this.nodes = [];
    this.edges = [];
    this.zones = [];
    this.contentW = 0;
    this.contentH = 0;

    // Viewport transform: flow coords -> screen = (p * scale) + offset.
    this.scale = 1;
    this.offsetX = 0;
    this.offsetY = 0;

    this.hover = null;
    this.selected = null;
    this.matches = null; // Set of ids when a filter is active, else null

    this.grid = null; // spatial index for hit testing
    this.cellSize = 400;

    this.dirty = false;
    this.listeners = { select: [], hover: [], viewport: [] };

    this.colors = readColors();
    this.dpr = window.devicePixelRatio || 1;

    this._bindEvents();
    this._observeResize();
  }

  on(event, fn) {
    if (this.listeners[event]) this.listeners[event].push(fn);
    return this;
  }

  _emit(event, payload) {
    for (const fn of this.listeners[event] || []) fn(payload);
  }

  // ---- data ----

  setData(flow) {
    this.nodes = flow.nodes || [];
    this.edges = flow.edges || [];
    this.zones = flow.zones || [];
    this.contentW = flow.width || 0;
    this.contentH = flow.height || 0;
    this.hover = null;
    this.selected = null;
    this.matches = null;

    // Index nodes by id once: edges reference ids, and resolving them per frame
    // through a linear scan is what turns a large flow quadratic.
    this.byId = new Map();
    for (const n of this.nodes) this.byId.set(n.id, n);

    this._prepareLabels();
    this._buildIndex();
    this.fit();
  }

  // refreshColors re-reads the palette after a theme change. Every colour the
  // renderer uses comes from the stylesheet, but two of them are read once and
  // kept: the palette itself, and the per-node colour baked in by
  // _prepareLabels. Both have to be refreshed or the graph keeps the old theme
  // while the chrome around it changes.
  refreshColors() {
    this.colors = readColors();
    for (const n of this.nodes) {
      n._color = this.colors[NODE_COLORS[n.kind] || "--node-unknown"];
    }
    this.schedule();
  }

  // Labels are truncated once, at the node's fixed width, rather than per
  // frame: measureText is costly and the width never changes with zoom.
  _prepareLabels() {
    const ctx = this.ctx;
    ctx.save();
    ctx.font = labelFont();
    for (const n of this.nodes) {
      n._label = truncate(ctx, n.name || n.id, n.w - 26);
      n._sub = n.subType ? truncate(ctx, n.subType, n.w - 26) : "";
      n._color = this.colors[NODE_COLORS[n.kind] || "--node-unknown"];
    }
    ctx.restore();
  }

  _buildIndex() {
    this.grid = new Map();
    if (!this.nodes.length) return;
    for (const n of this.nodes) {
      const c0 = Math.floor(n.x / this.cellSize);
      const c1 = Math.floor((n.x + n.w) / this.cellSize);
      const r0 = Math.floor(n.y / this.cellSize);
      const r1 = Math.floor((n.y + n.h) / this.cellSize);
      for (let c = c0; c <= c1; c++) {
        for (let r = r0; r <= r1; r++) {
          const key = c + ":" + r;
          let bucket = this.grid.get(key);
          if (!bucket) this.grid.set(key, (bucket = []));
          bucket.push(n);
        }
      }
    }
  }

  // ---- viewport ----

  get viewW() { return this.canvas.clientWidth; }
  get viewH() { return this.canvas.clientHeight; }

  fit(padding = 48) {
    if (!this.contentW || !this.contentH) {
      this.scale = 1;
      this.offsetX = 0;
      this.offsetY = 0;
      this.schedule();
      return;
    }
    const sx = (this.viewW - padding * 2) / this.contentW;
    const sy = (this.viewH - padding * 2) / this.contentH;
    this.scale = clamp(Math.min(sx, sy), MIN_SCALE, 1);
    this.offsetX = (this.viewW - this.contentW * this.scale) / 2;
    this.offsetY = (this.viewH - this.contentH * this.scale) / 2;
    this.schedule();
    this._emit("viewport", this.scale);
  }

  // Zoom anchored on a screen point, so the graph stays put under the cursor.
  zoomAt(factor, sx, sy) {
    const next = clamp(this.scale * factor, MIN_SCALE, MAX_SCALE);
    if (next === this.scale) return;
    const fx = (sx - this.offsetX) / this.scale;
    const fy = (sy - this.offsetY) / this.scale;
    this.scale = next;
    this.offsetX = sx - fx * this.scale;
    this.offsetY = sy - fy * this.scale;
    this.schedule();
    this._emit("viewport", this.scale);
  }

  zoomBy(factor) {
    this.zoomAt(factor, this.viewW / 2, this.viewH / 2);
  }

  centerOn(node, targetScale) {
    if (targetScale) this.scale = clamp(targetScale, MIN_SCALE, MAX_SCALE);
    this.offsetX = this.viewW / 2 - (node.x + node.w / 2) * this.scale;
    this.offsetY = this.viewH / 2 - (node.y + node.h / 2) * this.scale;
    this.schedule();
    this._emit("viewport", this.scale);
  }

  toFlow(sx, sy) {
    return { x: (sx - this.offsetX) / this.scale, y: (sy - this.offsetY) / this.scale };
  }

  // Visible region in flow coordinates, grown by a margin so that a node just
  // off screen still contributes its edge stubs.
  _visibleBounds(margin = 200) {
    const a = this.toFlow(-margin, -margin);
    const b = this.toFlow(this.viewW + margin, this.viewH + margin);
    return { x0: a.x, y0: a.y, x1: b.x, y1: b.y };
  }

  // ---- filtering ----

  setFilter(query) {
    const q = (query || "").trim().toLowerCase();
    if (!q) {
      this.matches = null;
      this.schedule();
      return 0;
    }
    this.matches = new Set();
    for (const n of this.nodes) {
      const hay = (n.name + " " + n.id + " " + (n.subType || "")).toLowerCase();
      if (hay.includes(q)) this.matches.add(n.id);
    }
    this.schedule();
    return this.matches.size;
  }

  // setMatches lets a caller light up a set of nodes it computed itself — the
  // lineage walk — through the same channel the text filter uses. Only one of
  // them can own the set at a time, which is the honest constraint: the graph
  // has one foreground.
  setMatches(ids) {
    this.matches = ids && ids.size ? ids : null;
    this.schedule();
    return this.matches ? this.matches.size : 0;
  }

  // Frames the current matches, which is what makes filtering feel like
  // navigation rather than mere dimming.
  zoomToMatches(padding = 80) {
    if (!this.matches || !this.matches.size) return;
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const n of this.nodes) {
      if (!this.matches.has(n.id)) continue;
      x0 = Math.min(x0, n.x); y0 = Math.min(y0, n.y);
      x1 = Math.max(x1, n.x + n.w); y1 = Math.max(y1, n.y + n.h);
    }
    const w = x1 - x0, h = y1 - y0;
    if (!(w > 0) || !(h > 0)) return;
    const sx = (this.viewW - padding * 2) / w;
    const sy = (this.viewH - padding * 2) / h;
    this.scale = clamp(Math.min(sx, sy), MIN_SCALE, MAX_SCALE);
    this.offsetX = this.viewW / 2 - (x0 + w / 2) * this.scale;
    this.offsetY = this.viewH / 2 - (y0 + h / 2) * this.scale;
    this.schedule();
    this._emit("viewport", this.scale);
  }

  // ---- hit testing ----

  nodeAt(sx, sy) {
    if (!this.grid) return null;
    const p = this.toFlow(sx, sy);
    const key = Math.floor(p.x / this.cellSize) + ":" + Math.floor(p.y / this.cellSize);
    const bucket = this.grid.get(key);
    if (!bucket) return null;
    // Reverse order so the node drawn last — the one visually on top — wins.
    for (let i = bucket.length - 1; i >= 0; i--) {
      const n = bucket[i];
      if (p.x >= n.x && p.x <= n.x + n.w && p.y >= n.y && p.y <= n.y + n.h) return n;
    }
    return null;
  }

  select(id) {
    this.selected = id ? this.byId.get(id) || null : null;
    this.schedule();
    this._emit("select", this.selected);
  }

  // ---- render loop ----

  schedule() {
    if (this.dirty) return;
    this.dirty = true;
    requestAnimationFrame(() => {
      this.dirty = false;
      this.draw();
    });
  }

  _resize() {
    this.dpr = window.devicePixelRatio || 1;
    const w = Math.max(1, Math.round(this.viewW * this.dpr));
    const h = Math.max(1, Math.round(this.viewH * this.dpr));
    if (this.canvas.width !== w || this.canvas.height !== h) {
      this.canvas.width = w;
      this.canvas.height = h;
    }
    this.schedule();
  }

  draw() {
    const ctx = this.ctx;
    const { scale } = this;

    ctx.save();
    ctx.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    ctx.fillStyle = this.colors["--bg"];
    ctx.fillRect(0, 0, this.viewW, this.viewH);

    if (!this.nodes.length) { ctx.restore(); return; }

    ctx.translate(this.offsetX, this.offsetY);
    ctx.scale(scale, scale);

    const view = this._visibleBounds();
    const simple = scale < LOD.SIMPLE;
    const withText = scale >= LOD.TEXT;

    if (this.zones.length) this._drawZones(ctx, view, scale);
    this._drawEdges(ctx, view, scale);
    if (simple) this._drawNodesSimple(ctx, view);
    else this._drawNodes(ctx, view, withText, scale);

    ctx.restore();
  }

  // Zone bands. They are drawn first and never on top: a zone is context for
  // the flow, and anything that competes with the nodes for attention is a band
  // doing too much. Hence a wash of the zone's own colour, a hairline, and a
  // label — no fill strong enough to change how the cards inside it read.
  _drawZones(ctx, view, scale) {
    const withLabel = scale >= ZONE_LABEL.MIN;
    ctx.save();
    if (withLabel) {
      ctx.font = `600 ${ZONE_LABEL.SIZE}px ${fontStack()}`;
      ctx.textBaseline = "alphabetic";
    }
    for (const z of this.zones) {
      if (z.x > view.x1 || z.x + z.w < view.x0 || z.y > view.y1 || z.y + z.h < view.y0) continue;

      const tint = z.color || this.colors["--text-faint"];
      roundRect(ctx, z.x, z.y, z.w, z.h, 12);
      ctx.fillStyle = withAlpha(tint, 0.07);
      ctx.fill();
      ctx.lineWidth = Math.max(0.6, 1 / scale);
      ctx.strokeStyle = withAlpha(tint, 0.35);
      ctx.stroke();

      if (!withLabel) continue;
      ctx.fillStyle = withAlpha(tint, 0.9);
      const name = truncate(ctx, z.name || z.id, z.w - 2 * ZONE_LABEL.X);
      ctx.fillText(name, z.x + ZONE_LABEL.X, z.y + ZONE_LABEL.BASELINE);
    }
    ctx.restore();
  }

  _drawEdges(ctx, view, scale) {
    const filtering = this.matches !== null;
    ctx.lineWidth = Math.max(0.6, 1.1 / scale);

    // One path per stroke style: a stroke() per edge would dominate the frame
    // on a dense flow. An edge with both ends inside the match set keeps the
    // ordinary colour while the rest recede — without that, a lineage would be
    // a set of lit nodes joined by invisible lines, which is the opposite of
    // what was asked.
    const inside = [];
    const highlighted = [];
    const crossing = [];
    ctx.beginPath();
    for (const e of this.edges) {
      const pts = e.points;
      if (!pts || pts.length < 2) continue;
      if (!segmentVisible(pts, view)) continue;

      if (this._edgeIsFocused(e)) { highlighted.push(pts); continue; }
      // A dependency that leaves its zone is not routed like the others: it
      // runs straight from one box to the next, and is drawn dashed so a line
      // passing over a zone reads as passing over rather than belonging to it.
      if (e.cross) { crossing.push(pts); continue; }
      if (filtering && this.matches.has(e.from) && this.matches.has(e.to)) {
        inside.push(pts);
        continue;
      }
      tracePath(ctx, pts, scale);
    }
    ctx.strokeStyle = filtering ? this.colors["--edge-dim"] : this.colors["--edge"];
    ctx.stroke();

    if (crossing.length) {
      ctx.save();
      ctx.setLineDash([6 / scale, 5 / scale]);
      ctx.strokeStyle = filtering ? this.colors["--edge-dim"] : this.colors["--edge"];
      ctx.lineWidth = Math.max(0.5, 0.9 / scale);
      ctx.beginPath();
      for (const pts of crossing) tracePath(ctx, pts, scale);
      ctx.stroke();
      ctx.restore();
    }

    if (inside.length) {
      ctx.beginPath();
      ctx.strokeStyle = this.colors["--edge"];
      for (const pts of inside) tracePath(ctx, pts, scale);
      ctx.stroke();
    }

    if (highlighted.length) {
      ctx.beginPath();
      ctx.strokeStyle = this.colors["--accent"];
      ctx.lineWidth = Math.max(1.1, 1.7 / scale);
      for (const pts of highlighted) tracePath(ctx, pts, scale);
      ctx.stroke();
    }
  }

  // An edge is focused when it touches the selection or the hovered node,
  // which is how the graph answers "what feeds this?" without a click.
  _edgeIsFocused(e) {
    const focus = this.selected?.id || this.hover?.id;
    if (!focus) return false;
    return e.from === focus || e.to === focus;
  }

  // At very low zoom a node is a couple of pixels: colour and position are the
  // only information that survives, so draw exactly that, batched per colour.
  _drawNodesSimple(ctx, view) {
    const groups = new Map();
    for (const n of this.nodes) {
      if (n.x > view.x1 || n.x + n.w < view.x0 || n.y > view.y1 || n.y + n.h < view.y0) continue;
      const dimmed = this.matches !== null && !this.matches.has(n.id);
      const color = dimmed ? this.colors["--text-faint"] : n._color;
      let bucket = groups.get(color);
      if (!bucket) groups.set(color, (bucket = []));
      bucket.push(n);
    }
    for (const [color, bucket] of groups) {
      ctx.fillStyle = color;
      ctx.globalAlpha = 0.85;
      ctx.beginPath();
      for (const n of bucket) ctx.rect(n.x, n.y, n.w, n.h);
      ctx.fill();
    }
    ctx.globalAlpha = 1;
  }

  _drawNodes(ctx, view, withText, scale) {
    const radius = 6;
    const filtering = this.matches !== null;
    const selectedId = this.selected?.id;
    const hoverId = this.hover?.id;

    if (withText) {
      ctx.font = labelFont();
      ctx.textBaseline = "middle";
    }

    for (const n of this.nodes) {
      if (n.x > view.x1 || n.x + n.w < view.x0 || n.y > view.y1 || n.y + n.h < view.y0) continue;

      const dimmed = filtering && !this.matches.has(n.id);
      const isSelected = n.id === selectedId;
      const isHover = n.id === hoverId;

      ctx.globalAlpha = dimmed ? 0.3 : 1;

      // Card body.
      roundRect(ctx, n.x, n.y, n.w, n.h, radius);
      ctx.fillStyle = this.colors["--bg-elevated"];
      ctx.fill();

      // A left stripe in the kind's colour: it survives at small sizes, where
      // an icon would not, and keeps the card itself neutral.
      ctx.save();
      roundRect(ctx, n.x, n.y, n.w, n.h, radius);
      ctx.clip();
      ctx.fillStyle = n._color;
      ctx.fillRect(n.x, n.y, 3, n.h);
      ctx.restore();

      // Border. Foreign objects get a dashed one: they belong to another
      // project and cannot be edited from here.
      ctx.lineWidth = (isSelected ? 1.8 : 1) / scale;
      ctx.strokeStyle = isSelected
        ? this.colors["--accent"]
        : isHover
        ? this.colors["--border-strong"]
        : this.colors["--border"];
      if (n.foreign) ctx.setLineDash([4 / scale, 3 / scale]);
      roundRect(ctx, n.x, n.y, n.w, n.h, radius);
      ctx.stroke();
      ctx.setLineDash([]);

      if (withText) {
        const tx = n.x + 12;
        if (n._sub) {
          ctx.fillStyle = this.colors["--text"];
          ctx.fillText(n._label, tx, n.y + n.h / 2 - 7);
          ctx.font = subFont();
          ctx.fillStyle = this.colors["--text-faint"];
          ctx.fillText(n._sub, tx, n.y + n.h / 2 + 8);
          ctx.font = labelFont();
        } else {
          ctx.fillStyle = this.colors["--text"];
          ctx.fillText(n._label, tx, n.y + n.h / 2);
        }
      }
    }
    ctx.globalAlpha = 1;
  }

  // ---- events ----

  _bindEvents() {
    const c = this.canvas;
    let dragging = false;
    let moved = false;
    let lastX = 0, lastY = 0;

    c.addEventListener("pointerdown", (e) => {
      c.setPointerCapture(e.pointerId);
      dragging = true;
      moved = false;
      lastX = e.offsetX;
      lastY = e.offsetY;
      c.classList.add("panning");
    });

    c.addEventListener("pointermove", (e) => {
      if (dragging) {
        const dx = e.offsetX - lastX;
        const dy = e.offsetY - lastY;
        // A few pixels of slack so a click with a shaky hand still selects.
        if (Math.abs(dx) + Math.abs(dy) > 2) moved = true;
        this.offsetX += dx;
        this.offsetY += dy;
        lastX = e.offsetX;
        lastY = e.offsetY;
        this.schedule();
        return;
      }
      const hit = this.nodeAt(e.offsetX, e.offsetY);
      if (hit !== this.hover) {
        this.hover = hit;
        c.classList.toggle("over-node", !!hit);
        this._emit("hover", hit);
        this.schedule();
      }
    });

    c.addEventListener("pointerup", (e) => {
      dragging = false;
      c.classList.remove("panning");
      if (!moved) this.select(this.nodeAt(e.offsetX, e.offsetY)?.id || null);
    });

    c.addEventListener("pointerleave", () => {
      if (this.hover) {
        this.hover = null;
        this._emit("hover", null);
        this.schedule();
      }
    });

    c.addEventListener(
      "wheel",
      (e) => {
        e.preventDefault();
        // Trackpads report ctrlKey for pinch; both gestures mean zoom here.
        const factor = Math.exp(-e.deltaY * 0.0015);
        this.zoomAt(factor, e.offsetX, e.offsetY);
      },
      { passive: false }
    );

    c.addEventListener("dblclick", (e) => {
      const hit = this.nodeAt(e.offsetX, e.offsetY);
      if (hit) this.centerOn(hit, Math.max(this.scale, 1));
      else this.fit();
    });
  }

  _observeResize() {
    if (typeof ResizeObserver === "function") {
      new ResizeObserver(() => this._resize()).observe(this.canvas);
    } else {
      window.addEventListener("resize", () => this._resize());
    }
    this._resize();
  }
}

// ---- helpers ----

// Reading the palette from CSS keeps one source of truth: changing a token in
// app.css restyles the graph too, with no duplicated hex values to forget.
function readColors() {
  const s = getComputedStyle(document.documentElement);
  const names = [
    "--bg", "--bg-panel", "--bg-elevated", "--border", "--border-strong",
    "--text", "--text-dim", "--text-faint", "--accent", "--edge", "--edge-dim",
    "--node-dataset", "--node-recipe", "--node-folder", "--node-model",
    "--node-streaming", "--node-unknown",
  ];
  const out = {};
  for (const n of names) out[n] = s.getPropertyValue(n).trim();
  return out;
}

// withAlpha turns a zone's colour into a wash. DSS stores zone colours as
// #rrggbb, but a theme token can land here too when a zone has none, so both the
// hex and the rgb() forms have to work; anything else is passed through and the
// canvas decides.
function withAlpha(color, alpha) {
  const c = (color || "").trim();
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(c);
  if (hex) {
    let h = hex[1];
    if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
    const n = parseInt(h, 16);
    return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
  }
  const rgb = /^rgba?\(([^)]+)\)$/i.exec(c);
  if (rgb) {
    const [r, g, b] = rgb[1].split(",").map((v) => parseFloat(v));
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  return c;
}

function labelFont() {
  return `500 12px ${fontStack()}`;
}
function subFont() {
  return `400 10.5px ${fontStack()}`;
}
function fontStack() {
  return getComputedStyle(document.documentElement).getPropertyValue("--font").trim() ||
    "system-ui, sans-serif";
}

function truncate(ctx, text, maxWidth) {
  if (!text) return "";
  if (ctx.measureText(text).width <= maxWidth) return text;
  // Binary search rather than trimming a character at a time: on a flow with
  // thousands of long names the difference is visible at load.
  let lo = 0, hi = text.length;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (ctx.measureText(text.slice(0, mid) + "…").width <= maxWidth) lo = mid;
    else hi = mid - 1;
  }
  return text.slice(0, lo) + "…";
}

function clamp(v, lo, hi) {
  return v < lo ? lo : v > hi ? hi : v;
}

function roundRect(ctx, x, y, w, h, r) {
  const rr = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + rr, y);
  ctx.arcTo(x + w, y, x + w, y + h, rr);
  ctx.arcTo(x + w, y + h, x, y + h, rr);
  ctx.arcTo(x, y + h, x, y, rr);
  ctx.arcTo(x, y, x + w, y, rr);
  ctx.closePath();
}

// Curves read better than polylines for dependencies, but only above a zoom
// where the curvature is perceptible; below it, straight segments cost less and
// look identical.
function tracePath(ctx, pts, scale) {
  ctx.moveTo(pts[0].x, pts[0].y);
  if (scale < 0.35) {
    for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i].x, pts[i].y);
    return;
  }
  for (let i = 1; i < pts.length; i++) {
    const a = pts[i - 1];
    const b = pts[i];
    const mx = (a.x + b.x) / 2;
    ctx.bezierCurveTo(mx, a.y, mx, b.y, b.x, b.y);
  }
}

// Cheap rejection on the polyline's bounding box.
function segmentVisible(pts, view) {
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
  for (const p of pts) {
    if (p.x < x0) x0 = p.x;
    if (p.x > x1) x1 = p.x;
    if (p.y < y0) y0 = p.y;
    if (p.y > y1) y1 = p.y;
  }
  return !(x0 > view.x1 || x1 < view.x0 || y0 > view.y1 || y1 < view.y0);
}
