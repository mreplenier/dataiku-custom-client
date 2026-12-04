<div align="center">

# dku

**A fast, native desktop client for the Dataiku DSS Flow.**

Read, search, edit, build and compare your Dataiku projects in a real window —
one binary, no browser, no runtime.

![Rust](https://img.shields.io/badge/Rust-2024-dea584?logo=rust&logoColor=white)
![egui + wgpu](https://img.shields.io/badge/UI-egui%20%2B%20wgpu-5b4fdb)
![Platforms](https://img.shields.io/badge/macOS%20%C2%B7%20Windows%20%C2%B7%20Linux-native-2f855a)

![The SINISTRES demo project: the map zoomed into until its zones open, a dataset's lineage lit in waves, then isolated](docs/flow.gif)

</div>

---

## Why

Dataiku DSS is a great platform, but its web UI struggles on large flows, and
the everyday questions — *where does this column come from? who changed this
recipe? what will this build rebuild? is prod the same as dev?* — take many
clicks across many pages.

`dku` answers them from a single window that stays smooth on projects with
thousands of objects:

- **Fluid at scale.** The flow layout is computed in Rust and painted straight
  to the GPU, with level-of-detail as you zoom out.
- **Reads *and* writes.** Edit recipes, create datasets and recipes, move
  objects between zones, change storage, run builds and scenarios.
- **Never guesses.** When DSS returns incomplete data, `dku` says where the
  reading stopped instead of showing an empty space you would take for
  "nothing there".
- **Lossless writes.** Every save is a round trip: fields `dku` does not know
  about are kept exactly as DSS sent them.

## Highlights

| | |
|---|---|
| 🗺️ **Zoned flow** | Zones as boxes grouped in colour lanes, continuous zoom from single cards to a whole-project map, animated camera and re-layout. |
| 🔗 **Lineage** | Select anything to light its upstream and downstream in hop-by-hop waves; **isolate** that path as a flow of its own. |
| 🧬 **Column lineage** | Column-to-column tracing read from the recipes' SQL, aggregates and computed columns marked. Where SQL can't tell, links are marked as inferred — never silently invented. |
| ⌘ **Command palette** | `Ctrl`+`K` fuzzy-searches datasets, recipes, columns, projects, scenarios, commands — and the SQL/Python **code of every recipe on the instance**. |
| ✍️ **SQL editor** | Custom widget: multi-cursor, scope-aware completion (aliases, CTEs, project variables), live linter, formatter, find/replace with regex, conflict-safe saves. |
| ❄️ **Snowflake direct** | Preview data, profile columns, count, run recipes and a SQL console straight against Snowflake with your own token. |
| 🔍 **Compare** | Diff a recipe or a whole project against another instance (dev ↔ prod), with syntax-highlighted, line-numbered diffs. |
| 🕒 **History** | Who changed what over 24 h / 7 d / 30 d, build durations on the flow, and a badge when colleagues modify the project you are looking at. |

### Column lineage

`Shift`+`L` on a dataset: each card of its lineage grows into its table, then
the links arrive one layer at a time. Hover a column to light its trail and
read where it comes from — copied, computed, or aggregated, with the SQL.

![The column lineage of contrats_enrichis: a copied column, then an aggregate, hovered](docs/columns.gif)

### Command palette

`Ctrl`+`K` finds any object and flies the camera to it; `$` searches the code
of every recipe on the instance.

![The command palette: a dataset found and flown to, then COUNT(DISTINCT searched in the code](docs/palette.gif)

### Light and dark

![The theme switched to dark and back, the wipe spreading from its button](docs/theme.gif)

## Getting started

### Install

Build it with a recent stable Rust toolchain — no Node, no bundler, no web runtime:

```sh
cargo build --release        # target/release/dku
./build.sh                   # macOS, Windows, Linux (x86_64 + arm64) into dist/
```

On macOS `build.sh` also produces a signed, double-clickable `.app`
([`packaging/macos-signing.md`](packaging/macos-signing.md)); on Linux the
tarball ships `install-linux.sh`, which installs the binary, icon and launcher
entry under `~/.local`.

### First launch

```sh
dku                      # open the window
dku native SINISTRES     # open straight on a project (or PROJECT/object)
```

The first launch opens **Settings**: add your DSS instances (short name, base
URL, `design` or `automation` role) and one **API key per instance** —
preferably a personal one, so it inherits your rights and your name in DSS
logs. Keys are stored outside `config.json` (encrypted with DPAPI on Windows),
and `Test` checks them in place. A two-minute **guided tour** then walks you
through the flow, lineage, columns, code and palette on one of your projects.

### Command line

| Command | |
|---|---|
| `dku instances` | Configured instances and the state of their keys |
| `dku projects` | Projects visible with the current key |
| `dku check` | Check API access and rights |
| `dku serve` | Local HTTP server only (used for testing) |

Environment variables override everything: `DKU_<INSTANCE>_API_KEY`,
`DKU_GITLAB_TOKEN`, `DKU_CONFIG_DIR`. The interface is in English, or in French when the settings
say so.

## Under the hood

`dku` started as a Go server + JavaScript front-end in a WebView. It is being
**rewritten as a fully native Rust application** — for tighter control over
memory and rendering, and to drop the web stack entirely.

```
src/
├── dss/      DSS API client and pure logic: flow, SQL tokenizer, linter,
│             formatter, column tracing, diffs, completion…
├── layout/   flow layout: layered graph, zones, colour lanes, column tables
├── app/      native UI (egui on wgpu): canvas, panels, code editor, motion
└── ui/       local HTTP server, kept as the reference for the port
```

A few engineering choices worth a look:

- **Toolkit chosen by measurement.** egui and iced were prototyped on the same
  real flow and on synthetic flows of up to 9,344 nodes. egui won on frame
  rate, peak memory (105 MB vs 139 MB) and binary size (18.6 MB vs 26.2 MB), and
  on code that reads without knowing the framework.
- **In-process, no serialisation.** The UI calls the DSS client and the layout
  engine directly on tokio tasks; there is no HTTP or JSON between computing
  and painting.
- **A code editor painted from scratch** on egui's `Painter`, because no
  existing Rust text widget supports multiple cursors.
- **GPU effects.** Frosted-glass surfaces and morph blurs are two-pass Gaussian
  blurs in wgpu, cached between frames when what they cover hasn't changed.
- **Frame pacing.** A one-line patch to `egui-wgpu` ([`vendor/`](vendor/README.md))
  stopped Wayland from dropping 5–10 % of frames: 35–50 fps → 57–60 fps on
  the same scenario.

### How the port is verified

A rewrite is only useful if nothing regresses. Three safety nets:

1. **Golden files** recorded from the Go implementation for the pure logic
   (`testdata/golden`).
2. **JSON diffing** of the Go and Rust servers on the same synthetic DSS:
   1,900+ reads and 55 replayed writes, identical outputs.
3. **Pixel comparison** of every native screen against the web page it
   replaces, at rest and frame by frame through animations, with a fixed clock
   ([`tools/compare`](tools/compare/README.md)). Remaining differences are
   written down, never hidden.

## Roadmap

`dku` began as a better window onto Dataiku. Where it is heading: a data
workbench that no longer needs Dataiku at all — the flow, the lineage and the
editor on top of **your own warehouse and your own git repository**.

```
  ●───────────────●───────────────○───────────────○
  Go + WebView    Native Rust     Open back ends  Beyond DSS
  Sep 2026        now             next            later
```

**✅ Where it comes from — Go + web** · *Sep → Nov 2026*\
A Go server and a JavaScript front end in a WebView, with DSS as the only
source. Frozen at the local `go` tag, and still the oracle the port is checked
against.

**🔵 Where it is — fully native Rust** · *since Nov 2026*\
One binary, painted on the GPU, the native window by default. Left: a few
screens (recipe history, renaming), the Windows packaging, the Go tests still
to port.

**○ Next — DSS becomes one back end among others**
- **Data**: read and run against a warehouse directly — DuckDB locally,
  Snowflake, and others.
- **Code, scheduling and settings in git**: recipes, scenarios and project
  settings as plain files in a repository, versioned and reviewed like code.

**○ Later — beyond Dataiku**
- **dbt**: open a dbt project as a flow — models as recipes, `ref()` as links,
  column lineage from the compiled SQL.
- Dataiku optional: the same window, whatever runs underneath.

Progress, decisions and known gaps are tracked in
[`PLAN-MIGRATION.md`](PLAN-MIGRATION.md).

## License

© 2026 Mathieu Eplenier. All rights reserved — see [LICENSE](LICENSE).
Not affiliated with Dataiku. Screenshots show a synthetic demo instance.
