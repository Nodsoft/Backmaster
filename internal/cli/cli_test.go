package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestRejectUnexpectedArguments(t *testing.T) {
	for _, args := range [][]string{
		{"run", "prod", "--force", "--dry-run"}, {"run", "prod", "--locked", "--force"},
		{"run", "prod", ""}, {"health"}, {"health", "primary", "standby"},
		{"connectivity", ""}, {"connectivity", "test", "--force"},
		{"check-config", "--all", "other"}, {"--version", "test"}, {"--help", "test"},
	} {
		if r, err := Parse(args); !errors.Is(err, ErrUsage) || r.Force || r.Locked {
			t.Errorf("Parse(%q) = %+v, %v", args, r, err)
		}
	}
}

func FuzzArgs(f *testing.F) {
	f.Add("driver", "test", "wal-archive", "file name")
	f.Fuzz(func(t *testing.T, cmd, id, verb, arg string) {
		r, e := Parse([]string{cmd, id, verb, arg})
		if e == nil && (cmd == "driver" || cmd == "exporter") && (len(r.Args) != 2 || r.Args[0] != verb || r.Args[1] != arg) {
			t.Fatal(r)
		}
	})
}
func TestParse(t *testing.T) {
	for _, in := range []string{"-h", "--help", "--version", "health one", "connectivity one", "driver one x --force", "exporter one get-file a b", "run one", "run one --force", "run one --locked", "check-config --all"} {
		r, e := Parse(strings.Fields(in))
		if e != nil || r.Force != (in == "run one --force") || r.Locked != (in == "run one --locked") {
			t.Error(in, r, e)
		}
	}
	for _, in := range []string{"", "run", "check-config", "bad", "driver instance", "exporter", "run one -x"} {
		if _, e := Parse(strings.Fields(in)); e == nil {
			t.Error(in)
		}
	}
}
