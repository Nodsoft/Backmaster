package cli

import (
	"strings"
	"testing"
)

func TestRestoreDiagnostics(t *testing.T) {
	for _, key := range []string{"RESTORE_SOURCE", "RESTORE_SELECTION", "RESTORE_TARGET_CONFIG", "RESTORE_CONFLICT_POLICY", "RESTORE_DRY_RUN", "RESTORE_KEEP_STAGE", "RESTORE_LOCK_MODE"} {
		env := map[string]string{"RESTORE_SELECTION": "latest"}
		env[key] = "invalid"
		if _, e := (Restore{}).Resolve(env); e == nil || !strings.Contains(e.Error(), key) {
			t.Errorf("%s: %v", key, e)
		}
	}
}

func TestReplacementNeedsExplicitFlag(t *testing.T) {
	env := map[string]string{"RESTORE_CONFLICT_POLICY": "replace"}
	for _, args := range [][]string{nil, {"--dry-run"}, {"--overwrite"}, {"--conflict", "replace"}, {"--conflict", "reject"}} {
		req, err := Parse(append([]string{"restore", "test", "--latest"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		_, err = req.Restore.Resolve(env)
		if (err != nil) != (len(args) == 0) {
			t.Errorf("args %v: %v", args, err)
		}
	}
}

func TestRestorePolicy(t *testing.T) {
	for _, s := range [][]string{{}, {"--latest", "name"}, {"--local", "/tmp/x", "name"}, {"../x"}, {"--target", "a", "--target-config", "/tmp/c"}, {"--latest", "--offline"}, {"--latest", "--keep-stage", "--no-keep-stage"}, {"--local", ""}, {"--local"}, {"--latest", "--lock-mode", "bad"}, {"--latest", "--conflict", "bad"}, {"--remote", "--remote"}, {"--", ""}} {
		r, e := Parse(append([]string{"restore", "test"}, s...))
		if e == nil {
			_, e = r.Restore.Resolve(nil)
		}
		if e == nil {
			t.Errorf("accepted %q", s)
		}
	}
	r, e := Parse([]string{"restore", "test", "--target", "other", "--overwrite", "--local", "/tmp/x", "--offline", "--dry-run", "--keep-stage", "--", "--roles=merge", "a b"})
	if e != nil {
		t.Fatal(e)
	}
	p, e := r.Restore.Resolve(map[string]string{"RESTORE_CONFLICT_POLICY": "reject", "RESTORE_TARGET_CONFIG": "/old"})
	if e != nil || p.Conflict != "replace" || p.Keep != "always" || p.Target != "other" || p.Lock != "offline" || p.Dry != "true" || p.DriverArgs[1] != "a b" {
		t.Fatal(p, e)
	}
	for _, s := range [][]string{{"name"}, {"--latest", "--remote", "--no-keep-stage"}, {"--target-config", "/x", "--conflict", "reject", "--lock-mode", "consul"}, {"--locked", "--latest"}} {
		r, e = Parse(append([]string{"restore", "test"}, s...))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = r.Restore.Resolve(map[string]string{"RESTORE_SELECTION": "latest"}); e != nil {
			t.Fatal(e)
		}
	}
}
