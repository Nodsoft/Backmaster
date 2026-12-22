package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	pg "github.com/pganalyze/pg_query_go/v6"
	parser "github.com/wasilibs/go-pgquery"
)

type liveRole struct{ Parents []string }
type space struct {
	Location, Owner          string
	Options, Grantees, Users []string
}
type catalog struct {
	Roles  map[string]liveRole
	Spaces map[string]space
	Admin  string
}

const inspectGlobals = `
SELECT json_build_object(
 'admin',current_user,
 'roles',(SELECT json_object_agg(rolname,json_build_object(
   'parents',ARRAY(SELECT pg_get_userbyid(roleid) FROM pg_auth_members WHERE member=r.oid)))
   FROM pg_roles r),
 'spaces',(SELECT json_object_agg(spcname,json_build_object(
   'location',pg_tablespace_location(s.oid),'owner',pg_get_userbyid(spcowner),
   'options',spcoptions,
   'grantees',ARRAY(SELECT DISTINCT pg_get_userbyid(grantee) FROM aclexplode(spcacl) WHERE grantee<>0),
   'users',ARRAY(SELECT datname FROM pg_database WHERE oid IN (SELECT pg_tablespace_databases(s.oid)) OR dattablespace=s.oid)))
   FROM pg_tablespace s WHERE spcname NOT IN ('pg_global','pg_default')));
`

// pg_dumpall surrounds its SQL with a psql-only restrict pair on newer clients.
var restriction = regexp.MustCompile(`(?m)^\\(?:un)?restrict [a-zA-Z0-9]+\r?$`)

func (r *recovery) globals(db string) error {
	f, e := os.Open(filepath.Join(r.payload, "globals.sql.gz"))
	if e != nil {
		return e
	}
	defer f.Close()
	z, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer z.Close()
	b, e := io.ReadAll(z)
	if e != nil {
		return e
	}
	raw, e := sql(db, inspectGlobals)
	if e != nil {
		return e
	}
	var cat catalog
	if e = json.Unmarshal([]byte(raw), &cat); e != nil {
		return e
	}
	steps, e := r.reconcile(string(b), cat)
	if e != nil {
		return e
	}
	if r.verb == "restore-plan" {
		return nil
	}
	for i, s := range steps {
		if e = r.record("globals step=%d", i+1); e != nil {
			return e
		}
		if _, e = sql(db, s); e != nil {
			return fmt.Errorf("globals step %d: %w", i+1, e)
		}
	}
	return nil
}

