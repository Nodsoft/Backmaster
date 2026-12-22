// Package stage owns private partial directories and the atomic ready transition.
package stage

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Nodsoft/Backmaster/internal/archive"
	"github.com/Nodsoft/Backmaster/internal/manifest"
	"github.com/Nodsoft/Backmaster/internal/orchestrator"
)

type Archiver interface {
	Seal(context.Context, string) (manifest.Artifact, error)
}
type Ready = orchestrator.Ready
type Store struct {
	Parent, Instance, Node, Driver string
	Archiver                       Archiver
	Now                            func() time.Time
}

// Pending validates the sealed stage without changing its manifest. A failed
// directory scan must never be treated as permission to start a new backup.
func (s Store) Pending(ctx context.Context) (Ready, error) {
	r, err := s.Inspect()
	if err != nil || r.Path == "" {
		return r, err
	}
	if err = verify(ctx, r); err != nil {
		return Ready{}, fmt.Errorf("stage_integrity_failed path=%s: %w", r.Path, err)
	}
	return r, nil
}

// Inspect reads only metadata, keeping health checks independent of backup size.
func (s Store) Inspect() (Ready, error) {
	entries, e := os.ReadDir(s.Parent)
	if errors.Is(e, fs.ErrNotExist) {
		return Ready{}, nil
	}
	if e != nil {
		return Ready{}, e
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".ready") {
			continue
		}
		dir := filepath.Join(s.Parent, entry.Name())
		if !entry.IsDir() {
			return Ready{}, fmt.Errorf("invalid_stage path=%s", dir)
		}
		path := filepath.Join(dir, "manifest.json")
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			return Ready{}, fmt.Errorf("invalid_stage_manifest path=%s", dir)
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return Ready{}, e
		}
		m, e := manifest.Read(data)
		if e != nil || m.Name+".ready" != entry.Name() || m.Instance != "" && m.Instance != s.Instance {
			return Ready{}, fmt.Errorf("invalid_stage_manifest path=%s", dir)
		}
		required := []string{"payload", "checksums.sha256"}
		if m.Artifact.Layout == "archive" {
			required = []string{m.Artifact.File}
		}
		for _, p := range required {
			st, e := os.Lstat(filepath.Join(dir, p))
			if e != nil || p == "payload" && !st.IsDir() || p != "payload" && !st.Mode().IsRegular() {
				return Ready{}, fmt.Errorf("invalid_stage_file path=%s", p)
			}
		}
		return Ready{Name: m.Name, Path: dir}, nil
	}
	return Ready{}, nil
}

func (s Store) Create(ctx context.Context, name string, prepare func(string) error) (Ready, error) {
	if e := os.MkdirAll(s.Parent, 0750); e != nil {
		return Ready{}, fmt.Errorf("staging_parent_create_failed path=%s: %w", s.Parent, e)
	}
	tmp, e := os.MkdirTemp(s.Parent, "."+name+".partial.")
	if e != nil {
		return Ready{}, fmt.Errorf("stage_temp_create_failed parent=%s: %w", s.Parent, e)
	}
	// Cleanup only our private partial. After rename this path no longer exists.
	defer os.RemoveAll(tmp)
	payload := filepath.Join(tmp, "payload")
	if e = os.Mkdir(payload, 0700); e != nil {
		return Ready{}, e
	}
	if e = prepare(payload); e != nil {
		return Ready{}, fmt.Errorf("driver_prepare_failed: %v", e)
	}
	if e = checksums(ctx, tmp); e != nil {
		return Ready{}, e
	}
	a, e := s.Archiver.Seal(ctx, tmp)
	if e != nil {
		return Ready{}, e
	}
	m := manifest.Manifest{Name: name, Instance: s.Instance, Driver: s.Driver, Node: s.Node, Epoch: s.Now().Unix(), Artifact: a}
	if e = m.Write(filepath.Join(tmp, "manifest.json")); e != nil {
		return Ready{}, e
	}
	ready := filepath.Join(s.Parent, name+".ready")
	if _, e = os.Lstat(ready); !errors.Is(e, fs.ErrNotExist) {
		return Ready{}, fmt.Errorf("stage_already_exists path=%s", ready)
	}
	if e = os.Rename(tmp, ready); e != nil {
		return Ready{}, e
	}
	return Ready{Name: name, Path: ready}, nil
}

func (s Store) Remove(r Ready) error {
	if filepath.Dir(r.Path) != filepath.Clean(s.Parent) || filepath.Base(r.Path) != r.Name+".ready" {
		return errors.New("invalid cleanup path")
	}
	// Once publication succeeds, disarm retries before removing any files.
	parent, e := os.MkdirTemp(s.Parent, ".published.")
	if e != nil {
		return e
	}
	if e = os.Rename(r.Path, filepath.Join(parent, "committed")); e != nil {
		_ = os.Remove(parent)
		return e
	}
	return os.RemoveAll(parent)
}

func verify(ctx context.Context, r Ready) error {
	data, e := os.ReadFile(filepath.Join(r.Path, "manifest.json"))
	if e != nil {
		return e
	}
	m, e := manifest.Read(data)
	if e != nil {
		return e
	}
	if m.Artifact.Layout == "archive" {
		h, e := archive.Digest(ctx, filepath.Join(r.Path, m.Artifact.File))
		if e != nil {
			return e
		}
		if h != m.Artifact.SHA256 {
			return errors.New("archive checksum mismatch")
		}
		return nil
	}
	f, e := os.Open(filepath.Join(r.Path, "checksums.sha256"))
	if e != nil {
		return e
	}
	defer f.Close()
	// Bash may have sorted under another locale. Compare the set of entire
	// checksum records without using paths read from the checksum file.
	remaining := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if remaining[sc.Text()] {
			return errors.New("duplicate checksum")
		}
		remaining[sc.Text()] = true
	}
	if e = sc.Err(); e != nil {
		return e
	}
	e = records(ctx, r.Path, func(line string) error {
		if !remaining[line] {
			return errors.New("payload checksum mismatch")
		}
		delete(remaining, line)
		return nil
	})
	if e != nil {
		return e
	}
	if len(remaining) != 0 {
		return errors.New("missing payload file")
	}
	return nil
}

// Match GNU sha256sum's escaped filename mode and bytewise sort order.
func checksums(ctx context.Context, dir string) error {
	out, err := os.OpenFile(filepath.Join(dir, "checksums.sha256"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = records(ctx, dir, func(line string) error { _, e := fmt.Fprintln(out, line); return e })
	return errors.Join(err, out.Close())
}

func records(ctx context.Context, dir string, emit func(string) error) error {
	var names []string
	err := filepath.WalkDir(filepath.Join(dir, "payload"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported payload entry %s", path)
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		names = append(names, name)
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	sort.Strings(names)

	esc := strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\r", "\\r")
	for _, name := range names {
		digest, e := archive.Digest(ctx, filepath.Join(dir, name))
		if e != nil {
			return e
		}
		if escaped := esc.Replace(name); name != escaped {
			digest = "\\" + digest
			name = escaped
		}
		if e = emit(digest + "  " + name); e != nil {
			return e
		}
	}
	return nil
}
