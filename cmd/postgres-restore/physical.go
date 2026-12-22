package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/Nodsoft/Backmaster/internal/archive"
)

type location struct{ Path, Previous, Temp, OID string }

var tablespaceID = regexp.MustCompile("^[0-9]+$")

func overlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func (r *recovery) destination(path, oid string) (location, error) {
	loc := location{Path: path, OID: oid}
	if !safePath(path) || overlap(path, r.work) {
		return loc, errors.New("unsafe or missing physical destination")
	}
	parent := filepath.Dir(path)
	real, e := filepath.EvalSymlinks(parent)
	if e != nil || real != parent {
		return loc, fmt.Errorf("unsafe destination parent %q", parent)
	}
	info, e := os.Lstat(path)
	if e == nil {
		if !info.IsDir() {
			return loc, errors.New("expected real destination directory")
		}
		if int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
			return loc, errors.New("run restore as the owner of the destination")
		}
		files, e := os.ReadDir(path)
		if e != nil {
			return loc, e
		}
		if len(files) > 0 {
			if !r.Replace {
				return loc, fmt.Errorf("nonempty directory %q requires --overwrite", path)
			}
			if oid == "" {
				if _, e = os.Lstat(filepath.Join(path, "postmaster.pid")); !os.IsNotExist(e) {
					return loc, errors.New("stop PostgreSQL before restoring")
				}
				for _, key := range []string{"PG_VERSION", "global/pg_control"} {
					if info, e := os.Lstat(filepath.Join(path, key)); e != nil || !info.Mode().IsRegular() {
						return loc, errors.New("refusing to replace unrecognized PGDATA")
					}
				}
			} else {
				return loc, errors.New("map physical tablespaces to fresh directories")
			}
		}
		loc.Previous = path + ".previous-" + r.id
	} else if !os.IsNotExist(e) {
		return loc, e
	}
	return loc, r.record("destination=%q rollback=%q", path, loc.Previous)
}

