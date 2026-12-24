## ADDED Requirements

### Requirement: Include Recursion Limits

The `include` function MUST return a "template include depth exceeded maximum" error, and MUST NOT let the process crash, when either limit is exceeded:

- More than 64 `include` calls are nested
- `include` is called from a call stack deeper than 20000 frames

#### Scenario: Template includes itself

- **WHEN** a template includes itself, directly or through other templates
- **THEN** rendering fails with the depth error once nesting passes 64 levels

#### Scenario: Template recursion interleaved with include

- **WHEN** a helper recurses 50000 levels through `{{ template }}` before each `include` of itself
- **THEN** rendering fails with the depth error instead of overflowing the stack

#### Scenario: Ordinary template recursion between includes

- **WHEN** 64 nested includes each run 20 levels of `{{ template }}` recursion
- **THEN** the template renders
