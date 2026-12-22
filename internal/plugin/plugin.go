package plugin

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/observability"
	"github.com/Nodsoft/Backmaster/internal/policy"
	"io"
	"os/exec"
	"strings"
	"time"
)

type Client struct {
	Config *config.Instance
	Log    observability.Log
}

func (p Client) Command(driver bool, name string, args ...string) *exec.Cmd {
	file := "EXPORTER_EXEC"
	if driver {
		file = "DRIVER_EXEC"
	}
	cmd := exec.Command(p.Config.Env[file], args...)
	// The lock client receives Consul authentication. V1 plugins need only
	// the resolved lock policy, even when the instance contains credentials.
	env := make(map[string]string, len(p.Config.Env))
	for k, v := range p.Config.Env {
		if strings.HasPrefix(k, "CONSUL_") && k != "CONSUL_LOCK_KEY" && k != "CONSUL_LOCK_TIMEOUT" {
			continue
		}
		env[k] = v
	}
	cmd.Env = Environment(env)
	if name != "" {
		cmd.Env = append(cmd.Env, "BACKUP_NAME="+name)
	}
	return cmd
}

// Keep diagnostics separate from query results. Stream redacted lines with a
// fixed memory bound, draining even a misbehaving plugin's oversized line.
func diagnostics(r io.Reader, w io.Writer) {
	s := bufio.NewScanner(r)
	for s.Scan() {
		fmt.Fprintln(w, observability.Redact(s.Text()))
	}
	if s.Err() != nil {
		fmt.Fprintln(w, "plugin diagnostic truncated")
		_, _ = io.Copy(io.Discard, r)
	}
}

func (p Client) call(ctx context.Context, driver bool, name string, out io.Writer, args ...string) error {
	cmd := p.Command(driver, name, args...)
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() { diagnostics(r, p.Log.Err); close(done) }()
	cmd.Stderr = w
	if out == nil {
		cmd.Stdout = w
	} else {
		cmd.Stdout = out
	}
	start := time.Now()
	err := Run(ctx, cmd)
	w.Close()
	<-done
	if args[0] != "healthcheck" && args[0] != "connectivitycheck" {
		p.Log.Print("action=plugin verb=%s protocol_version=1 duration_seconds=%.3f exit_code=%d", args[0], time.Since(start).Seconds(), Status(err))
	}
	if err != nil {
		return fmt.Errorf("%s_failed: %w", args[0], err)
	}
	return nil
}

type result struct {
	buf   bytes.Buffer
	limit int
}

func (r *result) Write(p []byte) (int, error) {
	if r.limit == 0 {
		r.limit = 128
	}
	if r.buf.Len()+len(p) > r.limit {
		return 0, errors.New("oversized query response")
	}
	return r.buf.Write(p)
}
func (p Client) query(ctx context.Context, args ...string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var b result
	err := p.call(ctx, false, "", &b, args...)
	if err != nil {
		return 0, err
	}
	n, err := policy.Number(b.buf.String(), args[0] == "next-serial")
	if err != nil {
		return 0, fmt.Errorf("protocol_error verb=%s: %w", args[0], err)
	}
	return n, nil
}
func (p Client) Latest(ctx context.Context) (int64, bool, error) {
	n, err := p.query(ctx, "latest-epoch")
	if Status(err) == 3 {
		return 0, false, nil
	}
	return n, err == nil, err
}
func (p Client) Serial(ctx context.Context, day string) (int64, error) {
	return p.query(ctx, "next-serial", day)
}
func (p Client) Prepare(ctx context.Context, name, dir string) error {
	return p.call(ctx, true, name, nil, "prepare", dir)
}
func (p Client) Publish(ctx context.Context, name, dir string) error {
	return p.call(ctx, false, name, nil, "publish", dir)
}
func (p Client) Retain(ctx context.Context, name string) error {
	return p.call(ctx, false, name, nil, "retain")
}

func (p Client) Check(ctx context.Context, verb string) error {
	for _, driver := range []bool{true, false} {
		r, w := io.Pipe()
		done := make(chan struct{})
		go func() { diagnostics(r, p.Log.Out); close(done) }()
		err := p.call(ctx, driver, "", w, verb)
		w.Close()
		<-done
		if err != nil {
			if driver {
				return fmt.Errorf("source_failure: %w", err)
			}
			if verb == "healthcheck" && Status(err) == 2 {
				// V1 uses the same critical status for stale and empty destinations.
				// Probe only on failure and preserve the original health status.
				_, found, cause := p.Latest(ctx)
				switch {
				case cause != nil:
					return fmt.Errorf("destination_query_failure (%v): %w", cause, err)
				case !found:
					return fmt.Errorf("empty_catalogue: %w", err)
				default:
					return fmt.Errorf("unhealthy_backup_age: %w", err)
				}
			}
			return fmt.Errorf("destination_failure: %w", err)
		}
	}
	return nil
}
