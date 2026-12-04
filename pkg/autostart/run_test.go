package autostart

import "testing"

func TestShouldStart(t *testing.T) {
	cases := []struct {
		name    string
		seeded  bool
		saved   string
		current string
		want    bool
	}{
		{"first start after upgrade", true, "", "boot-a", false},
		{"no saved boot id", false, "", "boot-a", false},
		{"container restart", false, "boot-a", "boot-a", false},
		{"host reboot", false, "boot-a", "boot-b", true},
		{"boot id unavailable", false, "boot-a", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := shouldStart(c.seeded, c.saved, c.current); got != c.want {
				t.Fatalf("shouldStart(%v, %q, %q) = %v, want %v",
					c.seeded, c.saved, c.current, got, c.want)
			}
		})
	}
}
