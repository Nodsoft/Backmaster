package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestLocalRecovery(t *testing.T) {
	base := t.TempDir()
	t.Setenv("BACKMASTER_INSTALL_ROOT", base)
	t.Setenv("BACKMASTER_CONFIG_ROOT", base)
	for _, p := range []string{"drivers/d", "drivers/other", "instances.d", "local/payload"} {
		if e := os.MkdirAll(base+"/"+p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	write := func(p, s string) {
		t.Helper()
		if e := os.WriteFile(base+"/"+p, []byte(s), 0700); e != nil {
			t.Fatal(e)
		}
	}
	write("drivers/d/driver", `#!/bin/bash
set -eu
[[ "$BACKUP_NAME" == one && -s $RESTORE_MANIFEST && $(cat "$2/data") == abc && $3 == 'a b' ]]
echo "$1 $INSTANCE_NAME" >> "$BACKMASTER_STATE_DIRECTORY/calls"
`)
	write("drivers/other/driver", "")
	for _, name := range []string{"test", "dest", "other"} {
		driver := "d"
		if name == "other" {
			driver = name
		}
		write("instances.d/"+name+".env", fmt.Sprintf("INSTANCE_NAME=%s\nDRIVER=%s\nNODE_NAME=node\nSTAGING_ROOT=%s\n", name, driver, base))
	}
	write("local/manifest.json", `{"schema":1,"backup_name":"one","instance":"test","driver":"d","created_epoch":1}`)
	write("local/payload/data", "abc")
	write("local/checksums.sha256", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  payload/data\n")
	args := []string{"restore", "test", "--offline", "--local", base + "/local"}
	check := func(want bool, a ...string) {
		t.Helper()
		if (run(a) == 0) != want {
			t.Fatal(a)
		}
	}
	check(true, append(args, "--target", "dest", "--", "a b")...)
	b, _ := os.ReadFile(base + "/dest/calls")
	if string(b) != "restore-plan dest\nrestore dest\nrestore-check dest\n" {
		t.Fatal(string(b))
	}
	write("target.env", "")
	check(true, append(args, "--dry-run", "--target-config", base+"/target.env", "--", "a b")...)
	conf, e := os.Open(base + "/target.env")
	if e != nil {
		t.Fatal(e)
	}
	if e = syscall.Flock(int(conf.Fd()), syscall.LOCK_EX); e != nil {
		t.Fatal(e)
	}
	check(false, append(args, "--target-config", base+"/target.env", "--", "a b")...)
	conf.Close()
	check(false, append(args, "--target", "other")...)
	check(false, append(args, "--target", "absent")...)
	check(false, append(args, "--locked")...)
	check(false, "restore", "test", "--latest")
	check(false, "restore", "unknown", "--latest")
	check(false, "restore", "test")
	check(false, "restore", "test", "--locked", "--local", base+"/local")
	l, e := os.Open(base + "/test/.restore.lock")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	if e = syscall.Flock(int(l.Fd()), syscall.LOCK_EX); e != nil {
		t.Fatal(e)
	}
	check(false, append(args, "--", "a b")...)
	syscall.Flock(int(l.Fd()), syscall.LOCK_UN)
	write("local/payload/data", "bad")
	check(false, append(args, "--", "a b")...)
	b, _ = os.ReadFile(base + "/test/calls")
	if strings.TrimSpace(string(b)) != "restore-plan test" {
		t.Fatal("unexpected application")
	}
}
