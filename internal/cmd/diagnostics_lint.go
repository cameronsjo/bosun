// Package cmd provides the CLI commands for bosun.
package cmd

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/manifest"
	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/cameronsjo/bosun/internal/ui"
)

// lintComposeFile holds the service keys the dependency checks read. Compose
// allows each of them as a map or a list, so they stay untyped.
type lintComposeFile struct {
	Services map[string]struct {
		DependsOn any `yaml:"depends_on"`
		Labels    any `yaml:"labels"`
		Networks  any `yaml:"networks"`
	} `yaml:"services"`
}

// lintRepoPaths switches lint from manifests to the repository's tracked paths.
var lintRepoPaths bool

// lintCmd validates manifests before deploy.
var lintCmd = &cobra.Command{
	Use:     "lint [target]",
	Aliases: []string{"inspect"},
	Short:   "Validate all manifests before deploy",
	Long: `Validate provisions, services, dependencies, and port conflicts.

[target] names one service or stack manifest, such as media for
stacks/media.yml. Only that manifest is validated, and only the dependency and
port findings that involve it are reported. A service covers every
container its manifest renders. An unknown name is an error.

With --repo-paths, check instead that bosun can check out every path tracked in
a git repository. [target] is then a directory in that repository (default: the
current directory), and no bosun project is needed. go-git refuses some names
that command-line git accepts, such as aux.mjs, and one of them fails every sync.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runLint,
}

func runLint(cmd *cobra.Command, args []string) error {
	if lintRepoPaths {
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}
		return lintTrackedPaths(dir)
	}

	_, _ = ui.Blue.Println("Linting manifests...")
	fmt.Println()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	if _, err := os.Stat(cfg.ManifestDir); os.IsNotExist(err) {
		return fmt.Errorf("manifest directory not found: %s", cfg.ManifestDir)
	}

	target := ""
	if len(args) > 0 {
		target = strings.TrimSuffix(args[0], ".yml")
	}
	serviceFiles := lintManifestFiles(cfg.ServicesDir(), target)
	stackFiles := lintManifestFiles(cfg.StacksDir(), target)
	if target != "" && len(serviceFiles)+len(stackFiles) == 0 {
		return fmt.Errorf("no service or stack manifest named %q in %s", target, cfg.ManifestDir)
	}

	scope := newLintScope(cfg, target, serviceFiles)

	errors := 0

	// Check provisions exist
	provisionsDir := cfg.ProvisionsDir()
	if _, err := os.Stat(provisionsDir); os.IsNotExist(err) {
		ui.Error("Provisions directory not found")
		errors++
	} else {
		count, listErr := countProvisions(provisionsDir)
		if listErr != nil {
			ui.Error("Cannot list provisions: %v", listErr)
			errors++
		} else {
			_, _ = ui.Green.Printf("* Found %d provisions\n", count)
		}
	}

	// Validate services
	if _, err := os.Stat(cfg.ServicesDir()); err == nil && (target == "" || len(serviceFiles) > 0) {
		fmt.Println()
		fmt.Println("Validating services:")
		for _, serviceFile := range serviceFiles {
			name := filepath.Base(serviceFile)
			if validateServiceFile(serviceFile) {
				_, _ = ui.Green.Printf("  * %s\n", name)
			} else {
				_, _ = ui.Red.Printf("  x %s\n", name)
				errors++
			}
		}
	}

	// Validate stacks
	if _, err := os.Stat(cfg.StacksDir()); err == nil && (target == "" || len(stackFiles) > 0) {
		fmt.Println()
		fmt.Println("Validating stacks:")
		for _, stackFile := range stackFiles {
			name := filepath.Base(stackFile)
			if validateStackFile(stackFile) {
				_, _ = ui.Green.Printf("  * %s\n", name)
			} else {
				_, _ = ui.Red.Printf("  x %s\n", name)
				errors++
			}
		}
	}

	// Check dependencies
	fmt.Println()
	fmt.Println("Validating dependencies:")
	depWarnings := checkDependencies(cfg, scope)
	if depWarnings == 0 {
		_, _ = ui.Green.Println("  * All dependencies look correct")
	}

	// Check port conflicts
	fmt.Println()
	fmt.Println("Checking for port conflicts:")
	portConflicts := checkPortConflicts(cfg, scope)
	if portConflicts == 0 {
		_, _ = ui.Green.Println("  * No port conflicts detected")
	} else {
		errors += portConflicts
	}

	// Check for dependency cycles
	fmt.Println()
	fmt.Println("Checking for dependency cycles:")
	cycles := checkDependencyCycles(cfg, scope)
	if len(cycles) == 0 {
		_, _ = ui.Green.Println("  * No dependency cycles detected")
	} else {
		for _, cycle := range cycles {
			_, _ = ui.Red.Printf("  x Cycle detected: %s\n", cycle)
		}
		errors += len(cycles)
	}

	// Summary
	fmt.Println()
	if errors > 0 {
		_, _ = ui.Red.Printf("Found %d error(s). Fix before deploying.\n", errors)
		return fmt.Errorf("%d lint error(s) found", errors)
	}

	if scope.renderFailed && target == "" {
		// Not an error: the service may need values from an overlay that only
		// provision receives.
		_, _ = ui.Yellow.Printf("! No errors found, but %s could not be rendered, so it is not confirmed valid.\n", target)
		return nil
	}
	if target != "" {
		_, _ = ui.Green.Printf("* %s is valid!\n", target)
		return nil
	}
	_, _ = ui.Green.Println("* All manifests valid!")
	return nil
}

// lintManifestFiles lists the manifests in dir, or only the one named target.
func lintManifestFiles(dir, target string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*.yml"))
	if target == "" {
		return files
	}
	return slices.DeleteFunc(files, func(file string) bool {
		return filepath.Base(file) != target+".yml"
	})
}

// lintScope selects the findings a lint run reports. The zero value covers
// everything.
type lintScope struct {
	target string
	// serviceNames are the compose services the target's manifest renders.
	serviceNames []string
	// renderFailed records that the target could not be rendered, so a clean run
	// does not prove it valid.
	renderFailed bool
}

// newLintScope builds the scope for target. A service manifest is rendered to
// learn its compose service names, because sidecars, compose overrides and raw
// manifests can add names unrelated to the manifest's own. If it cannot be
// rendered the scope covers everything: an extra finding is better than calling
// a manifest valid while hiding one.
func newLintScope(cfg *config.Config, target string, serviceFiles []string) lintScope {
	scope := lintScope{target: target}
	for _, file := range serviceFiles {
		if target == "" {
			break
		}
		names, err := renderedServiceNames(cfg, file)
		if err != nil {
			ui.Warning("Cannot render %s, so findings for all services are reported: %v", filepath.Base(file), err)
			return lintScope{renderFailed: true}
		}
		scope.serviceNames = append(scope.serviceNames, names...)
	}
	return scope
}

// renderedServiceNames returns the compose services a service manifest renders.
func renderedServiceNames(cfg *config.Config, file string) ([]string, error) {
	service, err := manifest.LoadServiceManifest(file)
	if err != nil {
		return nil, fmt.Errorf("load service: %w", err)
	}
	output, err := manifest.RenderService(service, cfg.ProvisionsDir())
	if err != nil {
		return nil, fmt.Errorf("render service: %w", err)
	}
	services, _ := output.Target(manifest.TargetCompose)["services"].(map[string]any)
	return slices.Collect(maps.Keys(services)), nil
}

// covers reports whether a finding in stack that involves services is in scope.
func (s lintScope) covers(stack string, services ...string) bool {
	if s.target == "" || s.target == stack {
		return true
	}
	return slices.ContainsFunc(services, func(service string) bool {
		return slices.Contains(s.serviceNames, service)
	})
}

// lintTrackedPaths reports every tracked path that would fail a bosun sync.
func lintTrackedPaths(dir string) error {
	result, err := reconcile.CheckTrackedPaths(dir)
	if err != nil {
		return fmt.Errorf("check tracked paths: %w", err)
	}
	for _, pathErr := range result.Refused {
		ui.Error("%v", pathErr)
	}
	if len(result.Refused) > 0 {
		return fmt.Errorf("%d of %d tracked path(s) in %s cannot be checked out by bosun", len(result.Refused), result.Checked, result.Root)
	}
	ui.Success("All %d tracked path(s) in %s can be checked out by bosun", result.Checked, result.Root)
	return nil
}

// countProvisions returns how many provisions the directory holds, counting
// .yml and .yaml files and a foo.yml/foo.yaml pair once.
func countProvisions(provisionsDir string) (int, error) {
	provisions, err := manifest.ListProvisions(provisionsDir)
	if err != nil {
		return 0, err
	}
	return len(provisions), nil
}

func validateServiceFile(filename string) bool {
	content, err := os.ReadFile(filename)
	if err != nil {
		return false
	}

	var doc struct {
		Name       string `yaml:"name"`
		Provisions []any  `yaml:"provisions"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return false
	}

	return doc.Name != "" && len(doc.Provisions) > 0
}

