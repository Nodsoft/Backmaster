package orchestrator

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Nodsoft/Backmaster/internal/cli"
	"github.com/Nodsoft/Backmaster/internal/manifest"
	"github.com/Nodsoft/Backmaster/internal/observability"
)

type retriever struct {
	calls []string
	fail  string
}

func (f *retriever) add(v string) error {
	f.calls = append(f.calls, v)
	if v == f.fail {
		return errors.New(v)
	}
	return nil
}
func (f *retriever) LatestBackup(context.Context) (string, int64, error) {
	return "backup", 4, f.add("latest")
}
func (f *retriever) Fetch(context.Context, string, string) error                 { return f.add("fetch") }
func (f *retriever) Recover(_ context.Context, v, _, _ string, _ []string) error { return f.add(v) }
func TestRestoreOrder(t *testing.T) {
	for _, c := range []struct {
		fail, expected string
		local, dry     bool
	}{
		{"", "latest fetch verify restore-plan restore restore-check", false, false}, {"", "local verify restore-plan", true, true},
		{"latest", "latest", false, false}, {"fetch", "latest fetch", false, false}, {"verify", "local verify", true, false},
		{"restore-plan", "local verify restore-plan", true, false}, {"restore", "local verify restore-plan restore", true, false}, {"restore-check", "local verify restore-plan restore restore-check", true, false}} {
		f := &retriever{fail: c.fail}
		p := cli.Restore{Source: "remote", Selection: "latest", Keep: "failure"}
		if c.local {
			p.Source = "dir"
			p.Selection = ""
		}
		if c.dry {
			p.Dry = "true"
		}
		j := RestoreJob{Policy: p, Parent: t.TempDir(), Exporter: f, Driver: f, Env: map[string]string{}, Log: observability.Log{Out: io.Discard, Err: io.Discard},
			Import: func(context.Context, string, string) error { return f.add("local") },
			Open: func(context.Context, string, string, int64) (manifest.Manifest, string, error) {
				return manifest.Manifest{Name: "backup"}, "payload", f.add("verify")
			}}
		e := j.Locked(t.Context())
		if (e == nil) != (c.fail == "") || strings.Join(f.calls, " ") != c.expected {
			t.Fatal(c, e, f.calls)
		}
		files, _ := os.ReadDir(j.Parent)
		if (len(files) == 0) != (e == nil) {
			t.Fatal(files)
		}
	}
}
