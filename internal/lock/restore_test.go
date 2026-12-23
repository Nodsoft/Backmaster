package lock

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/Nodsoft/Backmaster/internal/config"
	"os"
	"testing"
)

func TestRestoreHandoff(t *testing.T) {
	s, d := &config.Instance{Name: "s", LockKey: "z"}, &config.Instance{Name: "d", LockKey: "a"}
	argv := []string{"restore", "s", "name", "--", "--locked"}
	b, _ := json.Marshal([]any{s, d, argv})
	t.Setenv("BACKMASTER_RESTORE_REQUEST", fmt.Sprintf("%x", sha256.Sum256(b)))
	child := append([]string{"restore", "s", "--locked"}, argv[2:]...)
	if e := Restore(s, d, child, true); e != nil {
		t.Fatal(e)
	}
	d.LockKey = "changed"
	d.Env = map[string]string{"CONSUL_HTTP_ADDR": "another.example.test"}
	if Restore(s, d, argv, false) == nil {
		t.Fatal("mismatched Consul cluster")
	}
	d.Env = nil
	if Restore(s, d, child, true) == nil || Restore(s, d, argv, true) == nil {
		t.Fatal("invalid lock accepted")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if Restore(s, d, argv, false) == nil {
		t.Fatal("missing Consul")
	}
	os.WriteFile(dir+"/consul", []byte("invalid executable"), 0700)
	if Restore(s, d, argv, false) == nil {
		t.Fatal("invalid consul")
	}
}
