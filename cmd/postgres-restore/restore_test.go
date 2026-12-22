package main

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}
func TestOptions(t *testing.T) {
	t.Setenv("PG_RESTORE_ROLES", "preserve")
	t.Setenv("RESTORE_CONFLICT_POLICY", "reject")
	o, e := parse([]string{"--roles=merge", "--tablespace-map", `{"/src":"/dst"}`})
	if e != nil || o.Roles != "merge" || o.location("/src") != "/dst" || o.location("/x") != "/x" {
		t.Fatal(o, e)
	}
	for _, a := range []string{"--startup=automatic", "--bogus", "--shared-tablespaces=migrate", "--tablespace-map=null", "--tablespace-map={\"/x\":\"../bad\"}", "--rollback=discard", "--connections=terminate", "--database-policy=replace", "foo"} {
		if _, e = parse([]string{a}); e == nil {
			t.Error(a)
		}
	}
	if ident("a\"b") != "\"a\"\"b\"" || database("host=other") || database("postgresql://test") || valid(strings.Repeat("x", 64)) {
		t.Fatal("unsafe name")
	}
}

const sample = `
\restrict ABC
SET client_encoding='UTF8';
CREATE ROLE "odd role";
ALTER ROLE "odd role" WITH LOGIN;
ALTER ROLE "odd role" SET work_mem TO '64MB';
CREATE ROLE member;
GRANT "odd role" TO member;
COMMENT ON ROLE member IS 'contains ; and quotes '' here';
CREATE TABLESPACE ts OWNER member LOCATION '/old';
ALTER TABLESPACE ts SET (random_page_cost=2);
GRANT CREATE ON TABLESPACE ts TO "odd role";
\unrestrict ABC
`

func TestGlobals(t *testing.T) {
	t.Setenv("RESTORE_CONFLICT_POLICY", "replace")
	o, e := parse(nil)
	if e != nil {
		t.Fatal(e)
	}
	r := recovery{options: o, id: "42"}
	c := catalog{Roles: map[string]liveRole{"odd role": {Parents: []string{"extra"}}}, Spaces: map[string]space{"ts": {Owner: "user", Options: []string{"seq_page_cost=2"}, Location: "/old", Grantees: []string{"extra", "user"}, Users: []string{"other"}}}}
	for _, test := range []struct{ roles, spaces, want, absent string }{
		{"mirror", "relocate", "RESET ALL", "RENAME TO"},
		{"mirror", "reconcile", "REVOKE ALL", "RENAME TO"},
		{"merge", "preserve", "work_mem", "TABLESPACE"},
		{"create", "create", "CREATE ROLE member", "ALTER ROLE"},
		{"preserve", "preserve", "", "CREATE ROLE"},
	} {
		r.Roles = test.roles
		r.Spaces = test.spaces
		result, e := r.reconcile(sample, c)
		s := strings.Join(result, "\n")
		if e != nil || !strings.Contains(s, test.want) || strings.Contains(s, test.absent) {
			t.Fatalf("%+v %v %s", test, e, s)
		}
	}
	r.Roles = "mirror"
	r.Spaces = "relocate"
	r.Mapping = map[string]string{"/old": "/new"}
	steps, e := r.reconcile(sample, c)
	if e != nil || !strings.Contains(strings.Join(steps, " "), "RENAME TO") || !strings.Contains(strings.Join(steps, " "), "GRANT CREATE") {
		t.Fatal(e, steps)
	}
	r.Shared = "reject"
	if _, e = r.reconcile(sample, c); e == nil {
		t.Fatal("shared space")
	}
	r.Replace = false
	for _, s := range []string{sample, "DROP ROLE x;", "bad sql", "CREATE TABLESPACE ts OWNER member LOCATION '/new';", "GRANT SELECT ON t TO x;"} {
		if _, e = r.reconcile(s, c); e == nil {
			t.Error(s)
		}
	}
}
func fixture(t *testing.T) (string, string) {
	dir := t.TempDir()
	work := dir + "/.restore-42"
	p := work + "/input/payload"
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESTORE_WORKSPACE", work)
	t.Setenv("RESTORE_CONFLICT_POLICY", "replace")
	t.Setenv("RESTORE_DRY_RUN", "false")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir, p
}
func TestLogical(t *testing.T) {
	for _, format := range []string{"plain", "custom"} {
		t.Run(format, func(t *testing.T) {
			dir, p := fixture(t)
			t.Setenv("PGDATABASE", "app")
			t.Setenv("PGUSER", "admin")
			put(t, dir+"/psql", `#!/bin/bash
s=$(cat)
case "$s" in
 *json_object_agg*datname*busy*) echo '{"app":{"owner":"prev","busy":true}}' ;;
 *pg_auth_members*) echo '{"roles":{},"spaces":{},"admin":"admin"}' ;;
esac
echo "$s" >> "$RESTORE_WORKSPACE/sql"
`)
			put(t, dir+"/pg_restore", "#!/bin/sh\nexit 0")
			ext := map[string]string{"custom": "dump", "plain": "sql"}[format]
			put(t, p+"/databases/app."+ext, "data")
			put(t, p+"/databases.json", `{"format":"backmaster-postgres-logical-v1","dump_format":"`+format+`","databases":[{"database":"app","file":"databases/app.`+ext+`"}]}`)
			f, _ := os.Create(p + "/globals.sql.gz")
			w := gzip.NewWriter(f)
			w.Write([]byte(sample))
			w.Close()
			f.Close()
			for _, a := range []string{"--database-policy=reject", "--connections=reject", "--databases=bad", "--mode=physical"} {
				if run([]string{"restore-plan", p, a}) == nil {
					t.Error(a)
				}
			}
			if e := run([]string{"restore-plan", p, "--database-policy=skip"}); e != nil {
				t.Fatal(e)
			}
			for _, verb := range []string{"restore-plan", "restore", "restore-check"} {
				if e := run([]string{verb, p, "--rollback=discard", "--connections=terminate"}); e != nil {
					t.Fatal(verb, e)
				}
			}
			b, _ := os.ReadFile(dir + "/.restore-42/sql")
			for _, key := range []string{"CREATE DATABASE", "RENAME TO", "pg_terminate_backend", "DROP DATABASE \"bm_old_42_0\""} {
				if !strings.Contains(string(b), key) {
					t.Fatal(key, string(b))
				}
			}
		})
	}
}

