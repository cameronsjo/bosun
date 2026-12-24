# Change: Bound chart template include recursion

## Why

`text/template` limits `{{ template }}` recursion per execution, and every
`include` starts a new execution on the same goroutine stack. Template recursion
interleaved with `include` therefore overflowed the stack, a fatal error Go
cannot recover from (cameronsjo/bosun#839). The Include Function requirement
states no recursion limit, including the 64-level one that already ships.

## What Changes

- New requirement Include Recursion Limits. It records the existing 64-level
  nesting limit and adds a call-stack limit of 20000 frames, checked at each
  `include`.
- An `include` reached through more than about 3300 levels of `{{ template }}`
  recursion now returns an error. It used to render when the total stack stayed
  small enough.

## Not changed

- What a single template execution may use. `{{ template }}` recursion without
  `include` keeps the limit `text/template` sets.

## Impact

- Affected specs: chart-templating (new requirement Include Recursion Limits)
- Affected code: `internal/manifest/template.go` (`includeFunc`)
