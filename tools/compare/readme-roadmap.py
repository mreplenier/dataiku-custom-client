#!/usr/bin/env python3
"""Draws docs/roadmap-{light,dark}.svg, the README's roadmap: a flow of zones in app.css's tokens.

Run from the repository root: python3 tools/compare/readme-roadmap.py
"""

THEMES = {
    "light": dict(bg="#fafafa", panel="#ffffff", hover="#f0f1f4", edge="rgba(0,0,0,0.16)",
                  card="rgba(0,0,0,0.10)", text="#16181d", dim="#5f636b", faint="#70757e",
                  accent="#5c49c9", soft="rgba(92,73,201,0.10)", ok="#157560", dataset="#2563c9",
                  folder="#6f48c4", unknown="#6b7078", wash=0.12, chipedge=0.34,
                  dots="rgba(0,0,0,0.10)", shadow="0.08"),
    "dark": dict(bg="#0e0f11", panel="#1a1b1f", hover="#232429", edge="rgba(255,255,255,0.12)",
                 card="rgba(255,255,255,0.12)", text="#ececef", dim="#9b9fa8", faint="#71757e",
                 accent="#7262e6", soft="rgba(114,98,230,0.16)", ok="#4cc9a6", dataset="#5b9bff",
                 folder="#a48bf0", unknown="#9b9fa8", wash=0.06, chipedge=0.5,
                 dots="rgba(255,255,255,0.07)", shadow="0.35"),
}

# (status, zone colour, title, when, items)
PHASES = [
    ("Done", "unknown", "Go + WebView", "Sep → Nov 2026",
     ["Go server", "JavaScript front end", "DSS as the only source"]),
    ("Now", "accent", "Native Rust", "since Nov 2026",
     ["One binary", "Painted on the GPU", "Native window"]),
    ("Next", "dataset", "Repo + DuckDB", "proof of concept",
     ["Project as files in git", "Run locally on DuckDB", "Lineage from the code"]),
    ("Later", "folder", "Open stack", "after the PoC",
     ["dbt project as a flow", "Models linked by ref()", "Snowflake and others"]),
]

W, H = 1000, 300
CW, CH, GAP, X0 = 210, 196, 44, 14
YS = [52, 84, 52, 84]  # staggered like the flow's zones


def rgba(hex_, a):
    r, g, b = (int(hex_[i:i + 2], 16) for i in (1, 3, 5))
    return f"rgba({r},{g},{b},{a})"


def svg(t):
    o = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{W}" height="{H}" viewBox="0 0 {W} {H}" '
         f'font-family="Inter, -apple-system, BlinkMacSystemFont, \'Segoe UI\', sans-serif">',
         '<defs>',
         f'<pattern id="dots" width="16" height="16" patternUnits="userSpaceOnUse">'
         f'<circle cx="1" cy="1" r="1" fill="{t["dots"]}"/></pattern>',
         f'<filter id="sh" x="-10%" y="-10%" width="120%" height="130%">'
         f'<feDropShadow dx="0" dy="1" stdDeviation="1.5" flood-color="#000" flood-opacity="{t["shadow"]}"/>'
         f'<feDropShadow dx="0" dy="8" stdDeviation="10" flood-color="#000" flood-opacity="{float(t["shadow"]) * 0.6:.2f}"/>'
         '</filter>',
         '</defs>',
         f'<rect width="{W}" height="{H}" rx="12" fill="{t["bg"]}"/>',
         f'<rect width="{W}" height="{H}" rx="12" fill="url(#dots)"/>']

    # links first, under the zones: right middle of one to left middle of the next
    for i in range(3):
        x1, y1 = X0 + i * (CW + GAP) + CW, YS[i] + CH / 2
        x2, y2 = x1 + GAP, YS[i + 1] + CH / 2
        mx = (x1 + x2) / 2
        d = f"M{x1},{y1} C{mx},{y1} {mx},{y2} {x2},{y2}"
        if i == 0:
            o.append(f'<path d="{d}" fill="none" stroke="{t["accent"]}" stroke-width="2"/>')
        else:
            o.append(f'<path d="{d}" fill="none" stroke="{t["edge"]}" stroke-width="1.5" '
                     f'stroke-dasharray="4 4"><animate attributeName="stroke-dashoffset" '
                     f'from="8" to="0" dur="0.8s" repeatCount="indefinite"/></path>')

    for i, (status, colour, title, when, items) in enumerate(PHASES):
        x, y = X0 + i * (CW + GAP), YS[i]
        c = t[colour]
        now = status == "Now"
        # zone label above the card, as on the map
        o.append(f'<circle cx="{x + 5}" cy="{y - 13}" r="3" fill="{c}"/>')
        if now:
            o.append(f'<circle cx="{x + 5}" cy="{y - 13}" r="3" fill="none" stroke="{c}">'
                     '<animate attributeName="r" values="3;9" dur="1.6s" repeatCount="indefinite"/>'
                     '<animate attributeName="opacity" values="0.8;0" dur="1.6s" repeatCount="indefinite"/>'
                     '</circle>')
        o.append(f'<text x="{x + 14}" y="{y - 9}" font-size="12" font-weight="600" fill="{t["text"]}">{title}</text>')

        stroke = f'stroke="{t["accent"]}" stroke-width="1.5"' if now else f'stroke="{t["card"]}"'
        o.append(f'<rect x="{x}" y="{y}" width="{CW}" height="{CH}" rx="10" fill="{t["panel"]}" {stroke} filter="url(#sh)"/>')

        # status chip, then the period
        cw = 12 + len(status) * 6.6
        if status == "Done":
            chip = (f'fill="{rgba(t["ok"], t["wash"])}" stroke="{rgba(t["ok"], t["chipedge"])}"', t["ok"])
        elif now:
            chip = (f'fill="{t["accent"]}" stroke="none"', "#ffffff")
        else:
            chip = (f'fill="none" stroke="{t["edge"]}" stroke-dasharray="3 2"', t["dim"])
        o.append(f'<rect x="{x + 14}" y="{y + 14}" width="{cw:.0f}" height="20" rx="5" {chip[0]}/>')
        o.append(f'<text x="{x + 14 + cw / 2:.1f}" y="{y + 28}" text-anchor="middle" font-size="11" '
                 f'font-weight="600" fill="{chip[1]}">{status}</text>')
        o.append(f'<text x="{x + 14}" y="{y + 56}" font-size="12" fill="{t["faint"]}" '
                 f'font-family="\'JetBrains Mono\', \'SF Mono\', Consolas, monospace">{when}</text>')

        # the phase's items as the zone's nodes
        for j, item in enumerate(items):
            iy = y + 72 + j * 38
            future = status in ("Next", "Later")
            dash = ' stroke-dasharray="3 2"' if future else ""
            o.append(f'<rect x="{x + 14}" y="{iy}" width="{CW - 28}" height="28" rx="7" '
                     f'fill="{t["hover"] if not future else "none"}" stroke="{t["card"]}"{dash}/>')
            o.append(f'<circle cx="{x + 27}" cy="{iy + 14}" r="3" fill="{c}"'
                     f'{" fill-opacity=\"0.5\"" if future else ""}/>')
            o.append(f'<text x="{x + 38}" y="{iy + 18.5}" font-size="12.5" '
                     f'fill="{t["dim"] if future else t["text"]}">{item}</text>')
    o.append('</svg>')
    return "\n".join(o) + "\n"


for name, t in THEMES.items():
    with open(f"docs/roadmap-{name}.svg", "w") as f:
        f.write(svg(t))
