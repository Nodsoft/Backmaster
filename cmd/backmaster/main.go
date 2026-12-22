package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Nodsoft/Backmaster/internal/archive"
	"github.com/Nodsoft/Backmaster/internal/cli"
	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/lock"
	"github.com/Nodsoft/Backmaster/internal/observability"
	"github.com/Nodsoft/Backmaster/internal/orchestrator"
	"github.com/Nodsoft/Backmaster/internal/plugin"
	"github.com/Nodsoft/Backmaster/internal/stage"
)

var version = "dev"

func main() { os.Exit(run(os.Args[1:])) }
func root(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func run(args []string) int {
	r, e := cli.Parse(args)
	if errors.Is(e, cli.ErrUsage) {
		fmt.Fprint(os.Stderr, cli.Usage)
		return 64
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	cfg := root("BACKMASTER_CONFIG_ROOT", "/etc/backmaster")
	install := root("BACKMASTER_INSTALL_ROOT", "/usr/lib/backmaster")
	switch r.Command {
	case "-h", "--help":
		fmt.Print(cli.Usage)
		return 0
	case "--version":
		fmt.Println("backmaster", version)
		return 0
	case "check-config":
		return check(cfg, install, r.Instance)
	}
	log := observability.Log{Out: os.Stdout, Err: os.Stderr, Instance: r.Instance, Node: "unknown"}
	if r.Command == "restore" {
		if err := restore(r, args, cfg, install, log); err != nil {
			log.Error(err)
			return plugin.Status(err)
		}
		return 0
	}
	c, e := config.Load(cfg, install, r.Instance)
	if e != nil {
		log.Error(e)
		return 1
	}
	log.Node = c.Node
	if e = dispatch(r, c, log); e != nil {
		log.Error(e)
		return plugin.Status(e)
	}
	return 0
}

func check(cfg, install, id string) int {
	ids := []string{id}
	if id == "--all" {
		files, e := os.ReadDir(filepath.Join(cfg, "instances.d"))
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			return 1
		}
		ids = nil
		for _, f := range files {
			if strings.HasSuffix(f.Name(), ".env") {
				ids = append(ids, strings.TrimSuffix(f.Name(), ".env"))
			}
		}
		if len(ids) == 0 {
			fmt.Fprintln(os.Stderr, "no instance files")
			return 1
		}
	}
	status := 0
	for _, name := range ids {
		if _, e := config.Load(cfg, install, name); e != nil {
			fmt.Fprintf(os.Stderr, "%s: %s\n", name, observability.Redact(e.Error()))
			status = 1
		} else {
			fmt.Println(name, "OK")
		}
	}
	return status
}

func dispatch(r cli.Request, c *config.Instance, log observability.Log) error {
	client := plugin.Client{Config: c, Log: log}
	if r.Command == "driver" || r.Command == "exporter" {
		cmd := client.Command(r.Command == "driver", "", r.Args...)
		return syscall.Exec(cmd.Path, cmd.Args, cmd.Env)
	}
	if r.Command == "run" && !r.Locked {
		log.Print("level=info action=lock_acquire key=%s", c.LockKey)
		return lock.Acquire(c, r.Force)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	stages := stage.Store{Parent: c.State, Instance: c.Name, Driver: c.Driver, Node: c.Node, Now: time.Now, Archiver: archive.Builder{Format: c.Format, Level: c.Level}}
	if r.Command != "run" {
		if r.Command == "health" {
			if pending, e := stages.Inspect(); e != nil {
				return fmt.Errorf("pending_stage_invalid: %w", e)
			} else if pending.Path != "" {
				age := int64(0)
				if st, e := os.Stat(pending.Path); e == nil {
					age = int64(time.Since(st.ModTime()).Seconds())
				}
				log.Print("level=warning action=pending_stage stage=%s age_seconds=%d", pending.Path, age)
			}
		}
		return client.Check(ctx, r.Command+"check")
	}
	if err := lock.CheckHandoff(c); err != nil {
		return err
	}
	if started, e := strconv.ParseInt(os.Getenv("BACKMASTER_LOCK_STARTED"), 10, 64); e == nil {
		log.Print("level=info action=lock_acquired duration_seconds=%.3f", time.Since(time.Unix(0, started)).Seconds())
	}
	job := orchestrator.Job{Config: c, Driver: client, Exporter: client, Stages: stages, Now: time.Now, Log: log, Hostname: func() (string, error) {
		h, err := os.Hostname()
		short, _, _ := strings.Cut(h, ".")
		return short, err
	}}
	return job.Locked(ctx, os.Getenv("FORCE_BACKUP") == "1")
}
