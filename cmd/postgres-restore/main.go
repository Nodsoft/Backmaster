// postgres-restore is private to the PostgreSQL executable driver.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

type options struct {
	Mode, Databases, DatabasePolicy, Globals, Roles, Spaces, Shared, Data, Startup, Rollback, Connections string
	Mapping                                                                                               map[string]string
	Replace                                                                                               bool
}

func parse(args []string) (o options, err error) {
	f := flag.NewFlagSet("postgres restore", flag.ContinueOnError)
	o.Replace = os.Getenv("RESTORE_CONFLICT_POLICY") == "replace"
	type choice struct {
		ptr    *string
		values string
	}
	var choices []choice
	opt := func(p *string, name, key, def, values string) {
		if v := os.Getenv("PG_RESTORE_" + key); v != "" {
			def = v
		}
		f.StringVar(p, name, def, values)
		if values != "" {
			choices = append(choices, choice{p, values})
		}
	}
	db := "reject"
	if o.Replace {
		db = "replace"
	}
	opt(&o.Mode, "mode", "MODE", "auto", "auto logical physical")
	opt(&o.Databases, "databases", "DATABASES", "", "")
	opt(&o.DatabasePolicy, "database-policy", "DATABASE_POLICY", db, "reject replace skip")
	opt(&o.Globals, "globals", "GLOBALS", "reconcile", "restore skip reconcile")
	opt(&o.Roles, "roles", "ROLES", "mirror", "preserve create merge mirror")
	opt(&o.Spaces, "tablespaces", "TABLESPACES", "relocate", "preserve create reconcile relocate")
	opt(&o.Shared, "shared-tablespaces", "SHARED_TABLESPACES", "preserve", "preserve reject")
	opt(&o.Data, "pgdata", "PGDATA", "", "")
	opt(&o.Startup, "startup", "STARTUP", "manual", "manual")
	opt(&o.Rollback, "rollback", "ROLLBACK", "keep", "keep discard")
	opt(&o.Connections, "connections", "CONNECTIONS", "reject", "reject terminate")
	var mapping string
	opt(&mapping, "tablespace-map", "TABLESPACE_MAP", "{}", "")
	if err = f.Parse(args); err != nil {
		return
	}
	if f.NArg() != 0 {
		return o, errors.New("unexpected PostgreSQL restore argument")
	}
	for _, c := range choices {
		if *c.ptr == "" || strings.ContainsAny(*c.ptr, " \t\r\n") || !strings.Contains(" "+c.values+" ", " "+*c.ptr+" ") {
			return o, fmt.Errorf("unsupported policy %q (supported: %s)", *c.ptr, c.values)
		}
	}
	if !o.Replace && (o.DatabasePolicy == "replace" || o.Connections == "terminate" || o.Rollback == "discard") {
		return o, errors.New("destructive policies require --overwrite")
	}
	if json.Unmarshal([]byte(mapping), &o.Mapping) != nil || o.Mapping == nil {
		return o, errors.New("expected tablespace map JSON object")
	}
	for old, newPath := range o.Mapping {
		if !safePath(old) || !safePath(newPath) {
			return o, errors.New("invalid tablespace mapping")
		}
	}
	return
}
func safePath(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && p != "/" && !strings.ContainsAny(p, "\x00\r\n")
}
func (o options) location(path string) string {
	if v, ok := o.Mapping[path]; ok {
		return v
	}
	return path
}

type recovery struct {
	options
	payload, work, id, verb string
	journal                 *os.File
}

func (r *recovery) record(format string, args ...any) error {
	line := fmt.Sprintf(format, args...)
	fmt.Fprintln(os.Stderr, line)
	if r.journal == nil {
		return nil
	}
	if _, err := fmt.Fprintln(r.journal, line); err != nil {
		return err
	}
	return r.journal.Sync()
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "postgres restore:", err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) < 2 {
		return errors.New("missing phase or payload")
	}
	o, e := parse(args[2:])
	if e != nil {
		return e
	}
	r := recovery{options: o, verb: args[0], payload: args[1], work: os.Getenv("RESTORE_WORKSPACE")}
	if !safePath(r.work) || !safePath(r.payload) || !strings.HasPrefix(r.payload, r.work+"/") {
		return errors.New("expected private restore workspace")
	}
	r.id = strings.TrimPrefix(filepath.Base(r.work), ".restore-")
	if r.verb == "restore" {
		if os.Getenv("RESTORE_DRY_RUN") != "false" {
			return errors.New("application not authorized")
		}
		path := r.work + ".journal"
		r.journal, e = os.OpenFile(path, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer r.journal.Close()
		if e = r.record("journal=%s backup=%s", path, os.Getenv("BACKUP_NAME")); e != nil {
			return e
		}
	}
	_, e = os.Stat(filepath.Join(r.payload, "databases.json"))
	logical := e == nil
	if logical && r.Mode == "physical" || !logical && r.Mode == "logical" {
		return errors.New("backup mode mismatch")
	}
	if logical {
		e = r.logical()
	} else {
		e = r.physical(context.Background())
	}
	if e == nil && r.verb == "restore-check" {
		e = os.Remove(r.work + ".journal")
	}
	return e
}

func move(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
func command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	// Remain in the process group supervised by the Go core.
	return cmd
}
