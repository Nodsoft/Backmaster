package policy

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func Fresh(now, latest, maxAge int64) bool {
	return latest >= 0 && latest <= now && now-latest < maxAge
}

func Number(raw string, serial bool) (int64, error) {
	v := strings.TrimRight(raw, "\n")
	if v == "" || strings.Trim(v, "0123456789") != "" || serial && v[0] == '0' {
		return 0, errors.New("invalid numeric response")
	}
	return strconv.ParseInt(v, 10, 64)
}

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func Name(now time.Time, mode, suffix string, serial func(string) (int64, error)) (string, error) {
	day := now.UTC().Format(time.DateOnly)
	base := day
	switch mode {
	case "daily":
	case "daily-time":
		base = now.UTC().Format("2006-01-02T150405Z")
	case "daily-serial":
		n, err := serial(day)
		if err != nil {
			return "", err
		}
		if n <= 0 {
			return "", errors.New("invalid serial")
		}
		base = fmt.Sprintf("%s-%03d", day, n)
	default:
		return "", errors.New("invalid mode")
	}
	if suffix != "" {
		if !safe.MatchString(suffix) {
			return "", errors.New("invalid_backup_name_part")
		}
		base += "-" + suffix
	}
	return base, nil
}
