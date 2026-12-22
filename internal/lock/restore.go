package lock

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"syscall"

	"github.com/Nodsoft/Backmaster/internal/config"
)

// Restore re-enters the CLI under both keys. A stable order prevents AB/BA
// deadlocks when two operators reverse the source and target.
func Restore(source, target *config.Instance, argv []string, locked bool) error {
	if !locked {
		for _, k := range []string{"CONSUL_HTTP_ADDR", "CONSUL_HTTP_SSL", "CONSUL_NAMESPACE", "CONSUL_PARTITION", "CONSUL_DATACENTER", "CONSUL_HTTP_TOKEN", "CONSUL_HTTP_TOKEN_FILE"} {
			get := func(c *config.Instance) string {
				if v, ok := c.Env[k]; ok {
					return v
				}
				return os.Getenv(k)
			}
			if get(source) != get(target) {
				return fmt.Errorf("incompatible source and target Consul settings (%s)", k)
			}
		}
	}
	if locked {
		if len(argv) < 3 || argv[2] != "--locked" {
			return fmt.Errorf("invalid lock handoff")
		}
		argv = append(append([]string{}, argv[:2]...), argv[3:]...)
	}
	data, _ := json.Marshal([]any{source, target, argv})
	id := fmt.Sprintf("%x", sha256.Sum256(data))
	if locked {
		if os.Getenv("BACKMASTER_RESTORE_REQUEST") != id {
			return fmt.Errorf("missing or changed restore lock request")
		}
		return nil
	}
	self, e := os.Executable()
	if e != nil {
		return e
	}
	consul, e := exec.LookPath("consul")
	if e != nil {
		return e
	}
	keys := []string{source.LockKey}
	if path := target.Env["BACKMASTER_TARGET_FILE"]; path != "" {
		key := fmt.Sprintf("service/backmaster/restore-config/%x", sha256.Sum256([]byte(path)))
		if source.LockKey != key {
			keys = append(keys, key)
		}
	}
	if target.LockKey != source.LockKey {
		keys = append(keys, target.LockKey)
	}
	sort.Strings(keys)
	var args []string
	for _, key := range keys {
		args = append(args, consul, "lock", "-child-exit-code", "-shell=false", "-timeout="+source.Timeout, "-name=backmaster-restore-"+source.Name+"-"+source.Node, key)
	}
	args = append(args, self, "restore", source.Name, "--locked")
	args = append(args, argv[2:]...)
	return syscall.Exec(consul, args, append(environment(source, false), "BACKMASTER_RESTORE_REQUEST="+id))
}
