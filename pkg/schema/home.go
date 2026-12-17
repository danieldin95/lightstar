package schema

import "strings"

// UserHome returns the conventional home directory of a guest login user.
// Most cloud images place users under /home, but root's home is /root.
func UserHome(user string) string {
	user = strings.TrimSpace(user)
	if user == "" {
		user = "ubuntu"
	}
	if user == "root" {
		return "/root"
	}
	return "/home/" + user
}
