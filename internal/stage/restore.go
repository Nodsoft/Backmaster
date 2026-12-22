package stage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Nodsoft/Backmaster/internal/archive"
	"github.com/Nodsoft/Backmaster/internal/manifest"
)

// Import takes a private snapshot so a local input cannot change between
// verification and application. Never follow links out of the selected tree.
func Import(ctx context.Context, src, dst string) error {
	src, e := filepath.EvalSymlinks(src)
	if e != nil {
		return e
	}
	dest, e := filepath.EvalSymlinks(dst)
	if e != nil {
		return e
	}
	rel, e := filepath.Rel(src, dest)
	if e != nil || filepath.IsLocal(rel) {
		return errors.New("restore workspace inside source")
	}
	root, e := os.OpenRoot(src)
	if e != nil {
		return e
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil || path == "." {
			return err
		}
		out := filepath.Join(dst, path)
		if d.IsDir() {
			return os.Mkdir(out, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("unexpected local entry")
		}
		f, err := root.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		for ctx.Err() == nil {
			_, err = io.CopyN(w, f, 1<<20)
			if err == io.EOF {
				err = nil
				break
			}
			if err != nil {
				break
			}
		}
		return errors.Join(err, ctx.Err(), w.Close())
	})
}

// OpenBackup validates the committed layout independently of current backup
// compression settings, then verifies every file the driver will receive.
func (s Store) OpenBackup(ctx context.Context, dir, name string, epoch int64) (manifest.Manifest, string, error) {
	var m manifest.Manifest
	path := filepath.Join(dir, "manifest.json")
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return m, "", errors.New("invalid or absent commit marker")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return m, "", e
	}
	m, e = manifest.Read(b)
	if e != nil {
		return m, "", e
	}
	if name != "" && name != m.Name || epoch >= 0 && m.Epoch != epoch || m.Instance != s.Instance || m.Driver != s.Driver {
		return m, "", fmt.Errorf("backup identity mismatch for %s", m.Name)
	}
	if m.Artifact.Layout == "archive" {
		if e = checkEntries(dir, "manifest.json", m.Artifact.File); e != nil {
			return m, "", e
		}
		if e = verify(ctx, Ready{Path: dir}, m.Artifact); e != nil {
			return m, "", e
		}
		dest := filepath.Join(filepath.Dir(dir), "unpacked")
		if e = os.Mkdir(dest, 0700); e != nil {
			return m, "", e
		}
		if e = archive.Extract(ctx, filepath.Join(dir, m.Artifact.File), m.Artifact.Format, dest); e != nil {
			return m, "", e
		}
		dir = dest
		e = checkEntries(dir, "payload", "checksums.sha256")
	} else {
		e = checkEntries(dir, "payload", "checksums.sha256", "manifest.json")
	}
	if e != nil {
		return m, "", e
	}
	if e = verify(ctx, Ready{Path: dir}, manifest.Artifact{Layout: "files"}); e != nil {
		return m, "", e
	}
	return m, filepath.Join(dir, "payload"), ctx.Err()
}
