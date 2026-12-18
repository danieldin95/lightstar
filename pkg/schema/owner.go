package schema

import "strings"

// DefaultOwner is the compatibility owner for records written before owner
// metadata existed. An empty owner is treated as the administrator account.
const DefaultOwner = "admin"

// NormalizeOwner trims an owner and falls back to the administrator account
// when the record predates ownership metadata.
func NormalizeOwner(owner string) string {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return DefaultOwner
	}
	return owner
}