func (r *recovery) physical(ctx context.Context) error {
	if os.Geteuid() == 0 {
		return errors.New("run physical recovery as the PostgreSQL service account")
	}
	if r.Rollback == "discard" {
		return errors.New("physical recovery requires rollback=keep until manual startup is verified")
	}
	if r.Databases != "" {
		return errors.New("physical restore cannot filter databases")
	}
	state := filepath.Join(r.work, "physical.json")
	if r.verb == "restore-check" {
		var paths []location
		b, e := os.ReadFile(state)
		if e != nil {
			return e
		}
		if e = json.Unmarshal(b, &paths); e != nil {
			return e
		}
		for _, key := range []string{"PG_VERSION", "global/pg_control", "pg_wal"} {
			if _, e = os.Stat(filepath.Join(r.Data, key)); e != nil {
				return e
			}
		}
		return nil
	}
	if r.verb == "restore" {
		var paths []location
		b, e := os.ReadFile(state)
		if e != nil {
			return e
		}
		if e = json.Unmarshal(b, &paths); e != nil {
			return e
		}
		if len(paths) == 0 || paths[len(paths)-1].Path != r.Data {
			return errors.New("physical target changed")
		}
		for _, l := range paths {
			now, e := r.destination(l.Path, l.OID)
			if e != nil {
				return e
			}
			if now.Previous != l.Previous {
				return errors.New("destination changed")
			}
		}
		return r.promote(paths)
	}
	base, e := r.destination(r.Data, "")
	if e != nil {
		return e
	}
	files, e := os.ReadDir(r.payload)
	if e != nil {
		return e
	}
	parts := map[string]string{}
	for _, f := range files {
		if f.Name() == "backup_manifest" {
			continue
		}
		name, suffix, ok := strings.Cut(f.Name(), ".")
		if !ok || parts[name] != "" || name != "base" && name != "pg_wal" && !tablespaceID.MatchString(name) || !strings.HasPrefix(suffix, "tar") {
			return fmt.Errorf("unexpected physical file %q", f.Name())
		}
		parts[name] = suffix
	}
	var paths []location
	var created []string
	keep := false
	defer func() {
		if !keep {
			for _, d := range created {
				os.RemoveAll(d)
			}
		}
	}()
	extract := func(name string, loc *location) error {
		dir := r.work
		if os.Getenv("RESTORE_DRY_RUN") != "true" {
			dir = filepath.Dir(loc.Path)
		}
		tmp, err := os.MkdirTemp(dir, ".pg-restore-")
		if err != nil {
			return err
		}
		loc.Temp = tmp
		created = append(created, tmp)
		suffix := parts[name]
		delete(parts, name)
		return archive.Extract(ctx, filepath.Join(r.payload, name+"."+suffix), suffix, tmp)
	}
	if e = extract("base", &base); e != nil {
		return fmt.Errorf("base: %w", e)
	}
	wal := filepath.Join(base.Temp, "pg_wal")
	if e = os.MkdirAll(wal, 0700); e != nil {
		return e
	}
	if e = archive.Extract(ctx, filepath.Join(r.payload, "pg_wal."+parts["pg_wal"]), parts["pg_wal"], wal); e != nil {
		return fmt.Errorf("WAL: %w", e)
	}
	delete(parts, "pg_wal")
	mapping := filepath.Join(base.Temp, "tablespace_map")
	data, e := os.ReadFile(mapping)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	var mapped strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		oid, old, ok := strings.Cut(line, " ")
		if !ok || !tablespaceID.MatchString(oid) || parts[oid] == "" {
			return errors.New("invalid tablespace_map")
		}
		loc, e := r.destination(r.location(old), oid)
		if e != nil {
			return e
		}
		if overlap(loc.Path, base.Path) {
			return errors.New("overlapping destinations")
		}
		for _, p := range paths {
			if overlap(p.Path, loc.Path) {
				return errors.New("overlapping tablespaces")
			}
		}
		if e = extract(oid, &loc); e != nil {
			return e
		}
		paths = append(paths, loc)
		if e = os.Symlink(loc.Temp, filepath.Join(base.Temp, "pg_tblspc", oid)); e != nil {
			return e
		}
		fmt.Fprintf(&mapped, "%s %s\n", oid, loc.Path)
	}
	if len(parts) != 0 {
		return errors.New("unmapped tablespace")
	}
	verify := command("pg_verifybackup", "--manifest-path="+filepath.Join(r.payload, "backup_manifest"), base.Temp)
	verify.Stderr = os.Stderr
	if e = verify.Run(); e != nil {
		return fmt.Errorf("pg_verifybackup: %w", e)
	}
	for _, l := range paths {
		if e = os.Remove(filepath.Join(base.Temp, "pg_tblspc", l.OID)); e != nil {
			return e
		}
	}
	if mapped.Len() > 0 {
		if e = os.WriteFile(mapping, []byte(mapped.String()), 0600); e != nil {
			return e
		}
	}
	paths = append(paths, base)
	b, e := json.Marshal(paths)
	if e != nil {
		return e
	}
	if e = os.WriteFile(state, b, 0600); e != nil {
		return e
	}
	keep = os.Getenv("RESTORE_DRY_RUN") == "false"
	return nil
}

// Each rename is on a single filesystem. Roll back earlier tablespaces if
// another rename fails, and leave the intent journal for interrupted runs.
func (r *recovery) promote(paths []location) (err error) {
	type rename struct{ from, to string }
	var completed []rename
	defer func() {
		if err != nil {
			for i := len(completed) - 1; i >= 0; i-- {
				step := completed[i]
				err = errors.Join(err, move(step.to, step.from))
			}
		}
	}()
	for _, l := range paths {
		for _, step := range []rename{{l.Path, l.Previous}, {l.Temp, l.Path}} {
			if step.to == "" {
				continue
			}
			if err = r.record("move from=%q to=%q", step.from, step.to); err != nil {
				return err
			}
			if err = move(step.from, step.to); err != nil {
				return err
			}
			completed = append(completed, step)
		}
	}
	return r.record("PGDATA ready for manual startup")
}
