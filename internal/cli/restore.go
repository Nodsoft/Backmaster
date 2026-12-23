package cli

import (
	"fmt"
	"github.com/Nodsoft/Backmaster/internal/manifest"
	"path/filepath"
	"strings"
)

type Restore struct {
	Name, Source, Selection, Target, TargetConfig, Lock, Conflict, Keep, Dry string
	DriverArgs                                                               []string
}

func parseRestore(req *Request, args []string) error {
	r := &req.Restore
	set := func(p *string, v string) bool {
		if *p != "" || v == "" {
			return false
		}
		*p = v
		return true
	}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" {
			if len(args) == 0 {
				return ErrUsage
			}
			r.DriverArgs = args
			break
		}
		var field *string
		var value string
		switch a {
		case "--locked":
			if req.Locked {
				return ErrUsage
			}
			req.Locked = true
			continue
		case "--latest":
			field, value = &r.Selection, "latest"
		case "--remote":
			field, value = &r.Source, "remote"
		case "--offline":
			field, value = &r.Lock, "offline"
		case "--overwrite":
			field, value = &r.Conflict, "replace"
		case "--keep-stage":
			field, value = &r.Keep, "always"
		case "--no-keep-stage":
			field, value = &r.Keep, "never"
		case "--dry-run":
			field, value = &r.Dry, "true"
		case "--local", "--target", "--target-config", "--lock-mode", "--conflict":
			if len(args) == 0 || strings.HasPrefix(args[0], "-") {
				return ErrUsage
			}
			value, args = args[0], args[1:]
			switch a {
			case "--local":
				field = &r.Source
				if value != "" {
					p, e := filepath.Abs(value)
					if e != nil {
						return e
					}
					value = p
				}
			case "--target":
				field = &r.Target
			case "--target-config":
				field = &r.TargetConfig
			case "--lock-mode":
				field = &r.Lock
			case "--conflict":
				field = &r.Conflict
			}
		default:
			if !manifest.ValidName(a) || !set(&r.Name, a) {
				return ErrUsage
			}
			field, value = &r.Selection, "named"
		}
		if !set(field, value) {
			return ErrUsage
		}
	}
	if r.Target != "" && r.TargetConfig != "" || r.Source != "" && r.Source != "remote" && r.Selection != "" {
		return ErrUsage
	}
	return nil
}

// Resolve applies source-instance policy once, before acquiring the locks.
func (r Restore) Resolve(env map[string]string) (Restore, error) {
	// A stored policy may preview a replacement, but only the caller
	// can authorize it for this invocation.
	replaceRequested := r.Conflict == "replace"
	def := func(p *string, k, v string) {
		if *p == "" {
			*p = env["RESTORE_"+k]
			if *p == "" {
				*p = v
			}
		}
	}
	if r.Target == "" && r.TargetConfig == "" {
		def(&r.Target, "TARGET", "")
		def(&r.TargetConfig, "TARGET_CONFIG", "")
	}
	if r.Selection != "" {
		r.Source = "remote"
	}
	def(&r.Source, "SOURCE", "remote")
	if r.Source == "remote" {
		def(&r.Selection, "SELECTION", "named")
	}
	def(&r.Lock, "LOCK_MODE", "consul")
	def(&r.Conflict, "CONFLICT_POLICY", "reject")
	def(&r.Keep, "KEEP_STAGE", "failure")
	def(&r.Dry, "DRY_RUN", "false")
	switch {
	case r.Source != "remote" && !filepath.IsAbs(r.Source):
		return r, fmt.Errorf("RESTORE_SOURCE requires remote or an absolute local path")
	case r.Lock != "consul" && r.Lock != "offline":
		return r, fmt.Errorf("RESTORE_LOCK_MODE requires consul or offline")
	case r.Lock == "offline" && r.Source == "remote":
		return r, fmt.Errorf("offline locking requires --local DIR")
	case r.Source == "remote" && r.Selection != "named" && r.Selection != "latest":
		return r, fmt.Errorf("RESTORE_SELECTION requires named or latest")
	case r.Selection == "named" && r.Name == "":
		return r, fmt.Errorf("select a backup with NAME, --latest or --local DIR")
	case r.TargetConfig != "" && r.Target != "":
		return r, fmt.Errorf("choose either RESTORE_TARGET or RESTORE_TARGET_CONFIG")
	case r.TargetConfig != "" && !filepath.IsAbs(r.TargetConfig):
		return r, fmt.Errorf("RESTORE_TARGET_CONFIG requires an absolute path")
	case r.Conflict != "reject" && r.Conflict != "replace":
		return r, fmt.Errorf("RESTORE_CONFLICT_POLICY requires reject or replace")
	case r.Keep != "always" && r.Keep != "failure" && r.Keep != "never":
		return r, fmt.Errorf("RESTORE_KEEP_STAGE requires always, failure or never")
	case r.Dry != "true" && r.Dry != "false":
		return r, fmt.Errorf("RESTORE_DRY_RUN requires true or false")
	case r.Conflict == "replace" && !replaceRequested && r.Dry != "true":
		return r, fmt.Errorf("RESTORE_CONFLICT_POLICY=replace requires explicit --overwrite or --conflict replace")
	}
	return r, nil
}
