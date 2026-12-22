package archive

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSeal(t *testing.T) {
	for _, format := range []string{"files", "zip", "tar.gz", "tar.xz", "tar.zst", "invalid"} {
		d := t.TempDir()
		if e := os.Mkdir(d+"/payload", 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(d+"/checksums.sha256", nil, 0600); e != nil {
			t.Fatal(e)
		}
		a, e := (Builder{format, 1}).Seal(context.Background(), d)
		if format == "invalid" {
			if e == nil {
				t.Fatal(format)
			}
			continue
		}
		if e != nil {
			t.Fatal(format, e)
		}
		if format == "files" {
			if a.Layout != "files" {
				t.Fatal(a)
			}
			continue
		}
		h, e := Digest(context.Background(), filepath.Join(d, a.File))
		if e != nil || h != a.SHA256 || *a.Level != 1 {
			t.Fatal(a, e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := Digest(ctx, "archive.go"); e == nil {
		t.Fatal("cancel")
	}
	if _, e := Digest(ctx, "missing"); e == nil {
		t.Fatal("missing")
	}
	if _, e := (Builder{"zip", 1}).Seal(ctx, t.TempDir()); e == nil {
		t.Fatal("cancelled archive")
	}
}
