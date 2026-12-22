package orchestrator

import (
	"context"
	"fmt"
	"time"

	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/observability"
	"github.com/Nodsoft/Backmaster/internal/policy"
)

type Driver interface {
	Prepare(context.Context, string, string) error
}
type LegacyExporter interface {
	Latest(context.Context) (int64, bool, error)
	Serial(context.Context, string) (int64, error)
	Publish(context.Context, string, string) error
	Retain(context.Context, string) error
}

// Ready identifies an immutable backup sealed for publication.
type Ready struct{ Name, Path string }

type StageStore interface {
	Pending(context.Context) (Ready, error)
	Create(context.Context, string, func(string) error) (Ready, error)
	Remove(Ready) error
}
type Job struct {
	Config   *config.Instance
	Driver   Driver
	Exporter LegacyExporter
	Stages   StageStore
	Now      func() time.Time
	Hostname func() (string, error)
	Log      observability.Log
}

// Locked runs exactly one transaction inside Consul's child process.
func (j Job) Locked(ctx context.Context, force bool) error {
	r, err := j.Stages.Pending(ctx)
	if err != nil {
		return err
	}
	if r.Path != "" {
		j.Log.Print("level=warning action=export_resume stage=%s", r.Path)
	} else {
		if !force {
			latest, found, e := j.Exporter.Latest(ctx)
			if e != nil {
				return fmt.Errorf("exporter_latest_failed: %v", e)
			}
			if found {
				now := j.Now().Unix()
				j.Log.Print("level=info latest_backup_epoch=%d age_seconds=%d", latest, now-latest)
				if policy.Fresh(now, latest, j.Config.MaxAge) {
					j.Log.Print("level=info result=skipped reason=fresh_backup_exists")
					return nil
				}
			} else {
				j.Log.Print("level=info message=no_completed_backup")
			}
		}
		suffix := j.Config.Suffix
		if j.Config.SuffixMode == "hostname" {
			suffix, err = j.Hostname()
			if err != nil {
				return err
			}
		}
		name, e := policy.Name(j.Now(), j.Config.Mode, suffix, func(day string) (int64, error) { return j.Exporter.Serial(ctx, day) })
		if e != nil {
			return fmt.Errorf("resolve_backup_name: %v", e)
		}
		j.Log.Print("level=info action=prepare_start driver=%s backup_name=%s", j.Config.Driver, name)
		start := time.Now()
		r, err = j.Stages.Create(ctx, name, func(dir string) error { return j.Driver.Prepare(ctx, name, dir) })
		if err != nil {
			return err
		}
		j.Log.Print("level=info action=prepare_complete driver=%s stage=%s duration_seconds=%.3f", j.Config.Driver, r.Path, time.Since(start).Seconds())
	}

	if err = ctx.Err(); err != nil {
		return err
	}
	j.Log.Print("level=info action=export_start exporter=%s backup_name=%s", j.Config.Exporter, r.Name)
	if err = j.Exporter.Publish(ctx, r.Name, r.Path); err != nil {
		return fmt.Errorf("publish_failed stage=%s: %w", r.Path, err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	j.Log.Print("level=info action=export_complete exporter=%s backup_name=%s", j.Config.Exporter, r.Name)
	if err = j.Stages.Remove(r); err != nil {
		return fmt.Errorf("committed cleanup_failed: %w", err)
	}
	if err = j.Exporter.Retain(ctx, r.Name); err != nil {
		return fmt.Errorf("committed retention_failed: %w", err)
	}
	j.Log.Print("level=info action=retention_complete exporter=%s", j.Config.Exporter)
	return nil
}
