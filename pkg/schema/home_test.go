package schema

import "testing"

func TestUserHome(t *testing.T) {
	for _, test := range []struct {
		user string
		want string
	}{
		{"ubuntu", "/home/ubuntu"},
		{"root", "/root"},
		{"", "/home/ubuntu"},
	} {
		if got := UserHome(test.user); got != test.want {
			t.Fatalf("UserHome(%q) = %q, want %q", test.user, got, test.want)
		}
	}
}
