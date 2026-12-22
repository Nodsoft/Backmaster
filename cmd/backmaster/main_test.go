package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BACKMASTER_CONFIG_ROOT", dir)
	t.Setenv("BACKMASTER_INSTALL_ROOT", dir)
	for _, p := range []string{"instances.d", "drivers/test", "exporters/test"} {
		if e := os.MkdirAll(filepath.Join(dir, p), 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{"drivers/test/driver", "exporters/test/exporter"} {
		if e := os.Symlink("/bin/true", filepath.Join(dir, p)); e != nil {
			t.Fatal(e)
		}
	}
	if run([]string{"check-config", "--all"}) != 1 {
		t.Fatal("empty config root")
	}
	if e := os.WriteFile(dir+"/instances.d/test.env", []byte("INSTANCE_NAME=test\nDRIVER=test\nEXPORTER=test\nNODE_NAME=one\nSTAGING_ROOT="+dir), 0600); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{{"--version"}, {"--help"}, {"check-config", "--all"}, {"health", "test"}, {"connectivity", "test"}, {"check-config", "test"}} {
		if run(args) != 0 {
			t.Error(args)
		}
	}
	for _, args := range [][]string{{"bad"}, {"run", "test", "--other"}, {"check-config", "missing"}, {"health", "missing"}} {
		if run(args) == 0 {
			t.Error(args)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "test", "incomplete.ready"), 0700); err != nil {
		t.Fatal(err)
	}
	if run([]string{"health", "test"}) == 0 {
		t.Error("invalid stage reported as healthy")
	}
	t.Setenv("PATH", dir)
	if run([]string{"run", "test"}) == 0 {
		t.Fatal("missing consul")
	}
}
