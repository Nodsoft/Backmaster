package stage

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nodsoft/Backmaster/internal/archive"
)

func TestStageBoundary(t *testing.T) {
	ctx := context.Background()
	s := Store{Parent: t.TempDir(), Instance: "test", Driver: "fake", Node: "one", Now: time.Now, Archiver: archive.Builder{Format: "files"}}
	write := func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "data"), []byte("original"), 0600)
	}
	for _, format := range []string{"files", "tar.gz"} {
		s.Archiver = archive.Builder{Format: format, Level: 1}
		t.Run(format, func(t *testing.T) {
			s.Parent = t.TempDir()
			if _, err := s.Create(ctx, "empty", func(string) error { return nil }); err == nil {
				t.Error("sealed a payload without files")
			}
			if _, err := s.Create(ctx, "extra", func(dir string) error {
				if err := write(dir); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(dir, "..", "driver.log"), []byte("private"), 0600)
			}); err == nil {
				t.Error("sealed a stage with an untracked file")
			}
			if t.Failed() {
				return
			}
			ready, err := s.Create(ctx, "original", write)
			if err != nil {
				t.Fatal(err)
			}
			other := s
			other.Driver = "other"
			if _, err := other.Pending(ctx); err == nil {
				t.Error("accepted a stage for another driver")
			}
			if err := os.WriteFile(filepath.Join(ready.Path, ".extra"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Pending(ctx); err == nil {
				t.Error("allowed unverified files to reach the exporter")
			}
			if _, err := os.Stat(ready.Path); err != nil {
				t.Fatal("damaged stage was removed", err)
			}
		})
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	s := Store{Parent: filepath.Join(t.TempDir(), "state"), Instance: "test", Node: "node", Driver: "fake", Now: time.Now, Archiver: archive.Builder{Format: "files"}}
	if r, e := s.Pending(ctx); e != nil || r.Path != "" {
		t.Fatal(r, e)
	}
	write := func(dir string) error {
		for _, file := range []string{"a\nb", "a\\b", "a\rb", "a b", "雪"} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0600); err != nil {
				return err
			}
		}
		return nil
	}
	for _, prepare := range []func(string) error{func(string) error { return errors.New("interrupted") }, func(p string) error { return os.Symlink("/etc/passwd", filepath.Join(p, "link")) }} {
		if _, e := s.Create(ctx, "failed", prepare); e == nil {
			t.Fatal("invalid prepare")
		}
		entries, _ := os.ReadDir(s.Parent)
		if len(entries) != 0 {
			t.Fatal(entries)
		}
	}
	r, e := s.Create(ctx, "original", write)
	if e != nil {
		t.Fatal(e)
	}
	if x, e := s.Pending(ctx); e != nil || x != r {
		t.Fatal(x, e)
	}
	cmd := exec.Command("sha256sum", "-c", "checksums.sha256")
	cmd.Dir = r.Path
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(string(out), e)
	}
	if _, e = s.Create(ctx, r.Name, write); e == nil {
		t.Fatal("collision")
	}
	if e = s.Remove(Ready{Path: s.Parent}); e == nil {
		t.Fatal("unsafe cleanup")
	}
	if e = os.WriteFile(filepath.Join(r.Path, "payload", "a b"), []byte("altered"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("corrupt payload")
	}
	os.Remove(filepath.Join(r.Path, "checksums.sha256"))
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("missing checksum")
	}
	if e = s.Remove(r); e != nil {
		t.Fatal(e)
	}
	s.Archiver = archive.Builder{Format: "tar.gz", Level: 1}
	if _, e = s.Create(ctx, "archive", write); e != nil {
		t.Fatal(e)
	}
	if r, e = s.Pending(ctx); e != nil || r.Name != "archive" {
		t.Fatal(r, e)
	}
	if e = os.WriteFile(filepath.Join(r.Path, "backup.tar.gz"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("corrupt archive")
	}
	if e = os.WriteFile(filepath.Join(r.Path, "manifest.json"), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("bad manifest")
	}
	os.Remove(filepath.Join(r.Path, "manifest.json"))
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("missing manifest")
	}
	if e = s.Remove(r); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink("/", r.Path); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("followed symlink")
	}
	os.Remove(r.Path)
	if e = os.WriteFile(r.Path, nil, 0600); e != nil {
		t.Fatal(e)
	}
	s.Parent = r.Path + "/file"
	if _, e = s.Pending(ctx); e == nil {
		t.Fatal("parent not a directory")
	}
	if _, e = s.Create(ctx, "failed", write); e == nil {
		t.Fatal("invalid parent")
	}
}
