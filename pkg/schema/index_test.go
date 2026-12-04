package schema

import "testing"

func TestShortCommit(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a1a83e80eea68f804c68e187d51af28a7634607f", "a1a83e80eea6"},
		{"a1a83e8", "a1a83e8"},
		{"", ""},
		{"unknown", "unknown"},
	}
	for _, c := range cases {
		if got := shortCommit(c.in); got != c.want {
			t.Fatalf("shortCommit(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
