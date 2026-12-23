package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Nodsoft/Backmaster/internal/plugin"
)

type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// Extract creates only directories and new regular files below a private root.
// Driver-owned inner tarballs use the same containment rules as outer archives.
func Extract(ctx context.Context, file, format, dest string) error {
	root, e := os.OpenRoot(dest)
	if e != nil {
		return e
	}
	defer root.Close()
	seen := map[string]bool{}
	put := func(name string, dir bool, r io.Reader) error {
		if dir {
			name = strings.TrimSuffix(name, "/")
		}
		name = strings.TrimPrefix(name, "./")
		if !fs.ValidPath(name) || name == "." || seen[name] {
			return fmt.Errorf("unsafe or duplicate archive entry %q", name)
		}
		seen[name] = true
		if dir {
			return root.MkdirAll(name, 0700)
		}
		if e := root.MkdirAll(filepath.Dir(name), 0700); e != nil {
			return e
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, reader{ctx, r})
		return errors.Join(err, f.Close())
	}
	if format == "zip" {
		z, err := zip.OpenReader(file)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, f := range z.File {
			if !f.Mode().IsRegular() && !f.Mode().IsDir() {
				return errors.New("unsupported zip entry")
			}
			r, err := f.Open()
			if err != nil {
				return err
			}
			if err = errors.Join(put(f.Name, f.Mode().IsDir(), r), r.Close()); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	return decompress(ctx, file, format, func(input io.Reader) error {
		r := reader{ctx, input}
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				_, err = io.Copy(io.Discard, r)
				return err
			}
			if err != nil {
				return err
			}
			if h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg {
				return errors.New("unsupported tar entry")
			}
			if err = put(h.Name, h.Typeflag == tar.TypeDir, tr); err != nil {
				return err
			}
		}
	})
}

func decompress(ctx context.Context, file, format string, consume func(io.Reader) error) error {
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	switch format {
	case "tar":
		return consume(f)
	case "tar.gz":
		g, e := gzip.NewReader(f)
		if e != nil {
			return e
		}
		defer g.Close()
		return consume(g)
	}
	tool := map[string]string{"tar.xz": "xz", "tar.zst": "zstd", "tar.lz4": "lz4"}[format]
	if tool == "" {
		return errors.New("unsupported compression")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, w := io.Pipe()
	cmd := exec.Command(tool, "-dc")
	cmd.Stdin = f
	cmd.Stdout = w
	cmd.Env = plugin.Environment(nil)
	done := make(chan error, 1)
	go func() { err := plugin.Run(ctx, cmd); w.CloseWithError(err); done <- err }()
	e = consume(r)
	r.Close()
	if e != nil {
		cancel()
	}
	return errors.Join(e, <-done)
}
