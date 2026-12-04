package compute

import "testing"

func TestParseAutostart(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"dominfo enable", "Name:           demo\nAutostart:      enable\n", true},
		{"dominfo disable", "Name:           demo\nAutostart:      disable\n", false},
		{"net-info style yes", "Autostart:      yes\n", true},
		{"net-info style no", "Autostart:      no\n", false},
		{"missing", "Name:           demo\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseAutostart(c.body); got != c.want {
				t.Fatalf("parseAutostart(%q) = %v, want %v", c.body, got, c.want)
			}
		})
	}
}
