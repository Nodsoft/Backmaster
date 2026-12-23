package cli

import "errors"

const Usage = `Usage:
  backmaster run INSTANCE [--force]
  backmaster restore INSTANCE (NAME | --latest | --local DIR) [--remote]
      [--target INSTANCE | --target-config ABSOLUTE_FILE]
      [--offline | --lock-mode consul|offline] [--overwrite | --conflict reject|replace]
      [--dry-run] [--keep-stage | --no-keep-stage] [-- DRIVER_OPTIONS...]
      Preview with --dry-run. Replacement can modify cluster-wide roles and tablespaces.
      Offline restores require a local backup and all other writers stopped.
  backmaster health INSTANCE
  backmaster connectivity INSTANCE
  backmaster driver INSTANCE VERB [ARG...]
  backmaster exporter INSTANCE VERB [ARG...]
  backmaster check-config INSTANCE|--all
  backmaster --version
`

var ErrUsage = errors.New("invalid usage")

type Request struct {
	Restore           Restore
	Command, Instance string
	Args              []string
	Force, Locked     bool
}

func Parse(args []string) (Request, error) {
	var r Request
	if len(args) == 0 {
		return r, ErrUsage
	}
	r.Command = args[0]
	if len(args) > 1 {
		r.Instance = args[1]
	}
	switch r.Command {
	case "restore":
		if r.Instance == "" {
			return r, ErrUsage
		}
		err := parseRestore(&r, args[2:])
		return r, err
	case "-h", "--help", "--version":
		if len(args) != 1 {
			return r, ErrUsage
		}
	case "health", "connectivity", "check-config":
		if len(args) != 2 || r.Instance == "" {
			return r, ErrUsage
		}
	case "driver", "exporter":
		if len(args) < 3 || r.Instance == "" || args[2] == "" {
			return r, ErrUsage
		}
		r.Args = args[2:]
	case "run":
		if r.Instance == "" || len(args) > 3 {
			return r, ErrUsage
		}
		if len(args) > 2 {
			switch args[2] {
			case "--force":
				r.Force = true
			case "--locked":
				r.Locked = true
			case "":
				return r, ErrUsage
			default:
				return r, errors.New("unknown_argument")
			}
		}
	default:
		return r, ErrUsage
	}
	return r, nil
}
