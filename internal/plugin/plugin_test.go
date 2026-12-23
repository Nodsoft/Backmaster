package plugin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/observability"
)

func TestClient(t *testing.T) {
	t.Setenv("UNRELATED_SECRET", "hidden")
	path := filepath.Join(t.TempDir(), "plugin")
	var log, stdout strings.Builder
	c := Client{Config: &config.Instance{Env: map[string]string{"DRIVER_EXEC": path, "EXPORTER_EXEC": path, "DRIVER_CONFIG": "/driver", "CONSUL_HTTP_TOKEN": "hidden", "CONSUL_LOCK_KEY": "service/test"}}, Log: observability.Log{Out: &stdout, Err: &log}}
	script := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	script(`test -z "${UNRELATED_SECRET-}"
 test "$DRIVER_CONFIG" = /driver
 test -z "${CONSUL_HTTP_TOKEN-}"
 test "$CONSUL_LOCK_KEY" = service/test
 echo TOKEN=hidden >&2
 case $1 in
 latest-epoch) echo 123;;
 latest-backup) printf '123\texample\n';;
 restore|fetch) test "$BACKUP_NAME" = example;;
 next-serial) echo 7;;
 prepare|publish|retain) test "$BACKUP_NAME" = example;;
 healthcheck) echo https://example.com/?sig=hidden; exit 0;;
 *) exit 2;;
 esac`)
	if name, epoch, e := c.LatestBackup(ctx); name != "example" || epoch != 123 || e != nil {
		t.Fatal(name, epoch, e)
	}
	if c.Fetch(ctx, "example", "dir") != nil || c.Recover(ctx, "restore", "example", "dir", nil) != nil {
		t.Fatal("restore client")
	}
	if n, ok, e := c.Latest(ctx); n != 123 || !ok || e != nil {
		t.Fatal(n, e)
	}
	if n, e := c.Serial(ctx, "2026-01-01"); n != 7 || e != nil {
		t.Fatal(n, e)
	}
	for _, err := range []error{c.Prepare(ctx, "example", "dir"), c.Publish(ctx, "example", "dir"), c.Retain(ctx, "example"), c.Check(ctx, "healthcheck")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(log.String()+stdout.String(), "hidden") {
		t.Fatal("leak")
	}
	if e := c.Check(ctx, "unknown"); Status(e) != 2 {
		t.Fatal(e)
	}
	script("exit 3")
	if _, ok, e := c.Latest(ctx); ok || e != nil {
		t.Fatal(ok, e)
	}
	script("echo malformed")
	if _, _, e := c.Latest(ctx); e == nil {
		t.Fatal("malformed")
	}
	script("printf '%200s' x")
	if _, _, e := c.Latest(ctx); e == nil {
		t.Fatal("oversized")
	}
	script("kill -TERM $$")
	if _, _, e := c.Latest(ctx); Status(e) != 143 {
		t.Fatal(e)
	}
	c.Config.Env["DRIVER_EXEC"] = "/bin/true"
	for reply, expected := range map[string]string{"exit 3": "empty_catalogue", "echo 1": "unhealthy_backup_age", "echo broken": "protocol_error"} {
		script("if [ \"$1\" = healthcheck ]; then exit 2; fi\n" + reply)
		if e := c.Check(ctx, "healthcheck"); Status(e) != 2 || !strings.Contains(e.Error(), expected) {
			t.Fatal(e)
		}
	}
	c.Config.Env["EXPORTER_EXEC"] = "/missing"
	if e := c.Check(ctx, "healthcheck"); Status(e) != 1 || !strings.Contains(e.Error(), "destination_failure") {
		t.Fatal(e)
	}
}
func TestCancelTree(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	dir := t.TempDir()
	cmd := exec.Command("sh", "-c", `(sleep 1; touch leaked) & touch started; wait`)
	cmd.Dir = dir
	if e := Run(ctx, cmd); e != context.DeadlineExceeded {
		t.Fatal(e)
	}
	if _, e := os.Stat(dir + "/started"); e != nil {
		t.Fatal(e)
	}
	time.Sleep(650 * time.Millisecond)
	if _, e := os.Stat(dir + "/leaked"); !os.IsNotExist(e) {
		t.Fatal("grandchild survived cancellation")
	}
	if e := Run(ctx, exec.Command("false")); e != ctx.Err() {
		t.Fatal(e)
	}
	if Status(context.Canceled) != 143 {
		t.Fatal("unexpected cancel status")
	}
}
