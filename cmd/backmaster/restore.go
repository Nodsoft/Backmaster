package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Nodsoft/Backmaster/internal/cli"
	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/lock"
	"github.com/Nodsoft/Backmaster/internal/observability"
	"github.com/Nodsoft/Backmaster/internal/orchestrator"
	"github.com/Nodsoft/Backmaster/internal/plugin"
	"github.com/Nodsoft/Backmaster/internal/stage"
)

func restore(r cli.Request, argv []string, cfg, install string, log observability.Log) error {
	src, e := config.LoadTarget(cfg, install, r.Instance)
	if e != nil {
		return e
	}
	log.Node = src.Node
	p, e := r.Restore.Resolve(src.Env)
	if e != nil {
		return e
	}
	target := src
	if p.Target != "" {
		target, e = config.LoadTarget(cfg, install, p.Target)
		if e != nil {
			return e
		}
		if target.Driver != src.Driver {
			return fmt.Errorf("restore target driver mismatch")
		}
	}
	if p.Source == "remote" {
		src, e = config.Load(cfg, install, r.Instance)
		if e != nil {
			return e
		}
	}
	delete(target.Env, "BACKMASTER_TARGET_FILE")
	if p.TargetConfig != "" {
		p.TargetConfig, e = filepath.EvalSymlinks(p.TargetConfig)
		if e != nil {
			return e
		}
		target.Env["BACKMASTER_TARGET_FILE"] = p.TargetConfig
	}
	if p.Lock == "consul" {
		if e = lock.Restore(src, target, argv, r.Locked); e != nil || !r.Locked {
			return e
		}
	} else if r.Locked {
		return fmt.Errorf("unexpected offline handoff")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer stop()
	target.State, e = filepath.Abs(target.State)
	if e != nil {
		return e
	}
	target.Env["BACKMASTER_STATE_DIRECTORY"] = target.State
	if e = os.MkdirAll(target.State, 0750); e != nil {
		return e
	}
	l, e := os.OpenFile(filepath.Join(target.State, ".restore.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer l.Close()
	if e = syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return fmt.Errorf("restore busy: %w", e)
	}
	if p.TargetConfig != "" {
		// Different source instances can restore into the same policy file.
		// Coordinate them even in offline mode without writing next to it.
		file, err := os.Open(p.TargetConfig)
		if err != nil {
			return err
		}
		defer file.Close()
		if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("invalid target policy file")
		}
		if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return fmt.Errorf("target configuration busy: %w", err)
		}
		target.Env["DRIVER_CONFIG"] = p.TargetConfig
		delete(target.Env, "DRIVER_SECRET_FILE")
	}
	target.Env["RESTORE_SOURCE_INSTANCE"] = src.Name
	st := stage.Store{Instance: src.Name, Driver: src.Driver}
	return (orchestrator.RestoreJob{Policy: p, Parent: target.State, Log: log, Env: target.Env,
		Exporter: plugin.Client{Config: src, Log: log}, Driver: plugin.Client{Config: target, Log: log},
		Import: stage.Import, Open: st.OpenBackup}).Locked(ctx)
}
