package server

import (
	"fmt"
	"os"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

type ACLRule struct {
	Actor   string   `yaml:"actor" json:"actor"`
	Target  string   `yaml:"target" json:"target"`
	Actions []string `yaml:"actions" json:"actions"`
	Effect  string   `yaml:"effect" json:"effect"`
	Reason  string   `yaml:"reason,omitempty" json:"reason,omitempty"`
}

type ACLPolicy struct {
	DefaultEffect string    `yaml:"default_effect" json:"default_effect"`
	Rules         []ACLRule `yaml:"rules" json:"rules"`
}

func LoadACLPolicy(filePath string) (*ACLPolicy, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read acl policy %s: %w", filePath, err)
	}
	var p ACLPolicy
	if err := yaml.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("parse acl policy %s: %w", filePath, err)
	}
	if p.DefaultEffect == "" {
		p.DefaultEffect = "allow"
	}
	return &p, nil
}

// Allowed evaluates ordered first-match rules for (actor, action, target).
// If policy is nil, all actions are allowed.
func (p *ACLPolicy) Allowed(actor, action, target string) (bool, string) {
	if p == nil {
		return true, ""
	}
	for _, r := range p.Rules {
		if !globMatch(r.Actor, actor) {
			continue
		}
		if !globMatch(r.Target, target) {
			continue
		}
		if !actionMatch(r.Actions, action) {
			continue
		}
		if strings.EqualFold(r.Effect, "deny") {
			reason := r.Reason
			if reason == "" {
				reason = fmt.Sprintf("denied by ACL rule (actor=%s target=%s)", r.Actor, r.Target)
			}
			return false, reason
		}
		return true, ""
	}
	if strings.EqualFold(p.DefaultEffect, "deny") {
		return false, "denied by ACL default_effect=deny"
	}
	return true, ""
}

func actionMatch(actions []string, action string) bool {
	if len(actions) == 0 {
		return true
	}
	for _, a := range actions {
		if a == "*" || strings.EqualFold(a, action) {
			return true
		}
	}
	return false
}

func globMatch(pattern, value string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "*")
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	ok, err := path.Match(pattern, value)
	return err == nil && ok
}
