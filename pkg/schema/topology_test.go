package schema

import "testing"

func TestValidEnvironmentVNI(t *testing.T) {
	for _, vni := range []int{MinEnvironmentVNI, MinEnvironmentVNI + 1, MaxEnvironmentVNI} {
		if !ValidEnvironmentVNI(vni) {
			t.Errorf("ValidEnvironmentVNI(%d) = false, want true", vni)
		}
	}
	for _, vni := range []int{0, MinEnvironmentVNI - 1, MaxEnvironmentVNI + 1, -1} {
		if ValidEnvironmentVNI(vni) {
			t.Errorf("ValidEnvironmentVNI(%d) = true, want false", vni)
		}
	}
}

func TestEnvironmentPrefix(t *testing.T) {
	cases := []struct {
		prefix string
		mtu    int
		ok     bool
	}{
		{"10.77.0.0/24", 1450, true},
		{"192.168.10.0/29", 576, true},
		{"10.77.0.1/24", 1450, false},
		{"10.77.0.0/30", 1450, false},
		{"fd00::/64", 1450, false},
		{"not-a-prefix", 1450, false},
		{"10.77.0.0/24", 575, false},
		{"10.77.0.0/24", 8951, false},
	}
	for _, tc := range cases {
		got, err := EnvironmentPrefix(tc.prefix, tc.mtu)
		if (err == nil) != tc.ok {
			t.Errorf("EnvironmentPrefix(%q, %d) error = %v, want ok=%v", tc.prefix, tc.mtu, err, tc.ok)
		}
		if tc.ok && (got.Addr().String() != "10.77.0.0" && tc.prefix == "10.77.0.0/24") {
			t.Errorf("EnvironmentPrefix(%q, %d) = %v", tc.prefix, tc.mtu, got)
		}
	}
}

func TestUnderlayIPv4(t *testing.T) {
	for _, value := range []string{"192.0.2.10", "10.0.0.1", "100.100.5.250"} {
		if !UnderlayIPv4(value) {
			t.Errorf("UnderlayIPv4(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"127.0.0.1", "169.254.1.1", "fd00::1", "node.example.com", "", "192.0.2.999"} {
		if UnderlayIPv4(value) {
			t.Errorf("UnderlayIPv4(%q) = true, want false", value)
		}
	}
}

func TestTopologySegmentNames(t *testing.T) {
	spec := TopologySegment{VNI: 10021}
	if spec.Bridge() != "vr-10021" || spec.Device() != "vni10021" {
		t.Fatalf("segment names = %q, %q", spec.Bridge(), spec.Device())
	}
}
