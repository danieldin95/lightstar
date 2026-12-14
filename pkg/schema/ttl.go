package schema

import (
	"fmt"
	"strings"
	"time"
)

// MaxTTL bounds a lifetime request so a typo cannot pin a guest forever.
const MaxTTL = 30 * 24 * time.Hour

// ResolveExpiry turns a create/renew request into an absolute RFC3339 expiry.
// TTL ("30m") is relative to now; ExpiresAt is an absolute time. Both empty
// means "no expiry". Setting both is ambiguous and rejected.
func ResolveExpiry(now time.Time, ttl, expiresAt string) (string, error) {
	ttl = strings.TrimSpace(ttl)
	expiresAt = strings.TrimSpace(expiresAt)
	if ttl != "" && expiresAt != "" {
		return "", fmt.Errorf("set ttl or expiresAt, not both")
	}
	if ttl != "" {
		duration, err := time.ParseDuration(ttl)
		if err != nil {
			return "", fmt.Errorf("ttl must be a duration such as 30m or 2h")
		}
		if duration <= 0 {
			return "", fmt.Errorf("ttl must be positive")
		}
		if duration > MaxTTL {
			return "", fmt.Errorf("ttl must not exceed %s", MaxTTL)
		}
		return now.Add(duration).UTC().Format(time.RFC3339), nil
	}
	if expiresAt != "" {
		expiry, err := time.Parse(time.RFC3339, expiresAt)
		if err != nil {
			return "", fmt.Errorf("expiresAt must be an RFC3339 timestamp")
		}
		if !expiry.After(now) {
			return "", fmt.Errorf("expiresAt must be in the future")
		}
		return expiry.UTC().Format(time.RFC3339), nil
	}
	return "", nil
}
