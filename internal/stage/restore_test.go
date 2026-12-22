package stage

import (
	"github.com/Nodsoft/Backmaster/internal/archive"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRoundtrip(t *testing.T) {
	for _, format := range []string{"files", "tar.gz", "zip", "tar.xz", "tar.zst"} {
		t.Run(format, func(t *testing.T) {
			ctx := t.Context()
			s := Store{Parent: t.TempDir(), Instance: "test", Driver: "dummy", Node: "node", Now: time.Now, Archiver: archive.Builder{Format: format, Level: 2}}
			r, e := s.Create(ctx, "backup", func(p string) error { return os.WriteFile(filepath.Join(p, "data"), []byte("original"), 0600) })
			if e != nil {
				t.Fatal(e)
			}
			dst := t.TempDir() + "/snapshot"
			os.Mkdir(dst, 0700)
			if e = Import(ctx, r.Path, dst); e != nil {
				t.Fatal(e)
			}
			if _, _, e = s.OpenBackup(ctx, dst, "wrong", -1); e == nil {
				t.Fatal("mismatch")
			}
			_, path, e := s.OpenBackup(ctx, dst, "backup", -1)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := os.ReadFile(filepath.Join(path, "data"))
			if string(b) != "original" {
				t.Fatal("wrong content")
			}
			file := "backup." + format
			if format == "files" {
				file = "payload/data"
			}
			if e = os.WriteFile(filepath.Join(dst, file), []byte("damage"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, _, e = s.OpenBackup(ctx, dst, "backup", -1); e == nil {
				t.Fatal("accepted corrupt backup")
			}
			if _, e = s.Pending(ctx); e != nil {
				t.Fatal(e)
			}
			if e = Import(ctx, r.Path, r.Path); e == nil {
				t.Fatal("recursive import")
			}
			os.Symlink("/tmp", r.Path+"/link")
			if e = Import(ctx, r.Path, t.TempDir()); e == nil {
				t.Fatal("followed link")
			}
		})
	}
}
