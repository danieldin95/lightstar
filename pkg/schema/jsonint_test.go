package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONIntUnmarshal(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"number", `{"vlan":100}`, 100},
		{"string", `{"vlan":"100"}`, 100},
		{"zero string", `{"vlan":"0"}`, 0},
		{"empty string", `{"vlan":""}`, 0},
		{"null", `{"vlan":null}`, 0},
		{"spaces", `{"vlan":" 7 "}`, 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var v struct {
				Vlan JSONInt `json:"vlan"`
			}
			if err := json.Unmarshal([]byte(c.in), &v); err != nil {
				t.Fatalf("unmarshal %s: %v", c.in, err)
			}
			if int(v.Vlan) != c.want {
				t.Fatalf("unmarshal %s: got %d, want %d", c.in, int(v.Vlan), c.want)
			}
		})
	}

	var v struct {
		Vlan JSONInt `json:"vlan"`
	}
	if err := json.Unmarshal([]byte(`{"vlan":"abc"}`), &v); err == nil {
		t.Fatal("expected an error for a non-numeric string")
	}
}

func TestInterfaceVlanAcceptsFormString(t *testing.T) {
	var inf Interface
	body := `{"type":"hostdev","source":"0000:3b:02.1","address":"52:54:00:00:00:01","vlan":"0"}`
	if err := json.Unmarshal([]byte(body), &inf); err != nil {
		t.Fatalf("unmarshal interface: %v", err)
	}
	if inf.Vlan != 0 {
		t.Fatalf("vlan = %d, want 0", inf.Vlan)
	}

	out, err := json.Marshal(Interface{Vlan: 100})
	if err != nil {
		t.Fatalf("marshal interface: %v", err)
	}
	if !strings.Contains(string(out), `"vlan":100`) {
		t.Fatalf("marshaled interface has no numeric vlan: %s", out)
	}
}
