package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPool(t *testing.T) {
	_, err := CreatePool(".test.xx", "/lightstar/datastore/test.xx")
	fmt.Println(err)
	_, err = CreateVolume(".test.xx", "disk0.qcow2", 1024*1024)
	fmt.Println(err)

	pol := &Pool{Name: ".text.xx"}
	err = pol.Remove()
	fmt.Println(err)
}

func TestManagedPoolsExcludeISCSI(t *testing.T) {
	dir, _ := testDirectoryPool(t)
	connected := hyper.Connected
	t.Cleanup(func() { hyper.Connected = connected })
	bin := t.TempDir()
	const fakeVirsh = `#!/bin/sh
shift 2
case "$1" in
    uri) echo 'qemu:///system' ;;
    pool-list) printf '10\n20\n21\n' ;;
    pool-name)
        case "$2" in
            00000000-0000-4000-8000-000000000020) echo 20 ;;
            00000000-0000-4000-8000-000000000021) echo 21 ;;
            *) exit 1 ;;
        esac ;;
    pool-dumpxml)
        case "$2" in
            10) type=netfs ;;
            20) type=iscsi ;;
            21) type=iscsi-direct ;;
            *) exit 1 ;;
        esac
        printf '<pool type="%s"><name>%s</name><uuid>00000000-0000-4000-8000-0000000000%s</uuid></pool>\n' "$type" "$2" "$2" ;;
    pool-info) test "$2" = 20 ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "virsh"), []byte(fakeVirsh), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	pools, err := ListPools()
	if err != nil {
		t.Fatal(err)
	}
	if len(pools) != 2 || pools[0].UUID != dir.UUID || pools[1].Name != "10" || pools[1].Type != "netfs" {
		t.Fatalf("expected directory and NFS datastores, got %+v", pools)
	}
	nfs, err := LookupPoolByUUIDOrName("datastore@10")
	if err != nil || nfs.UUID != "00000000-0000-4000-8000-000000000010" {
		t.Fatalf("expected NFS datastore lookup to return its UUID, got %+v, %v", nfs, err)
	}
	for _, name := range []string{"20", "21"} {
		uuid := "00000000-0000-4000-8000-0000000000" + name
		for _, id := range []string{name, DataStore + name, uuid} {
			if _, err := LookupPoolByUUIDOrName(id); err == nil || !strings.Contains(err.Error(), "unsupported datastore type") {
				t.Errorf("lookup pool %q: expected unsupported datastore type, got %v", id, err)
			}
		}
		if _, err := LookupPoolByUUID(uuid); err == nil || !strings.Contains(err.Error(), "unsupported datastore type") {
			t.Errorf("lookup pool UUID %q: expected unsupported datastore type, got %v", uuid, err)
		}
	}
	pool := Pool{Name: "20", Type: "netfs"}
	if err := pool.Create(); err == nil || !strings.Contains(err.Error(), "unsupported datastore type") {
		t.Errorf("create NFS over an iSCSI pool: expected unsupported datastore type, got %v", err)
	}
}
