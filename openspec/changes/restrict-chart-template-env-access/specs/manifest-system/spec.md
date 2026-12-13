## MODIFIED Requirements

### Requirement: Chart Template Engine

The system SHALL render charts using a Go template engine with Sprig functions, custom helpers, and structured template context. Template output targets are extracted dynamically from the rendered YAML by matching keys against the target registry.

Templates use `{{ .Chart.Name }}`, `{{ .Values.port }}`, and `{{ .Deps.postgres.Host }}` syntax. The engine provides:

- Sprig text functions on the Template Function Allowlist (Sprig minus `env`, `expandenv`, and `getHostByName`)
- `include`: Include named helpers or other templates
- `nindent`: Add newline then indent each line
- `toYaml`: Convert values to YAML strings
- Helper definitions from `_helpers.tpl`
- Template caching for loaded template files

#### Scenario: Render template with values

- **WHEN** a template references `{{ .Values.image }}`
- **THEN** the engine substitutes the value from the template context's Values map

#### Scenario: Use Sprig functions

- **WHEN** a template uses `{{ .Values.name | upper }}`
- **THEN** the Sprig `upper` function is applied to the value

#### Scenario: Environment and network functions refused

- **WHEN** a chart template, `_helpers.tpl`, or inline template string calls `env`, `expandenv`, or `getHostByName`
- **THEN** parsing fails with an undefined-function error naming the function
- **AND** nothing is rendered from that template

#### Scenario: Include helper definitions

- **WHEN** a template calls `{{ include "helperName" . }}`
- **THEN** the engine looks up the named helper from `_helpers.tpl` and renders it with the provided context

#### Scenario: Dependency info in template context

- **WHEN** a chart has dependencies declared
- **THEN** the template context provides `.Deps.{name}.Host`, `.Deps.{name}.Port`, and `.Deps.{name}.Name` for each dependency

#### Scenario: Missing template returns error

- **WHEN** a template name does not correspond to a file in the templates directory
- **THEN** the engine returns a "template not found" error

#### Scenario: Dynamic target extraction from rendered output

- **WHEN** a template renders YAML with top-level keys matching registered target names
- **THEN** the engine extracts each matching key into the corresponding target in the `RenderOutput`
- **AND** metadata keys (`apiVersion`, `kind`, `includes`) are stripped before extraction
- **AND** top-level keys that are neither metadata nor registered target names are silently ignored
