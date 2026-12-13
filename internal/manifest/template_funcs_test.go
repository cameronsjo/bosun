package manifest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTemplateEngine_TemplateFunctionAllowlist verifies chart templates are
// offered the same Template Function Allowlist as reconcile and bosun render:
// env, expandenv, and getHostByName fail to parse on every chart entry point
// (helpers, template files, inline strings), and the secret never reaches
// the output.
func TestTemplateEngine_TemplateFunctionAllowlist(t *testing.T) {
	t.Setenv("BOSUN_TEST_SECRET", "s3cr3t")

	tests := []struct {
		function string
		content  string
	}{
		{function: "env", content: `{{ env "BOSUN_TEST_SECRET" }}`},
		{function: "expandenv", content: `{{ expandenv "$BOSUN_TEST_SECRET" }}`},
		{function: "getHostByName", content: `{{ getHostByName "localhost" }}`},
	}

	for _, tt := range tests {
		notDefined := `function "` + tt.function + `" not defined`

		t.Run(tt.function+"/helpers", func(t *testing.T) {
			templatesDir := t.TempDir()
			require.NoError(t, os.WriteFile(
				filepath.Join(templatesDir, "_helpers.tpl"),
				[]byte(`{{- define "denied" -}}`+tt.content+`{{- end -}}`),
				0600,
			))

			_, err := NewTemplateEngine(templatesDir)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "parse helpers")
			assert.Contains(t, err.Error(), notDefined)
		})

		t.Run(tt.function+"/template file", func(t *testing.T) {
			templatesDir := t.TempDir()
			require.NoError(t, os.WriteFile(
				filepath.Join(templatesDir, "denied.yaml"),
				[]byte("compose:\n  value: \""+tt.content+"\"\n"),
				0600,
			))
			engine, err := NewTemplateEngine(templatesDir)
			require.NoError(t, err)

			output, err := engine.RenderTemplate("denied.yaml", &TemplateContext{})

			require.Error(t, err)
			assert.Nil(t, output)
			assert.Contains(t, err.Error(), notDefined)
		})

		t.Run(tt.function+"/inline", func(t *testing.T) {
			for name, dir := range map[string]string{
				"with helpers":    filepath.Join("testdata", "charts", "templates"),
				"without helpers": t.TempDir(),
			} {
				t.Run(name, func(t *testing.T) {
					engine, err := NewTemplateEngine(dir)
					require.NoError(t, err)

					out, err := engine.RenderTemplateString(tt.content, &TemplateContext{})

					require.Error(t, err)
					assert.NotContains(t, out, "s3cr3t")
					assert.Contains(t, err.Error(), "parse inline template")
					assert.Contains(t, err.Error(), notDefined)
				})
			}
		})
	}
}

// TestTemplateEngine_AllowlistedFunctionsStillRender verifies the allowlist
// keeps ordinary Sprig functions and the chart engine's own functions.
func TestTemplateEngine_AllowlistedFunctionsStillRender(t *testing.T) {
	engine, err := NewTemplateEngine(t.TempDir())
	require.NoError(t, err)

	tests := []struct {
		name     string
		template string
		want     string
	}{
		{name: "sprig upper", template: `{{ .Values.name | upper }}`, want: "WEB"},
		{name: "sprig default", template: `{{ .Values.missing | default "fallback" }}`, want: "fallback"},
		{name: "sprig b64enc", template: `{{ "bosun" | b64enc }}`, want: "Ym9zdW4="},
		{name: "chart nindent", template: `{{ "a: 1" | nindent 2 }}`, want: "\n  a: 1"},
		{name: "chart toYaml", template: `{{ toYaml .Values.labels }}`, want: "tier: web"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := &TemplateContext{Values: map[string]any{
				"name":    "web",
				"missing": "",
				"labels":  map[string]any{"tier": "web"},
			}}

			out, err := engine.RenderTemplateString(tt.template, ctx)

			require.NoError(t, err)
			assert.Equal(t, tt.want, out)
		})
	}
}
