package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func ident(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func lit(s string) string {
	return "E'" + strings.NewReplacer("\\", "\\\\", "'", "''").Replace(s) + "'"
}
func valid(s string) bool { return s != "" && len(s) <= 63 && !strings.ContainsAny(s, "\x00\n\r") }
func database(s string) bool {
	return valid(s) && !strings.Contains(s, "=") && !strings.HasPrefix(s, "postgres://") && !strings.HasPrefix(s, "postgresql://")
}

// Send SQL on stdin. Never expose password-bearing ALTER ROLE in argv or logs.
func sql(db, stmt string) (string, error) {
	if !database(db) {
		return "", errors.New("invalid database name")
	}
	cmd := command("psql", "-XAtqw", "--set=ON_ERROR_STOP=1", "--set=VERBOSITY=verbose", "--dbname="+db)
	cmd.Stdin = strings.NewReader(stmt + "\n")
	b, e := cmd.Output()
	if e != nil {
		var failure *exec.ExitError
		state := ""
		if errors.As(e, &failure) {
			state = string(regexp.MustCompile(`(?:ERROR|FATAL|PANIC):\s+[0-9A-Z]{5}:`).Find(failure.Stderr))
		}
		return "", fmt.Errorf("SQL failed on %q %s %w", db, state, e)
	}
	return strings.TrimSuffix(string(b), "\n"), nil
}

type dump struct {
	RoleSettings                                      map[string][]string `json:"role_settings"`
	ConnectionLimit                                   *int                `json:"connection_limit"`
	Tablespace                                        string
	Encoding, Collate, Ctype, Provider, Locale, Rules string
	Database, File, Owner                             string
	ACL                                               []privilege
	Settings                                          []string
	Temp                                              string `json:"-"`
	Old                                               string `json:"rollback,omitempty"`
}

func (d dump) createSQL() (string, error) {
	q := "CREATE DATABASE " + ident(d.Temp) + " TEMPLATE template0 OWNER " + ident(d.Owner)
	if d.ConnectionLimit != nil {
		if *d.ConnectionLimit < -1 {
			return "", errors.New("invalid database connection limit")
		}
		q += " CONNECTION LIMIT " + strconv.Itoa(*d.ConnectionLimit)
	}
	if d.Tablespace != "" {
		if !valid(d.Tablespace) {
			return "", errors.New("invalid default tablespace")
		}
		q += " TABLESPACE " + ident(d.Tablespace)
	}
	if d.Encoding != "" {
		q += " ENCODING " + lit(d.Encoding) + " LC_COLLATE " + lit(d.Collate) + " LC_CTYPE " + lit(d.Ctype)
		switch d.Provider {
		case "":
		case "c":
			q += " LOCALE_PROVIDER libc"
		case "i":
			q += " LOCALE_PROVIDER icu ICU_LOCALE " + lit(d.Locale)
			if d.Rules != "" {
				q += " ICU_RULES " + lit(d.Rules)
			}
		case "b":
			q += " LOCALE_PROVIDER builtin BUILTIN_LOCALE " + lit(d.Locale)
		default:
			return "", errors.New("unsupported database locale provider")
		}
	}
	return q + ";", nil
}

type privilege struct {
	Role      *string
	Privilege string
	Grantable bool
}

func (d dump) metadata() (string, error) {
	var q strings.Builder
	if d.ACL != nil {
		fmt.Fprintf(&q, "REVOKE ALL ON DATABASE %s FROM PUBLIC, %s;\n", ident(d.Temp), ident(d.Owner))
		for _, grant := range d.ACL {
			role := "PUBLIC"
			if grant.Role != nil {
				if !valid(*grant.Role) {
					return "", errors.New("invalid database grantee")
				}
				role = ident(*grant.Role)
			}
			switch grant.Privilege {
			case "CONNECT", "CREATE", "TEMPORARY":
			default:
				return "", errors.New("invalid database privilege")
			}
			fmt.Fprintf(&q, "GRANT %s ON DATABASE %s TO %s", grant.Privilege, ident(d.Temp), role)
			if grant.Grantable {
				q.WriteString(" WITH GRANT OPTION")
			}
			q.WriteString(";\n")
		}
	}
	settings := func(prefix string, values []string) error {
		for _, s := range values {
			k, v, ok := strings.Cut(s, "=")
			if !ok || !valid(k) {
				return errors.New("invalid database setting")
			}
			// A quoted SQL string would turn a search path into a single
			// schema. Let PostgreSQL parse the original configuration value.
			if k == "search_path" || k == "temp_tablespaces" || k == "session_preload_libraries" || k == "local_preload_libraries" {
				fmt.Fprintf(&q, "SELECT pg_catalog.set_config(%s,%s,true);\n%s SET %s FROM CURRENT;\n", lit(k), lit(v), prefix, ident(k))
			} else {
				fmt.Fprintf(&q, "%s SET %s TO %s;\n", prefix, ident(k), lit(v))
			}
		}
		return nil
	}
	if e := settings("ALTER DATABASE "+ident(d.Temp), d.Settings); e != nil {
		return "", e
	}
	for role, values := range d.RoleSettings {
		if !valid(role) {
			return "", errors.New("invalid role for database settings")
		}
		if e := settings("ALTER ROLE "+ident(role)+" IN DATABASE "+ident(d.Temp), values); e != nil {
			return "", e
		}
	}
	return q.String(), nil
}

type index struct {
	Format     string
	DumpFormat string `json:"dump_format"`
	Databases  []dump
}

func (r *recovery) readIndex() (index, error) {
	var idx index
	b, e := os.ReadFile(filepath.Join(r.payload, "databases.json"))
	if e != nil {
		return idx, e
	}
	if json.Unmarshal(b, &idx) != nil || idx.Format != "backmaster-postgres-logical-v1" || len(idx.Databases) == 0 {
		return idx, errors.New("invalid logical index")
	}
	if idx.DumpFormat == "" {
		idx.DumpFormat = "custom"
	}
	ext := map[string]string{"custom": ".dump", "plain": ".sql"}[idx.DumpFormat]
	if ext == "" {
		return idx, errors.New("invalid dump format")
	}
	names, files := map[string]bool{}, map[string]bool{}
	for _, d := range idx.Databases {
		if !database(d.Database) || d.Database == "template0" || d.Database == "template1" || names[d.Database] || files[d.File] || d.Owner != "" && !valid(d.Owner) || d.File != "databases/"+filepath.Base(d.File) || !strings.HasSuffix(d.File, ext) {
			return idx, errors.New("invalid or duplicate database mapping")
		}
		info, err := os.Lstat(filepath.Join(r.payload, d.File))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return idx, fmt.Errorf("missing dump %q", d.File)
		}
		names[d.Database] = true
		files[d.File] = true
	}
	return idx, nil
}

