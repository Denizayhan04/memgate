// Package policy evaluates whether an agent role may perform an action in a
// namespace. Policies come from YAML (not the database) so they can be
// versioned in git. The default answer is always DENY.
package policy

import "sync"

// Action is a memory operation subject to access control.
type Action string

const (
	ActionRead  Action = "read"
	ActionWrite Action = "write"
)

// wildcardNamespace grants an action across all namespaces (e.g. auditor).
const wildcardNamespace = "*"

// NamespaceConfig holds per-namespace settings. conflict_strategy is parsed in
// Week 1 but not yet enforced.
type NamespaceConfig struct {
	ConflictStrategy string `yaml:"conflict_strategy"`
}

// Config is the parsed policy document.
type Config struct {
	// Namespaces maps a namespace name to its configuration.
	Namespaces map[string]NamespaceConfig `yaml:"namespaces"`
	// Roles maps a role to the namespaces (or "*") it may act in, each with a
	// list of allowed actions.
	Roles map[string]map[string][]string `yaml:"roles"`
}

// Engine evaluates access decisions against a Config. It is safe for concurrent
// use; Replace swaps the config atomically for SIGHUP-style reloads.
type Engine struct {
	mu  sync.RWMutex
	cfg *Config
}

// NewEngine returns an Engine backed by the given config.
func NewEngine(cfg *Config) *Engine {
	return &Engine{cfg: cfg}
}

// Replace atomically swaps the active config.
func (e *Engine) Replace(cfg *Config) {
	e.mu.Lock()
	e.cfg = cfg
	e.mu.Unlock()
}

// Allowed reports whether the given role may perform action in namespace.
// The default is DENY: only an explicit grant (on the namespace or via the "*"
// wildcard) returns true.
func (e *Engine) Allowed(role, namespace string, action Action) bool {
	e.mu.RLock()
	cfg := e.cfg
	e.mu.RUnlock()

	if cfg == nil {
		return false
	}
	grants, ok := cfg.Roles[role]
	if !ok {
		return false
	}
	if hasAction(grants[namespace], action) {
		return true
	}
	return hasAction(grants[wildcardNamespace], action)
}

// ConflictStrategy returns the configured strategy for a namespace, or an empty
// string if the namespace is unknown.
func (e *Engine) ConflictStrategy(namespace string) string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.cfg == nil {
		return ""
	}
	return e.cfg.Namespaces[namespace].ConflictStrategy
}

// hasAction reports whether actions contains want.
func hasAction(actions []string, want Action) bool {
	for _, a := range actions {
		if Action(a) == want {
			return true
		}
	}
	return false
}
