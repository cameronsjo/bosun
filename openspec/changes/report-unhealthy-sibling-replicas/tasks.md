# Tasks

- [x] 1. Tests for Drift Replica Health, committed ahead of the fix so CI shows them failing.
- [x] 2. `CompareDrift` reports one `unhealthy` item per service covering every failing replica; `EnrichUnhealthyItems` adds each one's health detail.
- [x] 3. Docs: `docs/gitops.md`, `docs/commands.md`, and both onboard skill resources.
- [x] 4. Self-heal ignores a service whose failing replicas are all tripped by the restart breaker.
