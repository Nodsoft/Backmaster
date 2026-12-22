package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestAssignments(t *testing.T) {
	for _, k := range []string{"BASH_ENV", "ENV", "SHELLOPTS", "BASHOPTS", "LD_PRELOAD", "LD_AUDIT"} {
		if _, err := parse(strings.NewReader(k + "=sensitive")); err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("unsafe startup setting %s", k)
		}
	}
	for in, want := range map[string]string{
		"A=abc#def": "abc#def", " A='a b # $1'  # note": "a b # $1", `A="bar \"a\" \\ \$"`: `bar "a" \ $`,
		`A=two\ words`: "two words", "A=1\r\nA=\n": "", "A= # ignored": "", `A="x\ny"`: `x\ny`,
	} {
		m, e := parse(strings.NewReader(in))
		if e != nil || m["A"] != want {
			t.Errorf("%q: %v %v", in, m, e)
		}
	}
	for _, in := range []string{"A=$(touch x)", "A=foo a", "A=$OTHER", "export B=a", "A=foo;id", "A=bad>path", "A='unclosed", "A=~", "a-b=b", "A=\x00", "A=\\", "A=\"$(id)\"", "A=foo\n. /tmp/file", "A=a&b", "A=`cmd`", "A=a{b,c}"} {
		if _, e := parse(strings.NewReader(in)); e == nil {
			t.Errorf("accepted %q", in)
		}
	}
}
func FuzzAssignments(f *testing.F) {
	f.Add("A='hello world'")
	f.Add("abc=$HOME")
	f.Fuzz(func(t *testing.T, s string) {
		m, e := parse(strings.NewReader(s))
		if e == nil {
			for k, v := range m {
				if !key.MatchString(k) || strings.ContainsRune(v, 0) {
					t.Fatal("invalid environment")
				}
			}
		}
	})
}
func TestInstance(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"instances.d", "drivers/pg", "exporters/store"} {
		if e := os.MkdirAll(filepath.Join(dir, p), 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{"drivers/pg/driver", "exporters/store/exporter"} {
		if e := os.WriteFile(filepath.Join(dir, p), nil, 0700); e != nil {
			t.Fatal(e)
		}
	}
	load := func(extra string) (*Instance, error) {
		if e := os.WriteFile(filepath.Join(dir, "instances.d", "test.env"), []byte("INSTANCE_NAME=test\nDRIVER=pg\nEXPORTER=store\nNODE_NAME=one\n"+extra), 0600); e != nil {
			t.Fatal(e)
		}
		return Load(dir, dir, "test")
	}
	c, e := load("")
	if e != nil || c.MaxAge != 82800 || c.Level != 0 || c.State != "/var/lib/backmaster/test" || c.LockKey != "service/backmaster/test" {
		t.Fatal(c, e)
	}
	for format, levels := range map[string][]int{"files": {0, 0, 0}, "zip": {6, 0, 9}, "tar.gz": {6, 1, 9}, "tar.xz": {6, 0, 9}, "tar.zst": {3, 1, 19}} {
		prefix := "BACKUP_ARCHIVE_FORMAT=" + format + "\n"
		if c, e = load(prefix); e != nil || c.Level != levels[0] {
			t.Fatal(format, e)
		}
		for n := levels[1] - 1; n <= levels[2]+1; n++ {
			_, e = load(prefix + "BACKUP_ARCHIVE_COMPRESSION_LEVEL=" + strconv.Itoa(n))
			if (e == nil) != (n >= levels[1] && n <= levels[2]) {
				t.Fatal(format, n, e)
			}
		}
	}
	for _, bad := range []string{"INSTANCE_NAME=x", "DRIVER=../", "NODE_NAME=", "EXPORTER=missing", "MAX_AGE_SECONDS=-1", "CONSUL_LOCK_TIMEOUT=bad", "BACKUP_NAME_MODE=random", "BACKUP_NAME_SUFFIX_MODE=custom", "BACKUP_NAME_SUFFIX_MODE=bad", "BACKUP_ARCHIVE_FORMAT=bad", "BACKUP_ARCHIVE_COMPRESSION_LEVEL=00", "BACKUP_NAME_SUFFIX_MODE=custom\nBACKUP_NAME_SUFFIX_VALUE=../oops"} {
		if _, e = load(bad); e == nil {
			t.Error(bad)
		}
	}
	if os.Geteuid() != 0 {
		// Other users may execute, but the owner (this test process) cannot.
		if err := os.Chmod(filepath.Join(dir, "exporters/store/exporter"), 0641); err != nil {
			t.Fatal(err)
		}
		if _, err := load(""); err == nil {
			t.Fatal("inaccessible exporter passed validation")
		}
	}
	if _, e = Load(dir, dir, "../test"); e == nil {
		t.Error("traversal")
	}
}
