package libstar

import (
	"fmt"
	"path"
	"testing"
)

func TestInstanceXML(t *testing.T) {
	if files, err := DIR.ListFiles("/lightstar/datastore/01", ".iso"); err == nil {
		fmt.Println(files)
	}
	if files, err := DIR.ListFiles("/lightstar/datastore/01/iso", ".iso"); err == nil {
		fmt.Println(files)
	}

	file := "/lightstar/datastore/09b191af-b82a-4736-b492-d43224bb5379/centos.cc/disk0.qcow2"
	volume := path.Base(file)
	dir := path.Dir(file)
	pool := path.Base(dir)

	fmt.Println(volume)
	fmt.Println(pool)
}

func TestParseSizeBytes(t *testing.T) {
	cases := []struct {
		in   string
		want uint64
		ok   bool
	}{
		{"10GiB", 10 << 30, true},
		{"10G", 10 << 30, true},
		{"10 GB", 10 << 30, true},
		{"10240MiB", 10 << 30, true},
		{"1.5TiB", 3 << 39, true},
		{"10", 10 << 30, true},
		{"512Bytes", 512, true},
		{"512B", 512, true},
		{"", 0, false},
		{"banana", 0, false},
		{"10XB", 0, false},
		{"0G", 0, false},
		{"-10G", 0, false},
	}
	for _, c := range cases {
		got, err := ParseSizeBytes(c.in)
		if c.ok && (err != nil || got != c.want) {
			t.Fatalf("ParseSizeBytes(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
		if !c.ok && err == nil {
			t.Fatalf("ParseSizeBytes(%q) = %d, want error", c.in, got)
		}
	}
}
