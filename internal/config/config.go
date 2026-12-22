// Package config parses instance files. Component configuration belongs to the plugins.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Instance struct {
	Name, Node, Driver, Exporter, State                string
	LockKey, Timeout, Mode, SuffixMode, Suffix, Format string
	Level                                              int
	MaxAge                                             int64
	Env                                                map[string]string
}

var (
	name   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	key    = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	suffix = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// Only accept literal assignments that agree with sourcing the file in Bash.
// Return line numbers, never potentially sensitive source text.
func parse(r io.Reader) (map[string]string, error) {
	m := map[string]string{}
	s := bufio.NewScanner(r)
	for line := 1; s.Scan(); line++ {
		raw := strings.TrimLeft(s.Text(), " \t")
		if raw == "" || raw[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(raw, "=")
		val, valid := literal(v)
		if !ok || !key.MatchString(k) || !valid {
			return nil, fmt.Errorf("line %d: expected literal KEY=value", line)
		}
		// Literal values can still run startup code or enable tracing in
		// the executable's interpreter before the plugin reads its policy.
		switch k {
		case "BASH_ENV", "ENV", "SHELLOPTS", "BASHOPTS", "LD_PRELOAD", "LD_AUDIT":
			return nil, fmt.Errorf("line %d: unsupported process setting %s", line, k)
		}
		m[k] = val
	}
	return m, s.Err()
}

func literal(s string) (string, bool) {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0 || c == '\r':
			return "", false
		case c == quote:
			quote = 0
		case quote == '\'':
			b.WriteByte(c)
		case c == '\\':
			i++
			if i == len(s) || s[i] == 0 || s[i] == '\r' {
				return "", false
			}
			if quote == '"' && !strings.ContainsRune("\\\"$\x60", rune(s[i])) {
				b.WriteByte('\\')
			}
			b.WriteByte(s[i])
		case c == '$' || c == 0x60:
			return "", false
		case quote != 0:
			b.WriteByte(c)
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' || c == '\t':
			rest := strings.TrimLeft(s[i:], " \t")
			return b.String(), rest == "" || strings.HasPrefix(rest, "#")
		case strings.ContainsRune(";&|<>(){}~", rune(c)):
			return "", false
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), quote == 0
}

func Load(root, install, id string) (*Instance, error) {
	return load(root, install, id, true)
}

func LoadTarget(root, install, id string) (*Instance, error) { return load(root, install, id, false) }

func load(root, install, id string, exporter bool) (*Instance, error) {
	if !name.MatchString(id) {
		return nil, errors.New("invalid_name")
	}
	f, err := os.Open(filepath.Join(root, "instances.d", id+".env"))
	if err != nil {
		return nil, fmt.Errorf("missing_instance_config: %w", err)
	}
	defer f.Close()
	m, err := parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Name(), err)
	}
	c := &Instance{Name: id, Node: m["NODE_NAME"], Driver: m["DRIVER"], Exporter: m["EXPORTER"], Env: m}
	if m["INSTANCE_NAME"] != id {
		return nil, errors.New("instance_name_mismatch")
	}
	if c.Node == "" || !name.MatchString(c.Driver) || (exporter && !name.MatchString(c.Exporter)) {
		return nil, errors.New("missing or invalid NODE_NAME, DRIVER or EXPORTER")
	}
	for _, p := range []string{"driver", "exporter"} {
		if !exporter && p == "exporter" {
			delete(m, "EXPORTER_EXEC")
			continue
		}
		k := strings.ToUpper(p)
		exe := filepath.Join(install, p+"s", m[k], p)
		info, e := os.Stat(exe)
		// Check executable access for the invoking service account, including
		// group membership and ACLs. An unrelated user's execute bit is insufficient.
		_, accessErr := exec.LookPath(exe)
		if e != nil || !info.Mode().IsRegular() || accessErr != nil {
			return nil, fmt.Errorf("missing_%s path=%s", p, exe)
		}
		m[k+"_EXEC"] = exe
	}
	def := func(k, v string) string {
		if m[k] == "" {
			m[k] = v
		}
		return m[k]
	}
	c.State = filepath.Join(def("STAGING_ROOT", "/var/lib/backmaster"), id)
	m["BACKMASTER_STATE_DIRECTORY"] = c.State
	c.LockKey = def("CONSUL_LOCK_KEY", "service/backmaster/"+id)
	if strings.HasPrefix(c.LockKey, "-") || strings.TrimSpace(c.LockKey) == "" {
		return nil, errors.New("invalid CONSUL_LOCK_KEY")
	}
	c.Timeout = def("CONSUL_LOCK_TIMEOUT", "30s")
	if d, e := time.ParseDuration(c.Timeout); e != nil || d < 0 {
		return nil, errors.New("invalid CONSUL_LOCK_TIMEOUT")
	}
	c.MaxAge, err = strconv.ParseInt(def("MAX_AGE_SECONDS", "82800"), 10, 64)
	if err != nil || c.MaxAge < 0 {
		return nil, errors.New("invalid MAX_AGE_SECONDS")
	}
	c.Mode = def("BACKUP_NAME_MODE", "daily-time")
	switch c.Mode {
	case "daily", "daily-time", "daily-serial":
	default:
		return nil, errors.New("invalid_backup_name_mode")
	}
	c.SuffixMode = def("BACKUP_NAME_SUFFIX_MODE", "hostname")
	switch c.SuffixMode {
	case "custom":
		c.Suffix = m["BACKUP_NAME_SUFFIX_VALUE"]
		if !suffix.MatchString(c.Suffix) {
			return nil, errors.New("invalid_backup_name_part")
		}
	case "none", "hostname":
	default:
		return nil, errors.New("invalid_backup_name_suffix_mode")
	}
	c.Format = def("BACKUP_ARCHIVE_FORMAT", "files")
	type limits struct{ normal, min, max int }
	l, ok := map[string]limits{"files": {0, 0, 0}, "zip": {6, 0, 9}, "tar.gz": {6, 1, 9}, "tar.xz": {6, 0, 9}, "tar.zst": {3, 1, 19}}[c.Format]
	if !ok {
		return nil, errors.New("invalid_backup_archive_format")
	}
	level := def("BACKUP_ARCHIVE_COMPRESSION_LEVEL", strconv.Itoa(l.normal))
	c.Level, err = strconv.Atoi(level)
	if err != nil || strconv.Itoa(c.Level) != level || c.Level < l.min || c.Level > l.max {
		return nil, errors.New("invalid_archive_compression_level")
	}
	return c, nil
}
