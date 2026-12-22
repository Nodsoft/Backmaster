// Package archive preserves the v1 layouts and the distribution's compression tools.
package archive

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/Nodsoft/Backmaster/internal/manifest"
	"github.com/Nodsoft/Backmaster/internal/plugin"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

type Builder struct {
	Format string
	Level  int
}

func Digest(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if _, err := io.CopyN(h, f, 1024*1024); err == io.EOF {
			break
		} else if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (b Builder) Seal(ctx context.Context, dir string) (manifest.Artifact, error) {
	a := manifest.Artifact{Layout: "files"}
	if b.Format == "files" {
		return a, nil
	}
	tmp := ".backup.partial." + b.Format
	level := "-" + strconv.Itoa(b.Level)
	var cmd *exec.Cmd
	switch b.Format {
	case "zip":
		cmd = exec.Command("zip", "-q", "-r", level, tmp, "payload", "checksums.sha256")
	case "tar.gz", "tar.xz", "tar.zst":
		// GNU tar runs a fixed compressor with a validated numeric level.
		tool := map[string]string{"tar.gz": "gzip", "tar.xz": "xz", "tar.zst": "zstd -q"}[b.Format]
		cmd = exec.Command("tar", "-I", tool+" "+level, "-cf", tmp, "payload", "checksums.sha256")
	default:
		return a, errors.New("unsupported archive")
	}
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	cmd.Env = plugin.Environment(nil)
	if err := plugin.Run(ctx, cmd); err != nil {
		return a, fmt.Errorf("archive_create_failed format=%s: %v", b.Format, err)
	}
	path := filepath.Join(dir, tmp)
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return a, errors.New("archive_create_failed empty output")
	}
	digest, err := Digest(ctx, path)
	if err != nil {
		return a, err
	}
	a = manifest.Artifact{Layout: "archive", Format: b.Format, File: "backup." + b.Format, Level: &b.Level, SHA256: digest}
	if err = os.Rename(path, filepath.Join(dir, a.File)); err != nil {
		return a, err
	}
	for _, p := range []string{"payload", "checksums.sha256"} {
		if err = os.RemoveAll(filepath.Join(dir, p)); err != nil {
			return a, err
		}
	}
	return a, nil
}
