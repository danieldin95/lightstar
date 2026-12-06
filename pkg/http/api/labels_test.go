package api

import (
	"strings"
	"testing"
)

func TestValidateLabels(t *testing.T) {
	if err := ValidateLabels(nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLabels(map[string]string{"ci-run": "123", "stage": "test"}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		labels map[string]string
	}{
		{"uppercase key", map[string]string{"CI": "1"}},
		{"empty key", map[string]string{"": "1"}},
		{"reserved prefix", map[string]string{"lightstar.io/template": "x"}},
		{"long value", map[string]string{"k": strings.Repeat("v", 256)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := ValidateLabels(c.labels); err == nil {
				t.Fatalf("labels %v accepted", c.labels)
			}
		})
	}
	many := make(map[string]string, 33)
	for i := 0; i < 33; i++ {
		many[string(rune('a'+i%26))+string(rune('a'+i/26))] = "v"
	}
	if len(many) > maxInstanceLabels && ValidateLabels(many) == nil {
		t.Fatal("too many labels accepted")
	}
}

func TestParseLabelQuery(t *testing.T) {
	matchers, err := ParseLabelQuery("ci-run=123,stage")
	if err != nil {
		t.Fatal(err)
	}
	if len(matchers) != 2 {
		t.Fatalf("matchers = %+v", matchers)
	}
	if matchers[0].key != "ci-run" || matchers[0].value != "123" || !matchers[0].hasValue {
		t.Fatalf("first matcher = %+v", matchers[0])
	}
	if matchers[1].key != "stage" || matchers[1].hasValue {
		t.Fatalf("second matcher = %+v", matchers[1])
	}
	if got, err := ParseLabelQuery(""); err != nil || len(got) != 0 {
		t.Fatalf("empty query = %+v, %v", got, err)
	}
	if _, err := ParseLabelQuery("=bad"); err == nil {
		t.Fatal("empty key accepted")
	}
}

func TestMatchLabels(t *testing.T) {
	labels := map[string]string{"ci-run": "123", "stage": "test"}
	matchers, _ := ParseLabelQuery("ci-run=123")
	if !MatchLabels(labels, matchers) {
		t.Fatal("matching labels rejected")
	}
	matchers, _ = ParseLabelQuery("ci-run=124")
	if MatchLabels(labels, matchers) {
		t.Fatal("mismatched value accepted")
	}
	matchers, _ = ParseLabelQuery("missing")
	if MatchLabels(labels, matchers) {
		t.Fatal("missing key accepted")
	}
	if !MatchLabels(labels, nil) {
		t.Fatal("empty selector rejected")
	}
}
