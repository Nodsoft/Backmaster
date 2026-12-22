package lock

import (
	"strings"
	"testing"

	"github.com/Nodsoft/Backmaster/internal/config"
)

func TestLock(t *testing.T) {
	c := &config.Instance{Name: "test", Node: "node", Timeout: "10s", LockKey: "key"}
	if strings.Join(args(c, "/opt/backmaster"), " ") != "consul lock -child-exit-code -shell=false -timeout=10s -name=backmaster-test-node key /opt/backmaster run test --locked" {
		t.Fatal("lock contract")
	}
	t.Setenv("CONSUL_HTTP_ADDR", "ambient")
	t.Setenv("CONSUL_HTTP_TOKEN", "example")
	c.Env = map[string]string{"CONSUL_HTTP_ADDR": "desired"}
	env := strings.Join(environment(c, true), "\n")
	if !strings.Contains(env, "BACKMASTER_LOCK_REQUEST=test:key") {
		t.Fatal("missing lock request")
	}
	t.Setenv("BACKMASTER_LOCK_REQUEST", "")
	if CheckHandoff(c) == nil {
		t.Fatal("direct lock bypass")
	}
	t.Setenv("BACKMASTER_LOCK_REQUEST", "test:key")
	if err := CheckHandoff(c); err != nil {
		t.Fatal(err)
	}
	c.LockKey = "other"
	if CheckHandoff(c) == nil {
		t.Fatal("lock key changed during acquisition")
	}
	if !strings.Contains(env, "CONSUL_HTTP_ADDR=desired") || strings.Contains(env, "ambient") || !strings.Contains(env, "FORCE_BACKUP=1") || !strings.Contains(env, "CONSUL_HTTP_TOKEN=example") {
		t.Fatal("Consul precedence")
	}
	t.Setenv("PATH", t.TempDir())
	if Acquire(c, true) == nil {
		t.Fatal("missing Consul")
	}
}
