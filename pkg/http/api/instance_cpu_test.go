package api

import (
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestInstance2XMLCpuMode(t *testing.T) {
	cases := []struct {
		name string
		mode string
		want string
	}{
		{"unset defaults to host-passthrough", "", `mode="host-passthrough"`},
		{"explicit host-model is kept", "host-model", `mode="host-model"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf := &schema.Instance{
				Name: "cpu-1", Family: "linux", MaxCpu: 1, MaxMem: 1024,
				CpuMode: tc.mode,
			}
			var created []string
			if err := prepareGuestPlatform(conf, schema.ArchX86); err != nil {
				t.Fatal(err)
			}
			dom, err := buildInstanceXML(conf, t.TempDir(), &created)
			if err != nil {
				t.Fatal(err)
			}
			xmlData := libstar.XML.Encode(dom)
			if !strings.Contains(xmlData, tc.want) {
				t.Fatalf("domain XML missing %q:\n%s", tc.want, xmlData)
			}
			if conf.CpuMode == "" {
				t.Fatalf("CpuMode not normalized: %q", conf.CpuMode)
			}
		})
	}
}