// First compute all statements. Do not pipe dumpall into a live cluster and
// ignore errors: repeated CREATEs need different behavior from dirty settings.
func (r *recovery) reconcile(input string, c catalog) ([]string, error) {
	input = restriction.ReplaceAllString(input, "")
	tree, e := parser.Parse(input)
	if e != nil {
		return nil, errors.New("invalid or unsupported pg_dumpall SQL")
	}
	roles, spaces := map[string]bool{}, map[string]bool{}
	var roleSQL, other []string
	var relocations []string
	for _, stmt := range tree.Stmts {
		n := stmt.Stmt
		start := int(stmt.StmtLocation)
		end := len(input)
		if stmt.StmtLen != 0 {
			end = start + int(stmt.StmtLen)
		}
		query := input[start:end] + ";"
		switch {
		case n.GetVariableSetStmt() != nil:
			continue
		case n.GetCreateRoleStmt() != nil:
			name := n.GetCreateRoleStmt().Role
			old, exists := c.Roles[name]
			if r.Roles == "preserve" || exists && r.Roles == "create" {
				continue
			}
			if exists && (!r.Replace || r.Globals == "restore") {
				return nil, fmt.Errorf("role %q exists, choose --overwrite or --roles=preserve", name)
			}
			roles[name] = true
			if e = r.record("role=%q policy=%s existing=%t", name, r.Roles, exists); e != nil {
				return nil, e
			}
			if !exists {
				roleSQL = append(roleSQL, query)
				continue
			}
			if r.Roles == "mirror" {
				roleSQL = append(roleSQL, "ALTER ROLE "+ident(name)+" RESET ALL;", "ALTER ROLE "+ident(name)+" CONNECTION LIMIT -1 VALID UNTIL 'infinity';")
				for _, parent := range old.Parents {
					if e = r.record("reconcile membership=%q member=%q", parent, name); e != nil {
						return nil, e
					}
					roleSQL = append(roleSQL, "REVOKE "+ident(parent)+" FROM "+ident(name)+" RESTRICT;")
				}
			}
		case n.GetAlterRoleStmt() != nil:
			a := n.GetAlterRoleStmt()
			name := a.Role.GetRolename()
			if !roles[name] {
				continue
			}
			if name == c.Admin {
				for _, opt := range a.Options {
					k := opt.GetDefElem().GetDefname()
					if (k == "canlogin" || k == "superuser") && !opt.GetDefElem().GetArg().GetBoolean().GetBoolval() {
						return nil, fmt.Errorf("refusing to disable restore administrator %q", name)
					}
				}
			}
			roleSQL = append(roleSQL, query)
		case n.GetAlterRoleSetStmt() != nil:
			if roles[n.GetAlterRoleSetStmt().Role.GetRolename()] {
				roleSQL = append(roleSQL, query)
			}
		case n.GetGrantRoleStmt() != nil:
			g := n.GetGrantRoleStmt()
			if len(g.GranteeRoles) != 1 {
				return nil, errors.New("expected one role grantee")
			}
			if roles[g.GranteeRoles[0].GetRoleSpec().GetRolename()] {
				roleSQL = append(roleSQL, query)
			}
		case n.GetCreateTableSpaceStmt() != nil:
			s := n.GetCreateTableSpaceStmt()
			name := s.Tablespacename
			prev, exists := c.Spaces[name]
			if r.Spaces == "preserve" || exists && r.Spaces == "create" {
				continue
			}
			if exists && (!r.Replace || r.Globals == "restore") {
				return nil, fmt.Errorf("tablespace %q exists", name)
			}
			spaces[name] = true
			owner := s.Owner.GetRolename()
			dest := r.location(s.Location)
			if !safePath(dest) || !valid(owner) {
				return nil, errors.New("invalid tablespace definition")
			}
			if exists && r.Spaces == "reconcile" {
				dest = prev.Location
			}
			if e = r.record("tablespace=%q destination=%q owner=%q", name, dest, owner); e != nil {
				return nil, e
			}
			if exists && prev.Location != dest {
				if r.Shared == "reject" && len(prev.Users) > 0 {
					return nil, fmt.Errorf("tablespace %q is still in use", name)
				}
				saved := fmt.Sprintf("bm_ts_%s_%d", r.id, len(relocations))
				if e = r.record("tablespace=%q rollback=%q dependent_databases=%q", name, saved, prev.Users); e != nil {
					return nil, e
				}
				relocations = append(relocations, saved)
				other = append(other, "ALTER TABLESPACE "+ident(name)+" RENAME TO "+ident(saved)+";")
				exists = false
			}
			if !exists {
				other = append(other, "CREATE TABLESPACE "+ident(name)+" OWNER "+ident(owner)+" LOCATION "+lit(dest)+";")
			} else {
				for _, o := range prev.Options {
					k, _, _ := strings.Cut(o, "=")
					other = append(other, "ALTER TABLESPACE "+ident(name)+" RESET ("+ident(k)+");")
				}
				other = append(other, "REVOKE ALL ON TABLESPACE "+ident(name)+" FROM PUBLIC;")
				for _, user := range prev.Grantees {
					if user != prev.Owner {
						other = append(other, "REVOKE ALL ON TABLESPACE "+ident(name)+" FROM "+ident(user)+";")
					}
				}
				other = append(other, "ALTER TABLESPACE "+ident(name)+" OWNER TO "+ident(owner)+";")
			}
		case n.GetAlterTableSpaceOptionsStmt() != nil:
			if spaces[n.GetAlterTableSpaceOptionsStmt().Tablespacename] {
				other = append(other, query)
			}
		case n.GetGrantStmt() != nil:
			g := n.GetGrantStmt()
			if g.Objtype != pg.ObjectType_OBJECT_TABLESPACE || len(g.Objects) != 1 {
				return nil, errors.New("unsupported global privilege")
			}
			if spaces[g.Objects[0].GetString_().GetSval()] {
				other = append(other, query)
			}
		case n.GetCommentStmt() != nil:
			a := n.GetCommentStmt()
			if a.Objtype == pg.ObjectType_OBJECT_ROLE && roles[a.Object.GetString_().GetSval()] {
				roleSQL = append(roleSQL, query)
			}
			if a.Objtype == pg.ObjectType_OBJECT_TABLESPACE && spaces[a.Object.GetString_().GetSval()] {
				other = append(other, query)
			}
		default:
			return nil, fmt.Errorf("unsupported globals statement %T", n.Node)
		}
	}
	if len(roleSQL) > 0 {
		other = append([]string{"BEGIN;\n" + strings.Join(roleSQL, "\n") + "\nCOMMIT;"}, other...)
	}
	return other, nil
}