func tarfile(t *testing.T, p string, files map[string]string) {
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := tar.NewWriter(f)
	for name, b := range files {
		h := &tar.Header{Name: name, Mode: 0600, Size: int64(len(b))}
		if strings.HasSuffix(name, "/") {
			h.Typeflag = tar.TypeDir
		}
		if e := w.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if _, e := w.Write([]byte(b)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
}
func TestPhysical(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires unprivileged PostgreSQL user")
	}
	dir, p := fixture(t)
	data := dir + "/cluster"
	t.Setenv("PG_RESTORE_PGDATA", data)
	put(t, dir+"/pg_verifybackup", "#!/bin/sh\nexit 0")
	put(t, data+"/PG_VERSION", "16")
	put(t, data+"/global/pg_control", "old")
	tarfile(t, p+"/base.tar", map[string]string{"PG_VERSION": "16", "global/pg_control": "fresh", "pg_tblspc/": "", "tablespace_map": "123 /old\n"})
	tarfile(t, p+"/123.tar", map[string]string{"relation": "original"})
	tarfile(t, p+"/pg_wal.tar", map[string]string{"wal": "wal"})
	args := []string{"restore-plan", p, "--tablespace-map", `{"/old":"` + dir + `/new"}`}
	put(t, data+"/postmaster.pid", "123")
	if run(args) == nil {
		t.Fatal("live target")
	}
	os.Remove(data + "/postmaster.pid")
	t.Setenv("RESTORE_DRY_RUN", "true")
	if e := run(args); e != nil {
		t.Fatal(e)
	}
	if e := run(append([]string{"restore"}, args[1:]...)); e == nil {
		t.Fatal("dry run wrote")
	}
	t.Setenv("RESTORE_DRY_RUN", "false")
	for _, verb := range []string{"restore-plan", "restore", "restore-check"} {
		args[0] = verb
		if e := run(args); e != nil {
			t.Fatal(verb, e)
		}
	}
	for path, expected := range map[string]string{data + "/global/pg_control": "fresh", data + ".previous-42/global/pg_control": "old", dir + "/new/relation": "original"} {
		b, _ := os.ReadFile(path)
		if string(b) != expected {
			t.Fatal(path)
		}
	}
}
func TestDestination(t *testing.T) {
	dir, p := fixture(t)
	r := recovery{work: dir + "/.restore-42"}
	put(t, dir+"/existing/file", "test")
	for _, path := range []string{"", "/", dir, dir + "/existing", p, dir + "/missing/path", dir + "/existing/file"} {
		if _, e := r.destination(path, ""); e == nil {
			t.Error(path)
		}
	}
	r.Replace = true
	if _, e := r.destination(dir+"/existing", ""); e == nil {
		t.Error("not a cluster")
	}
	if _, e := r.destination(dir+"/existing", "123"); e == nil {
		t.Error("not empty")
	}
}
func TestFailedPromotion(t *testing.T) {
	base := t.TempDir()
	put(t, base+"/new/value", "new")
	put(t, base+"/live/value", "old")
	r := recovery{}
	err := r.promote([]location{{Path: base + "/live", Temp: base + "/new", Previous: base + "/old"}, {Path: base + "/missing2", Temp: base + "/missing"}})
	if err == nil {
		t.Fatal("expected rename failure")
	}
	for _, s := range []string{"live", "new"} {
		b, e := os.ReadFile(base + "/" + s + "/value")
		if e != nil || (string(b) == "old") != (s == "live") {
			t.Fatal(e, string(b))
		}
	}
}

func TestDatabaseMetadata(t *testing.T) {
	for _, provider := range []string{"c", "i", "b"} {
		d := dump{Encoding: "UTF8", Collate: "C", Ctype: "C", Provider: provider, Locale: "C", Owner: "owner", Temp: "tmp"}
		if q, e := d.createSQL(); e != nil || !strings.Contains(q, "LC_COLLATE E'C'") {
			t.Fatal(e, q)
		}
	}
	user := "app"
	d := dump{Owner: user, Temp: "stage", ACL: []privilege{{nil, "CONNECT", false}, {&user, "CREATE", true}}, Settings: []string{"work_mem=8MB"}}
	q, e := d.metadata()
	if e != nil || !strings.Contains(q, "REVOKE ALL") || !strings.Contains(q, "WITH GRANT OPTION") || !strings.Contains(q, "work_mem") {
		t.Fatal(q, e)
	}
	d.Settings = []string{"broken"}
	if _, e = d.metadata(); e == nil {
		t.Fatal("bad setting")
	}
	d.ACL[0].Privilege = "bad"
	if _, e = d.metadata(); e == nil {
		t.Fatal("bad grant")
	}
}

func TestCheckBeforeDiscard(t *testing.T) {
	dir, p := fixture(t)
	put(t, p+"/databases.json", `{"format":"backmaster-postgres-logical-v1","databases":[{"database":"one","file":"databases/one.dump"}]}`)
	put(t, p+"/databases/one.dump", "dump")
	put(t, dir+"/.restore-42/applied.json", `[{"database":"one","rollback":"saved"},{"database":"two"}]`)
	put(t, dir+"/psql", `#!/bin/bash
[[ $* != *--dbname=two* ]] || exit 1
cat >> "$RESTORE_WORKSPACE/sql"
`)
	if e := run([]string{"restore-check", p, "--rollback=discard"}); e == nil {
		t.Fatal("unreachable database")
	}
	data, e := os.ReadFile(dir + "/.restore-42/sql")
	if e != nil || strings.Contains(string(data), "DROP DATABASE") {
		t.Fatal(e, string(data))
	}
}
func TestRejectInvalidIndex(t *testing.T) {
	dir := t.TempDir()
	r := recovery{payload: dir}
	if _, e := r.readIndex(); e == nil {
		t.Fatal("missing index")
	}
	for _, s := range []string{"{}", `{"format":"backmaster-postgres-logical-v1","databases":[{"database":"db","file":"../x.dump"}]}`, `{"format":"backmaster-postgres-logical-v1","databases":[{"database":"db","file":"databases/missing.dump"}]}`, `{"format":"backmaster-postgres-logical-v1","dump_format":"bad","databases":[{}]}`} {
		put(t, dir+"/databases.json", s)
		if _, e := r.readIndex(); e == nil {
			t.Fatal(s)
		}
	}
}