func validateStackFile(filename string) bool {
	content, err := os.ReadFile(filename)
	if err != nil {
		return false
	}

	// Validate the file contains parseable YAML (or is empty, which is a warning not an error)
	var doc map[string]any
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return false
	}

	return true
}

// checkDependencies warns about likely wiring mistakes in the rendered compose
// files and returns how many warnings it printed.
func checkDependencies(cfg *config.Config, scope lintScope) int {
	warnings := 0

	// The port check reports an unreadable output directory as an error.
	files, _ := renderedComposeFiles(cfg)
	for _, file := range files {
		rendered, err := os.ReadFile(file.path)
		if err != nil {
			continue
		}
		var compose lintComposeFile
		if err := yaml.Unmarshal(rendered, &compose); err != nil {
			// The port check warns about files that do not parse.
			continue
		}

		for _, name := range slices.Sorted(maps.Keys(compose.Services)) {
			// Check: services ending with -db should have parent depending on them
			if parent, isDB := strings.CutSuffix(name, "-db"); isDB && scope.covers(file.stack, name, parent) {
				if parentService, ok := compose.Services[parent]; ok && parentService.DependsOn == nil {
					_, _ = ui.Yellow.Printf("  ! %s: %s may be missing depends_on: %s\n", file.stack, parent, name)
					warnings++
				}
			}

			// Check: services with traefik labels should be on proxynet
			service := compose.Services[name]
			if scope.covers(file.stack, name) &&
				composeKeysContain(service.Labels, "traefik.enable") &&
				!composeKeysContain(service.Networks, "proxynet") {
				_, _ = ui.Yellow.Printf("  ! %s: %s has traefik labels but may not be on proxynet\n", file.stack, name)
				warnings++
			}
		}
	}

	return warnings
}

