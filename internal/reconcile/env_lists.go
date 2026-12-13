package reconcile

import (
	"encoding/json"
	"fmt"
)

// Names of the JSON list overrides ApplyListOverridesFromEnv reads.
const (
	EnvDeploySyncPaths    = "BOSUN_DEPLOY_SYNC_PATHS"
	EnvDeploySyncExclude  = "BOSUN_DEPLOY_SYNC_EXCLUDE"
	EnvCriticalContainers = "BOSUN_CRITICAL_CONTAINERS"
	EnvDriftIgnore        = "BOSUN_DRIFT_IGNORE"
)

// EnvParseError reports an environment variable that is set but does not
// decode. Name is the variable; Err is the decoder's error. The value itself is
// never included.
type EnvParseError struct {
	Name string
	Err  error
}

func (e *EnvParseError) Error() string {
	return fmt.Sprintf("failed to parse %s: %v", e.Name, e.Err)
}

func (e *EnvParseError) Unwrap() error { return e.Err }

// ApplyListOverridesFromEnv applies the JSON list overrides
// BOSUN_DEPLOY_SYNC_PATHS, BOSUN_DEPLOY_SYNC_EXCLUDE, BOSUN_CRITICAL_CONTAINERS
// and BOSUN_DRIFT_IGNORE to cfg, marking each applied field as
// environment-sourced. An unset or empty variable leaves its field untouched.
// A variable that is set but does not decode also leaves its field untouched
// and is returned as an *EnvParseError, in the order above; the other
// variables are still applied.
//
// The daemon and the one-shot reconcile command both call this, so the two
// decode these variables the same way. What a caller does with a parse error
// is its own policy: the daemon logs and ignores it, the one-shot command
// refuses to run.
func ApplyListOverridesFromEnv(cfg *Config, getenv func(string) string) []*EnvParseError {
	var errs []*EnvParseError
	for _, s := range []struct {
		name  string
		field *ConfigField[[]string]
	}{
		{EnvDeploySyncPaths, &cfg.DeploySyncPaths},
		{EnvDeploySyncExclude, &cfg.DeploySyncExclude},
		{EnvCriticalContainers, &cfg.CriticalContainers},
	} {
		v := getenv(s.name)
		if v == "" {
			continue
		}
		var list []string
		if err := json.Unmarshal([]byte(v), &list); err != nil {
			errs = append(errs, &EnvParseError{Name: s.name, Err: err})
			continue
		}
		s.field.SetFromEnv(list)
	}

	if v := getenv(EnvDriftIgnore); v != "" {
		var rules []DriftIgnoreRule
		if err := json.Unmarshal([]byte(v), &rules); err != nil {
			errs = append(errs, &EnvParseError{Name: EnvDriftIgnore, Err: err})
		} else {
			cfg.DriftIgnore.SetFromEnv(rules)
		}
	}
	return errs
}
