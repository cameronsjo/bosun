package workflowcontract

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requirementHeader tolerates spacing and case variants of the header, so a
// sloppily written one is still compared instead of skipped.
var requirementHeader = regexp.MustCompile(`(?i)^###\s*Requirement:(.+)$`)

// modifiedRequirement is one requirement block under "## MODIFIED Requirements"
// in an unarchived change's delta spec.
type modifiedRequirement struct {
	change string
	text   string
}

// parseModifiedRequirements returns the MODIFIED requirement blocks of a delta
// spec, keyed by requirement name. A block runs to the next requirement or
// section header; headers inside fenced code are text.
func parseModifiedRequirements(delta string) map[string]string {
	blocks := map[string]string{}
	var name string
	var inModified, inFence bool
	for line := range strings.Lines(delta) {
		line = strings.TrimRight(line, " \t\r\n")
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
		} else if !inFence {
			if section, ok := strings.CutPrefix(line, "## "); ok {
				inModified = strings.EqualFold(strings.TrimSpace(section), "MODIFIED Requirements")
				name = ""
				continue
			}
			if header := requirementHeader.FindStringSubmatch(line); header != nil {
				name = strings.TrimSpace(header[1])
				continue
			}
		}
		if inModified && name != "" {
			blocks[name] += line + "\n"
		}
	}
	for name, text := range blocks {
		blocks[name] = strings.TrimSpace(text)
	}
	return blocks
}

// conflictingModifiedRequirements reports every requirement that two or more
// unarchived changes under changesDir MODIFY with different text. Archiving a
// change replaces the whole requirement block, so whichever of them archives
// last silently reverts the others.
func conflictingModifiedRequirements(changesDir string) ([]string, error) {
	entries, err := os.ReadDir(changesDir)
	if err != nil {
		return nil, err
	}
	byRequirement := map[string][]modifiedRequirement{}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "archive" {
			continue
		}
		specs, err := filepath.Glob(filepath.Join(changesDir, entry.Name(), "specs", "*", "spec.md"))
		if err != nil {
			return nil, err
		}
		for _, spec := range specs {
			delta, err := os.ReadFile(spec)
			if err != nil {
				return nil, err
			}
			capability := filepath.Base(filepath.Dir(spec))
			for name, text := range parseModifiedRequirements(string(delta)) {
				key := capability + ": " + name
				byRequirement[key] = append(byRequirement[key], modifiedRequirement{entry.Name(), text})
			}
		}
	}

	var conflicts []string
	for key, blocks := range byRequirement {
		var changes []string
		differ := false
		for _, block := range blocks {
			changes = append(changes, block.change)
			differ = differ || block.text != blocks[0].text
		}
		if differ {
			conflicts = append(conflicts, fmt.Sprintf("%s (%s)", key, strings.Join(changes, ", ")))
		}
	}
	sort.Strings(conflicts)
	return conflicts, nil
}

func TestUnarchivedChangesAgreeOnModifiedRequirements(t *testing.T) {
	conflicts, err := conflictingModifiedRequirements(filepath.Join("..", "..", "openspec", "changes"))
	require.NoError(t, err)
	assert.Empty(t, conflicts,
		"these unarchived changes MODIFY the same requirement with different text, so the last one archived reverts the others; "+
			"give every listed change the same union text (openspec/AGENTS.md, Change Conflicts)")
}

func TestConflictingModifiedRequirements(t *testing.T) {
	const header = "## MODIFIED Requirements\n\n### Requirement: Backup\n\n"
	tests := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name: "different text conflicts",
			files: map[string]string{
				"a/specs/reconcile/spec.md": header + "One.\n",
				"b/specs/reconcile/spec.md": header + "Two.\n",
			},
			want: []string{"reconcile: Backup (a, b)"},
		},
		{
			name: "a third change that differs from two equal ones conflicts",
			files: map[string]string{
				"a/specs/reconcile/spec.md": header + "One.\n",
				"b/specs/reconcile/spec.md": header + "One.\n",
				"c/specs/reconcile/spec.md": header + "Two.\n",
			},
			want: []string{"reconcile: Backup (a, b, c)"},
		},
		{
			name: "difference after a fenced header conflicts",
			files: map[string]string{
				"a/specs/reconcile/spec.md": header + "```yaml\n## x\n```\n\nOne.\n",
				"b/specs/reconcile/spec.md": header + "```yaml\n## x\n```\n\nTwo.\n",
			},
			want: []string{"reconcile: Backup (a, b)"},
		},
		{
			name: "header spacing and case variants still conflict",
			files: map[string]string{
				"a/specs/reconcile/spec.md": header + "One.\n",
				"b/specs/reconcile/spec.md": "## Modified Requirements\n\n###  requirement:  Backup\n\nTwo.\n",
			},
			want: []string{"reconcile: Backup (a, b)"},
		},
		{
			name: "same text with a different following section agrees",
			files: map[string]string{
				"a/specs/reconcile/spec.md": header + "One.\n",
				"b/specs/reconcile/spec.md": header + "One.  \n\n## ADDED Requirements\n\n### Requirement: New\n\nText.\n",
			},
		},
		{
			name: "same name in another capability is unrelated",
			files: map[string]string{
				"a/specs/reconcile/spec.md": header + "One.\n",
				"b/specs/alerting/spec.md":  header + "Two.\n",
			},
		},
		{
			name: "archived changes are ignored",
			files: map[string]string{
				"a/specs/reconcile/spec.md":                    header + "One.\n",
				"archive/2026-01-01-b/specs/reconcile/spec.md": header + "Two.\n",
				"archive/specs/reconcile/spec.md":              header + "Three.\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				path := filepath.Join(dir, filepath.FromSlash(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
			}
			conflicts, err := conflictingModifiedRequirements(dir)
			require.NoError(t, err)
			assert.Equal(t, tt.want, conflicts)
		})
	}
}
