# headroom-dashboard

A dense, colourful terminal dashboard for the [Headroom](https://github.com/) LLM
proxy. It polls the proxy's control endpoints and renders live token savings,
cost, request throughput, latency, compression, prefix-cache and health in a
single tview TUI — in the spirit of `asitop`, `htop`, and `gtop`.

```
 ◣ headroom-dashboard   status HEALTHY  v0.25.0  up 52m48s
 endpoint http://127.0.0.1:8787  mode token  model claude-sonnet-4 5  active 1
┌ TOKEN SAVINGS ──────────────┬ COST SAVINGS ───────────────┐
│ saved 1.24M tokens          │ saved $11.66 (of $24.00)    │
│ ████████████████████░░░░░  │ ████████████████░░░░░░░░░  │
│ all-layers 51.2%            │                             │
│                             │ with    $12.34              │
│ proxy   ████████████ 845k   │ without $24.00              │
│ cli flt ███████ 412k        │                             │
│ rtk     ███ 180k            │ compression $9.66           │
│ lean-ctx █ 45k              │ cache       $2.00           │
└─────────────────────────────┴─────────────────────────────┘
 q quit  r refresh  </> interval  e endpoint  ?help
```

![headroom-dashboard](dashboard.png)

## Why

Headroom exposes a lot of state across several JSON endpoints. This dashboard
collapses it into one screen so you can see, at a glance:

- **Mode & savings** — current crush mode (`token`/`byte`), all-layers token
  savings %, layered breakdown (proxy compression, CLI filtering, RTK,
  lean-ctx), and per-session/lifetime totals.
- **Cost** — USD saved vs. list price, split by compression and cache.
- **Request throughput** — totals, cached, failed, rate-limited; bar charts by
  provider, model and stack.
- **Latency** — end-to-end, TTFB, and proxy overhead min/avg/max with a rolling
  sparkline.
- **Compression** — avg/best crush %, the CCR (compressed-context cache), and
  the active context tool (RTK/lean-ctx) and MCP compressor.
- **Prefix cache** — provider cache hit rate, 5m/1h write mix, net $ savings,
  bust counts, and prefix-freeze benefit.
- **Health/runtime** — every readiness check, compressor queue depth, resolved
  concurrency, websocket sessions, and the active config flags.
- **History** — lifetime and session totals plus a savings sparkline.

## Requirements

- Go 1.23+ (uses generics; the project is developed on Go 1.26).
- A running Headroom proxy reachable over HTTP. The default is the local proxy
  at `http://127.0.0.1:8787`.

## Build

```sh
go build -o headroom-dashboard .
```

A version string can be injected at build time:

```sh
go build -ldflags "-X main.appVersion=$(git describe --tags 2>/dev/null || echo dev)" \
         -o headroom-dashboard .
```

## Install

```sh
go install github.com/squoyster/headroom-dashboard@latest
```

Or copy the built binary onto your `PATH`:

```sh
install -m 0755 headroom-dashboard /usr/local/bin/
```

## Usage

```sh
headroom-dashboard                              # default: 127.0.0.1:8787, 1s poll
headroom-dashboard -endpoint http://host:8787  # remote proxy
headroom-dashboard -interval 2s                 # slower poll
headroom-dashboard -version                     # print version and exit
```

### Flags

| Flag        | Default                 | Description                                            |
| ----------- | ----------------------- | ----------------------------------------------------- |
| `-endpoint` | `http://127.0.0.1:8787` | Headroom proxy base URL                               |
| `-interval` | `1s`                    | Poll cadence (any Go `time.Duration`, e.g. `500ms`)   |
| `-timeout`  | `3s`                    | Per-request HTTP timeout                              |
| `-version`  | `false`                 | Print version and exit                                |

### Keybindings (TUI)

| Key          | Action                                   |
| ------------ | ---------------------------------------- |
| `q`, `Ctrl+C`| Quit                                     |
| `r`          | Force an immediate refresh               |
| `<` / `>`    | Decrease / increase poll interval        |
| `e`          | Edit endpoint (Enter applies, Esc cancels) |
| `?`, `h`     | Toggle the help overlay                  |
| `Tab`        | Cycle focus between panels               |
| `↑/↓`, `PgUp/PgDn` | Scroll the focused panel           |
| `Esc`        | Close overlay (help / endpoint prompt)   |

Mouse is enabled: click to focus a panel, scroll to pan.

## Endpoints consumed

The dashboard polls these JSON endpoints concurrently on each tick:

| Endpoint         | Used for                                                    |
| ---------------- | ---------------------------------------------------------- |
| `GET /stats`     | Savings, tokens, requests, latency, compression, cache, MCP |
| `GET /health`    | Readiness checks, version, uptime, runtime, config         |
| `GET /stats-history` | Lifetime/session totals, recent savings sparkline      |

`/livez` and `/readyz` are subsets of `/health` and are not polled separately.
`/metrics` exposes the same data in Prometheus text format — useful for
Grafana, not the TUI — so the dashboard reads the richer JSON endpoints
instead. Missing endpoints degrade gracefully: panels show `awaiting …` and the
header turns red with the last error count in the footer.

## Panels

```
┌─ header: status · version · uptime · endpoint · mode · model · active ─┐
│ TOKEN SAVINGS       │ COST SAVINGS                                        │
│ TOKEN FLOW          │ REQUESTS (by provider / model / stack)              │
│ LATENCY (e2e/ttfb)  │ COMPRESSION (avg/best crush, CCR, context tool)     │
│ PREFIX CACHE        │ HEALTH / RUNTIME (checks, compressor, config)       │
│ HISTORY             │ RECENT REQUESTS (table)                             │
└─ footer: endpoint · interval · last poll · error count · keys ──────────┘
```

The layout is two proportional columns of stacked panels; it scales from an
80-column terminal up to wide windows. Bars use Unicode eighths (`▏▎▍▌▋▊▉█`)
for sub-character resolution and shade empty space (`░`) for visibility.
Sparklines use `▁▂▃▄▅▆▇█`.

Colour code: **green** = good/high savings, **yellow** = moderate, **red** =
low or error. Health checks render as `●`/`○` markers.

## Troubleshooting

- **Header shows `UNREACHABLE`**: confirm the proxy is up and the endpoint URL
  is correct. The dashboard only needs the proxy reachable from your machine;
  no API key is required for the control endpoints.
- **Panels show `awaiting …`**: the endpoint is reachable but a specific JSON
  endpoint returned non-200 or failed to decode. Check the error count in the
  footer.
- **Garbled box characters**: ensure your terminal has a Unicode font and
  `LANG`/`LC_ALL` set to a UTF-8 locale (`en_US.UTF-8`).
- **Blank screen / no colour**: run in any modern terminal (Terminal.app,
  iTerm2, Alacritty, Kitty, Windows Terminal). The TUI falls back to the
  16-colour palette.

## Licence

Apache License 2.0. See [LICENSE](LICENSE).
