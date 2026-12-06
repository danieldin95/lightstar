package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSRIOVUsageFailsClosed(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = "--connect" ]; then shift 2; fi
case "$1" in
 uri) echo 'qemu:///system' ;;
 list)
  if [ "$VF_TEST_CASE" = "list-failure" ]; then exit 1; fi
  if [ "$VF_TEST_CASE" != "empty" ]; then echo guest; fi
  ;;
 domuuid) echo guest-uuid ;;
 dumpxml)
  case "$VF_TEST_CASE" in
   xml-failure) exit 1 ;;
   invalid-xml) echo '<domain>' ;;
   *) echo '<domain><devices><interface type="hostdev"><source><address type="pci" domain="0x0000" bus="0x03" slot="0x00" function="0x1"/></source></interface></devices></domain>' ;;
  esac
  ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "virsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		name string
		fail bool
	}{
		{"list-failure", true}, {"xml-failure", true}, {"invalid-xml", true}, {"empty", false}, {"assigned", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VF_TEST_CASE", tc.name)
			used, err := sriovUsage()
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected usage result: %v", err)
			}
			if tc.fail && used != nil {
				t.Fatal("failed lookup returned a usable allocation map")
			}
			if tc.name == "assigned" && used["0000:03:00.1"].Name != "guest" {
				t.Fatal("assigned VF not reserved")
			}
		})
	}
}
