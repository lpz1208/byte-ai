package workspace

import (
	"path/filepath"
	"sync"
)

// Action represents the permission decision for a file operation.
type Action string

const (
	// ActionAllow permits the operation without prompting.
	ActionAllow Action = "allow"
	// ActionDeny blocks the operation outright.
	ActionDeny Action = "deny"
	// ActionAsk requires user confirmation via the permission handler.
	ActionAsk Action = "ask"
)

// Rule defines a single permission rule: which permission type and path pattern
// map to which action.
type Rule struct {
	Permission string // "read", "edit", "shell", "external_directory"
	Pattern    string // glob pattern, e.g. "*.go", "src/**", "*"
	Action     Action
}

// Checker evaluates permission rules for a workspace.
// It maintains a session-level cache of already-approved operations so that
// the user is not repeatedly prompted for the same action.
type Checker struct {
	root    string         // workspace root directory
	rules   []Rule         // ordered rule list (last match wins)
	allowed map[string]bool // session-level allow cache: "permission:pattern" → true
	mu      sync.RWMutex
}

// NewChecker creates a permission checker for the given workspace root.
// Rules are evaluated in order; the last matching rule wins.
// If no rules match, the defaultAction is returned.
func NewChecker(root string, rules []Rule, defaultAction Action) *Checker {
	if defaultAction == "" {
		defaultAction = ActionAllow
	}
	return &Checker{
		root:    filepath.Clean(root),
		rules:   rules,
		allowed: make(map[string]bool),
	}
}

// DefaultAction returns the default action when no rule matches.
// By default, operations are allowed (backward compatible).
func (c *Checker) DefaultAction() Action {
	return ActionAllow
}

// Evaluate checks the rules for the given permission and path,
// returning the action that should be taken.
//
// Evaluation order:
//  1. Check session cache (previously approved)
//  2. Check rules in order (last match wins)
//  3. If no match, return default action (ActionAllow)
func (c *Checker) Evaluate(permission, path string) Rule {
	// Normalize the path relative to root for pattern matching
	relPath := path
	if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(c.root, path); err == nil {
			relPath = rel
		}
	}

	// Check session cache first
	cacheKey := permission + ":" + relPath
	c.mu.RLock()
	if c.allowed[cacheKey] {
		c.mu.RUnlock()
		return Rule{Permission: permission, Pattern: relPath, Action: ActionAllow}
	}
	c.mu.RUnlock()

	// Evaluate rules — last match wins
	var matched *Rule
	for i := range c.rules {
		rule := &c.rules[i]
		// Check if the permission type matches (supports wildcard)
		if rule.Permission != "*" && rule.Permission != permission {
			continue
		}
		// Check if the path pattern matches
		if ok, _ := filepath.Match(rule.Pattern, relPath); ok {
			matched = rule
		}
		// Also try matching against just the filename
		if ok, _ := filepath.Match(rule.Pattern, filepath.Base(relPath)); ok {
			matched = rule
		}
	}

	if matched != nil {
		return *matched
	}

	// Default: allow (backward compatible)
	return Rule{Permission: permission, Pattern: "*", Action: c.DefaultAction()}
}

// IsAllowed checks whether the operation has already been approved in this session.
func (c *Checker) IsAllowed(permission, path string) bool {
	relPath := path
	if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(c.root, path); err == nil {
			relPath = rel
		}
	}
	cacheKey := permission + ":" + relPath
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.allowed[cacheKey]
}

// MarkAllowed records that the user has approved the given operation.
// After this, subsequent operations with the same permission and path
// will be automatically allowed without prompting.
func (c *Checker) MarkAllowed(permission, path string) {
	relPath := path
	if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(c.root, path); err == nil {
			relPath = rel
		}
	}
	cacheKey := permission + ":" + relPath
	c.mu.Lock()
	c.allowed[cacheKey] = true
	c.mu.Unlock()
}

// AddRule appends a new rule to the checker's rule list.
// This is used when the user selects "always allow" to persist the rule.
func (c *Checker) AddRule(rule Rule) {
	c.mu.Lock()
	c.rules = append(c.rules, rule)
	c.mu.Unlock()
}