// composeKeysContain reports whether a compose value that may be a map or a
// list has a key containing want. A "key=value" list entry counts as its key.
func composeKeysContain(value any, want string) bool {
	switch v := value.(type) {
	case map[string]any:
		for key := range v {
			if strings.Contains(key, want) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			entry, _ := item.(string)
			key, _, _ := strings.Cut(entry, "=")
			if strings.Contains(key, want) {
				return true
			}
		}
	}
	return false
}

// checkPortConflicts prints every host-port conflict in the rendered compose
// files and returns how many it found. It shares the registry behind
// `bosun ports`, so both commands agree. Traefik's loadbalancer.server.port
// label names a container port and is never a host-port claim.
func checkPortConflicts(cfg *config.Config, scope lintScope) int {
	registry, _, err := buildPortRegistry(cfg)
	if err != nil {
		ui.Error("Cannot check port conflicts: %v", err)
		return 1
	}

	conflicts := 0
	for _, c := range registry.Conflicts() {
		if !scope.covers(c.First.StackName, c.First.ServiceName) &&
			!scope.covers(c.Second.StackName, c.Second.ServiceName) {
			continue
		}
		_, _ = ui.Yellow.Printf("  ! Port %d claimed by multiple services (%s and %s)\n",
			c.Key.Port, c.First.Qualifier(), c.Second.Qualifier())
		conflicts++
	}
	return conflicts
}

// checkDependencyCycles checks rendered compose files for dependency cycles.
func checkDependencyCycles(cfg *config.Config, scope lintScope) []string {
	var allCycles []string

	// The port check reports an unreadable output directory as an error.
	files, _ := renderedComposeFiles(cfg)
	for _, file := range files {
		for _, cycle := range detectCycles(extractDependencyGraph(file.path)) {
			if scope.covers(file.stack, strings.Split(cycle, " -> ")...) {
				allCycles = append(allCycles, cycle)
			}
		}
	}

	return allCycles
}

func addLintFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&lintRepoPaths, "repo-paths", false, "Check that bosun can check out every tracked path in a git repository")
}

func init() {
	addLintFlags(lintCmd)
	rootCmd.AddCommand(lintCmd)
}