type dbInfo struct {
	Owner string
	Busy  bool
}

func (r *recovery) logical() error {
	idx, e := r.readIndex()
	if e != nil {
		return e
	}
	selected := map[string]bool{}
	if r.Databases != "" {
		for _, v := range strings.Split(r.Databases, ",") {
			selected[v] = true
		}
	}
	admin := os.Getenv("PGDATABASE")
	if admin == "" {
		admin = "postgres"
	}
	for _, d := range idx.Databases {
		if d.Database == admin {
			admin = "template1"
		}
	}
	if r.verb == "restore-check" {
		b, e := os.ReadFile(filepath.Join(r.work, "applied.json"))
		if e != nil {
			return e
		}
		var applied []dump
		if e = json.Unmarshal(b, &applied); e != nil {
			return e
		}
		for _, d := range applied {
			if _, e = sql(d.Database, "SELECT 1;"); e != nil {
				return e
			}
		}
		for _, d := range applied {
			if d.Old != "" && r.Rollback == "discard" {
				if _, e = sql(admin, "DROP DATABASE "+ident(d.Old)+";"); e != nil {
					return e
				}
			}
		}
		return nil
	}
	out, e := sql(admin, `SELECT json_object_agg(datname,json_build_object('owner',pg_get_userbyid(datdba),'busy',EXISTS(SELECT FROM pg_stat_activity WHERE datid=d.oid AND pid<>pg_backend_pid()))) FROM pg_database d;`)
	if e != nil {
		return e
	}
	var existing map[string]dbInfo
	if e = json.Unmarshal([]byte(out), &existing); e != nil {
		return e
	}
	var todo []dump
	for i, d := range idx.Databases {
		d.Old = ""
		if r.Databases != "" && !selected[d.Database] {
			continue
		}
		delete(selected, d.Database)
		suffix := r.id + "_" + strconv.Itoa(i)
		prev, exists := existing[d.Database]
		if exists {
			switch r.DatabasePolicy {
			case "skip":
				fmt.Fprintf(os.Stderr, "skip database=%q\n", d.Database)
				continue
			case "reject":
				return fmt.Errorf("database %q exists, use --overwrite", d.Database)
			}
			if prev.Busy && r.Connections != "terminate" {
				return fmt.Errorf("database %q has active connections", d.Database)
			}
			d.Old = "bm_old_" + suffix
		}
		if d.Owner == "" {
			d.Owner = prev.Owner
			if d.Owner == "" {
				d.Owner = os.Getenv("PGUSER")
			}
			fmt.Fprintf(os.Stderr, "legacy database=%q fallback_owner=%q\n", d.Database, d.Owner)
		}
		d.Temp = "bm_new_" + suffix
		if _, e = d.createSQL(); e != nil {
			return e
		}
		if _, e = d.metadata(); e != nil {
			return e
		}
		if _, ok := existing[d.Temp]; ok {
			return errors.New("temporary database collision")
		}
		if _, ok := existing[d.Old]; ok {
			return errors.New("rollback database collision")
		}
		if idx.DumpFormat == "custom" {
			cmd := command("pg_restore", "--list", filepath.Join(r.payload, d.File))
			cmd.Stdout = io.Discard
			if e = cmd.Run(); e != nil {
				return fmt.Errorf("unreadable dump %q: %w", d.File, e)
			}
		}
		if e = r.record("database=%q owner=%q temporary=%s rollback=%s", d.Database, d.Owner, d.Temp, d.Old); e != nil {
			return e
		}
		todo = append(todo, d)
	}
	if len(selected) != 0 {
		return errors.New("requested database missing from backup")
	}
	if len(todo) > 0 && r.Globals != "skip" {
		if e = r.globals(admin); e != nil {
			return e
		}
	}
	if r.verb == "restore-plan" {
		return nil
	}
	var swap strings.Builder
	swap.WriteString("BEGIN;\n")
	for _, d := range todo {
		create, _ := d.createSQL()
		if _, e = sql(admin, create); e != nil {
			return e
		}
		path := filepath.Join(r.payload, d.File)
		cmd := command("pg_restore", "--exit-on-error", "--no-password", "--dbname="+d.Temp, path)
		if idx.DumpFormat == "plain" {
			cmd = command("psql", "-Xqw", "--set=ON_ERROR_STOP=1", "--dbname="+d.Temp, "--file="+path)
		}
		if e = cmd.Run(); e != nil {
			return fmt.Errorf("restore failed for %q into %s: %w", d.Database, d.Temp, e)
		}
		if _, e = sql(d.Temp, "SELECT 1;"); e != nil {
			return e
		}
		if metadata, _ := d.metadata(); metadata != "" {
			if _, e = sql(admin, "BEGIN;\n"+metadata+"COMMIT;"); e != nil {
				return e
			}
		}
		if d.Old != "" {
			if r.Connections == "terminate" {
				fmt.Fprintf(&swap, "SELECT pg_terminate_backend(pid,5000) FROM pg_stat_activity WHERE datname=%s AND backend_type='client backend';\n", lit(d.Database))
			}
			fmt.Fprintf(&swap, "ALTER DATABASE %s RENAME TO %s;\n", ident(d.Database), ident(d.Old))
		}
		fmt.Fprintf(&swap, "ALTER DATABASE %s RENAME TO %s;\n", ident(d.Temp), ident(d.Database))
	}
	swap.WriteString("COMMIT;")
	if _, e = sql(admin, swap.String()); e != nil {
		return fmt.Errorf("database promotion failed: %w", e)
	}
	b, e := json.Marshal(todo)
	if e != nil {
		return e
	}
	return os.WriteFile(filepath.Join(r.work, "applied.json"), b, 0600)
}
