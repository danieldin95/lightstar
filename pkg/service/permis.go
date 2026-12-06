package service

import (
	"net/http"
	"path"
	"reflect"
	"strings"

	"github.com/danieldin95/lightstar/pkg/libstar"
)

type RuleValue struct {
	Value string
	Type  string // path or argument
}

type Rule struct {
	Path   string      `json:"path"`
	Values []RuleValue `json:"-"`
	Type   string      `json:"type"`   // prefix, suffix or path
	Method string      `json:"method"` // get, post, put, delete
	Action string      `json:"action"` // permit or deny
}

type RouteMatcher struct {
	Match []Rule
}

func (r *RouteMatcher) Add(rule Rule) {
	rule.Values = nil
	for _, value := range strings.Split(rule.Path, "/") {
		kind := "path"
		if strings.HasPrefix(value, "{") && strings.HasSuffix(value, "}") {
			kind = "argument"
		}
		rule.Values = append(rule.Values, RuleValue{Value: value, Type: kind})
	}
	r.Match = append(r.Match, rule)
}

type Permission struct {
	Guest RouteMatcher `json:"guest"`
}

// guestRules builds the shipped guest policy. history is set only when
// matching the previous shipped policy so existing installations can upgrade
// from /api/history to the current /api/audit endpoint.
func guestRules(history bool) []Rule {
	rules := []Rule{}
	add := func(rulePath, method, kind string) {
		rules = append(rules, Rule{Path: rulePath, Method: method, Type: kind, Action: "permit"})
	}
	reads := []string{
		"/ui", "/ui/index", "/ui/console", "/ui/lite",
		"/api/hyper", "/api/hyper/statics", "/api/zone",
	}
	if history {
		reads = append(reads, "/api/history")
	} else {
		// The guest may read only their own records; the handler forces the
		// user filter.
		reads = append(reads, "/api/audit")
	}
	reads = append(reads, "/api/me", "/ext/ws/graphics")
	for _, rulePath := range reads {
		add(rulePath, "get", "path")
	}
	add("/api/user/{name}/password", "put", "path")
	for _, prefix := range []string{"", "/host/{host}"} {
		if prefix != "" {
			add(prefix+"/api/hyper", "get", "path")
			add(prefix+"/api/hyper/statics", "get", "path")
		}
		// Explicit collection and instance/device reads; ownership is
		// enforced by the HTTP role guard, including console and remote-host
		// requests.
		for _, rulePath := range []string{
			"/api/instance", "/api/instance/stats", "/api/instance/{id}",
			"/api/instance/{id}/{device}", "/api/instance/{id}/snapshot/{name}",
		} {
			add(prefix+rulePath, "get", "path")
		}
		for _, action := range []string{
			"title", "start", "shutdown", "reset", "destroy", "suspend", "resume",
		} {
			add(prefix+"/api/instance/{id}/"+action, "put", "path")
		}
	}
	return rules
}

// DefaultGuestRules is the shipped policy for the guest role. It grants the
// UI, read-only guest inspection, the guest's own audit records,
// ownership-filtered instance operations and console access; instance handlers
// still verify ownership per request.
func DefaultGuestRules() []Rule {
	return guestRules(false)
}

// previousGuestRules is the policy shipped before audit replaced history.
func previousGuestRules() []Rule {
	return guestRules(true)
}

// legacyGuestRules is the policy shipped before ownership was enforced. Only
// an exact match is upgraded; custom policies are preserved as written.
func legacyGuestRules() []Rule {
	rules := []Rule{
		{Path: "/", Method: "get", Type: "prefix", Action: "permit"},
		{Path: "/ui/login", Method: "post", Type: "prefix", Action: "permit"},
	}
	for _, action := range []string{"", "/title", "/shutdown", "/start", "/reset", "/destroy"} {
		rules = append(rules, Rule{Path: "/api/instance/{id}" + action, Method: "put", Type: "path", Action: "permit"})
	}
	for _, action := range []string{"", "/shutdown", "/start", "/reset", "/destroy"} {
		rules = append(rules, Rule{Path: "/host/{host}/api/instance/{id}" + action, Method: "put", Type: "path", Action: "permit"})
	}
	return rules
}

func (p *Permission) Load(file string) error {
	rules := struct {
		Guest []Rule `json:"guest"`
	}{}
	p.Guest.Match = nil
	if err := libstar.JSON.UnmarshalLoad(&rules, file); err != nil {
		return err
	}
	if reflect.DeepEqual(rules.Guest, legacyGuestRules()) || reflect.DeepEqual(rules.Guest, previousGuestRules()) {
		rules.Guest = DefaultGuestRules()
		if err := savePrivateJSON(file, rules); err != nil {
			return err
		}
	}
	for _, rule := range rules.Guest {
		p.Guest.Add(rule)
	}
	return nil
}

// match reports whether a rule matches the request path and method.
func (rule Rule) match(method, cleaned string, values []string) bool {
	if !strings.EqualFold(rule.Method, method) {
		return false
	}
	switch rule.Type {
	case "prefix":
		return strings.HasPrefix(cleaned, rule.Path)
	case "suffix":
		return strings.HasSuffix(cleaned, rule.Path)
	default:
		if len(rule.Values) != len(values) {
			return false
		}
		for i, value := range rule.Values {
			if values[i] == value.Value {
				continue
			}
			if value.Type == "argument" && values[i] != "" {
				continue
			}
			return false
		}
		return true
	}
}

// Has reports whether the guest policy allows the request. An explicit deny
// always wins, even when a permit rule appears earlier in the policy.
func (p *Permission) Has(req *http.Request) bool {
	cleaned := path.Clean(req.URL.Path)
	values := strings.Split(cleaned, "/")
	permitted := false
	for _, rule := range p.Guest.Match {
		if !rule.match(req.Method, cleaned, values) {
			continue
		}
		if strings.EqualFold(rule.Action, "deny") {
			return false
		}
		if strings.EqualFold(rule.Action, "permit") {
			permitted = true
		}
	}
	return permitted
}
