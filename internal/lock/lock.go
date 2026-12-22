// Package lock hands ownership of the process to Consul, preserving its exit
// status and lock-loss signal handling. Consul re-enters the selected binary.
package lock

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/plugin"
)

func args(c *config.Instance, self string) []string {
	return []string{"consul", "lock", "-child-exit-code", "-shell=false", "-timeout=" + c.Timeout, "-name=backmaster-" + c.Name + "-" + c.Node, c.LockKey, self, "run", c.Name, "--locked"}
}

// CheckHandoff catches accidental direct use of --locked and reconfiguration
// while waiting for Consul. Only Consul can guarantee lock ownership.
func CheckHandoff(c *config.Instance) error {
	if os.Getenv("BACKMASTER_LOCK_REQUEST") != c.Name+":"+c.LockKey {
		return errors.New("missing or changed Consul lock request")
	}
	return nil
}

func Acquire(c *config.Instance, force bool) error {
	self, e := os.Executable()
	if e != nil {
		return e
	}
	consul, e := exec.LookPath("consul")
	if e != nil {
		return e
	}
	return syscall.Exec(consul, args(c, self), environment(c, force))
}

func environment(c *config.Instance, force bool) []string {
	settings := map[string]string{
		"BACKMASTER_LOCK_STARTED": strconv.FormatInt(time.Now().UnixNano(), 10),
		"BACKMASTER_LOCK_REQUEST": c.Name + ":" + c.LockKey,
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "CONSUL_") {
			k, v, _ := strings.Cut(kv, "=")
			settings[k] = v
		}
	}
	for k, v := range c.Env {
		if strings.HasPrefix(k, "CONSUL_") {
			settings[k] = v
		}
	}
	if force {
		settings["FORCE_BACKUP"] = "1"
	}
	return plugin.Environment(settings)
}
