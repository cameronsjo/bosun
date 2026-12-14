## MODIFIED Requirements

### Requirement: Go Template Engine

The system SHALL render templates using Go's `text/template` package with Sprig function extensions, limited to the Template Function Allowlist that reconcile templates use: Sprig text functions minus `env`, `expandenv`, and `getHostByName`.

The `TemplateEngine` MUST:

- Load and cache templates from the templates directory
- Support `.yaml` and `.yml` file extensions for templates
- Load `_helpers.tpl` as a helper source regardless of the .yaml/.yml rule (it is always loaded when present)
- Include only the allowlisted Sprig text functions; a template that calls a function outside the allowlist SHALL fail to parse
- Provide custom bosun functions: `include`, `nindent`, `toYaml`

#### Scenario: Basic value interpolation

- **WHEN** a template contains `{{ .Values.image }}`
- **THEN** the engine substitutes the value from the template context's Values map

#### Scenario: Sprig function usage

- **WHEN** a template uses `{{ .Values.name | upper }}`
- **THEN** the Sprig `upper` function is applied to the value

#### Scenario: Environment and network functions refused

- **WHEN** a chart template, `_helpers.tpl`, or inline template string calls `env`, `expandenv`, or `getHostByName`
- **THEN** parsing fails with an undefined-function error naming the function
- **AND** nothing is rendered from that template

#### Scenario: Invalid template syntax

- **WHEN** a template contains invalid Go template syntax
- **THEN** the system returns a descriptive parse error

#### Scenario: Template caching

- **WHEN** the same template is loaded multiple times
- **THEN** the engine returns the cached parsed template instead of re-reading and re-parsing the file
