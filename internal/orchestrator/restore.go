package orchestrator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Nodsoft/Backmaster/internal/cli"
	"github.com/Nodsoft/Backmaster/internal/manifest"
	"github.com/Nodsoft/Backmaster/internal/observability"
)

type Retriever interface {
	LatestBackup(context.Context) (string, int64, error)
	Fetch(context.Context, string, string) error
}
type RecoveryDriver interface {
	Recover(context.Context, string, string, string, []string) error
}
type RestoreJob struct {
	Policy   cli.Restore
	Parent   string
	Log      observability.Log
	Exporter Retriever
	Driver   RecoveryDriver
	Import   func(context.Context, string, string) error
	Open     func(context.Context, string, string, int64) (manifest.Manifest, string, error)
	Env      map[string]string
}

func (j RestoreJob) Locked(ctx context.Context) (err error) {
	p := j.Policy
	work, err := os.MkdirTemp(j.Parent, ".restore-")
	if err != nil {
		return err
	}
	defer func() {
		if p.Keep == "always" || err != nil && p.Keep == "failure" {
			j.Log.Print("action=restore_preserved stage=%s", work)
		} else if cleanup := os.RemoveAll(work); cleanup != nil {
			j.Log.Print("action=cleanup_failed stage=%s", work)
			if err == nil {
				err = fmt.Errorf("restore finished but cleanup failed: %w", cleanup)
			}
		}
	}()
	dir := filepath.Join(work, "input")
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	epoch := int64(-1)
	if p.Selection == "latest" {
		p.Name, epoch, err = j.Exporter.LatestBackup(ctx)
		if err != nil {
			return err
		}
	}
	j.Log.Print("action=restore_fetch backup_name=%s target=%s", p.Name, j.Env["INSTANCE_NAME"])
	if p.Source == "remote" {
		err = j.Exporter.Fetch(ctx, p.Name, dir)
	} else {
		err = j.Import(ctx, p.Source, dir)
	}
	if err != nil {
		return fmt.Errorf("retrieve: %w", err)
	}
	m, payload, err := j.Open(ctx, dir, p.Name, epoch)
	if err != nil {
		return fmt.Errorf("restore_integrity_failed: %w", err)
	}
	j.Log.Print("action=restore_verified backup_name=%s producer=%s created_epoch=%d", m.Name, m.Node, m.Epoch)
	j.Env["RESTORE_MANIFEST"] = filepath.Join(dir, "manifest.json")
	j.Env["RESTORE_WORKSPACE"] = work
	j.Env["RESTORE_CONFLICT_POLICY"] = p.Conflict
	j.Env["RESTORE_DRY_RUN"] = p.Dry
	verbs := []string{"restore-plan"}
	if p.Dry != "true" {
		verbs = append(verbs, "restore", "restore-check")
	}
	for _, verb := range verbs {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = j.Driver.Recover(ctx, verb, m.Name, payload, p.DriverArgs); err != nil {
			return fmt.Errorf("phase=%s: %w", verb, err)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	j.Log.Print("action=restore_complete backup_name=%s dry_run=%s", m.Name, p.Dry)
	return nil
}
