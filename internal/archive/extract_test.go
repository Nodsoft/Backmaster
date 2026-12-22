package archive

import (
	"archive/tar"
	"archive/zip"
	"context"
	"os"
	"testing"
)

func TestExtract(t *testing.T) {
	for _, format := range []string{"zip", "tar.gz", "tar.zst", "tar.xz"} {
		d := t.TempDir()
		os.Mkdir(d+"/payload", 0700)
		os.WriteFile(d+"/checksums.sha256", []byte("ok"), 0600)
		os.WriteFile(d+"/payload/input", []byte("blob"), 0600)
		a, e := (Builder{Format: format, Level: 2}).Seal(t.Context(), d)
		if e != nil {
			t.Fatal(e)
		}
		if e = Extract(t.Context(), d+"/"+a.File, format, d); e != nil {
			t.Fatal(e)
		}
		if e = Extract(t.Context(), d+"/"+a.File, format, d); e == nil {
			t.Fatal("overwriting")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if e = Extract(ctx, d+"/"+a.File, format, t.TempDir()); e == nil {
			t.Fatal("cancel")
		}
	}
	for _, name := range []string{"/abs", "../out", "a//b", "duplicate", "link"} {
		d := t.TempDir()
		f, _ := os.Create(d + "/input")
		z := zip.NewWriter(f)
		h := &zip.FileHeader{Name: name}
		if name == "link" {
			h.SetMode(os.ModeSymlink | 0777)
		}
		z.CreateHeader(h)
		if name == "duplicate" {
			z.Create(name)
		}
		z.Close()
		f.Close()
		if e := Extract(t.Context(), d+"/input", "zip", d); e == nil {
			t.Fatal(name)
		}
	}
	d := t.TempDir()
	f, _ := os.Create(d + "/tar")
	tarw := tar.NewWriter(f)
	tarw.WriteHeader(&tar.Header{Name: "link", Linkname: "/escape", Typeflag: tar.TypeSymlink})
	tarw.Close()
	f.Close()
	for _, s := range []string{"tar", "tar.gz", "zip", "unknown"} {
		if Extract(t.Context(), d+"/tar", s, d) == nil {
			t.Fatal(s)
		}
	}
	if Extract(t.Context(), d+"/no", "tar", d) == nil || Extract(t.Context(), d+"/tar", "tar", d+"/no") == nil {
		t.Fatal("missing input")
	}
}
