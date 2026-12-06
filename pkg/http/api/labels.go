package api

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	maxInstanceLabels = 32
	maxLabelValueLen  = 255
	// ReservedLabelPrefix is written by LightStar itself (template, ttl, ...)
	// and cannot be set through the API.
	ReservedLabelPrefix = "lightstar.io/"
)

var labelKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,62}$`)

// ValidateLabels checks user supplied instance labels.
func ValidateLabels(labels map[string]string) error {
	if len(labels) > maxInstanceLabels {
		return fmt.Errorf("at most %d labels are allowed", maxInstanceLabels)
	}
	for key, value := range labels {
		if !labelKeyPattern.MatchString(key) {
			return fmt.Errorf("invalid label key %q", key)
		}
		if strings.HasPrefix(key, ReservedLabelPrefix) {
			return fmt.Errorf("label key %q uses the reserved prefix %q", key, ReservedLabelPrefix)
		}
		if len(value) > maxLabelValueLen {
			return fmt.Errorf("label %q value is longer than %d bytes", key, maxLabelValueLen)
		}
	}
	return nil
}

// labelMatcher is one entry of a ?label=k=v,k2 selector.
type labelMatcher struct {
	key      string
	value    string
	hasValue bool
}

// ParseLabelQuery parses ?label=k=v,k2 selectors.
func ParseLabelQuery(query string) ([]labelMatcher, error) {
	matchers := make([]labelMatcher, 0, 4)
	for _, part := range strings.Split(query, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, hasValue := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !labelKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("invalid label selector %q", part)
		}
		matchers = append(matchers, labelMatcher{key: key, value: value, hasValue: hasValue})
	}
	return matchers, nil
}

// MatchLabels reports whether labels satisfy every selector.
func MatchLabels(labels map[string]string, matchers []labelMatcher) bool {
	for _, matcher := range matchers {
		value, ok := labels[matcher.key]
		if !ok {
			return false
		}
		if matcher.hasValue && value != matcher.value {
			return false
		}
	}
	return true
}
