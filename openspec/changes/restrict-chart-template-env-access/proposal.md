# Change: Remove environment and network access from chart templates

## Why

`restrict-template-env-access` (cameronsjo/bosun#790) gave reconcile templates
and `bosun render` an explicit Sprig allowlist without `env`, `expandenv`, and
`getHostByName`, and left chart templates (`bosun provision`) on the full Sprig
map. Chart templates also come from the repository, so they can still copy
process environment values, such as tokens and the age key, into rendered
compose and config output, and make DNS lookups while rendering (CAM-1304).

## What Changes

- **BREAKING** Chart templates, `_helpers.tpl`, and inline chart template
  strings SHALL use the same Template Function Allowlist as reconcile. A
  chart template that calls `env`, `expandenv`, or `getHostByName` fails to
  parse. No chart or fixture in this repository calls them.
- The chart engine keeps its own `include`, `nindent`, and `toYaml`.
- The allowlist itself is unchanged, and so is the reconcile path.

## Impact

- Affected specs: chart-templating (Go Template Engine), manifest-system
  (Chart Template Engine)
- Affected code: `internal/manifest/template.go` (function map built from
  `reconcile.SafeSprigFuncMap()`)
- Consumers of the shared allowlist (`reconcile.SafeSprigFuncMap()`):
  - Behavior changes: `internal/manifest/template.go` (`TemplateEngine`,
    used for `_helpers.tpl`, chart template files and inline strings), and
    through it `internal/manifest/chart.go` (`ChartLoader`) and its callers
    in `internal/cmd/provision.go` (`bosun provision` and the other
    `NewChartLoader` call sites there)
  - Unchanged, already on the allowlist: `internal/reconcile/template.go`
    (reconcile templates) and `internal/cmd/render.go` (`bosun render`)
  - Unchanged: `internal/reconcile/template_funcs.go`, which defines the
    allowlist
- Affected docs: `docs/helm-alignment.md`, `docs/security.md`, the onboard
  skill's `manifests.md`
