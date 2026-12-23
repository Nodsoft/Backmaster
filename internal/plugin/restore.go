package plugin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Nodsoft/Backmaster/internal/manifest"
	"github.com/Nodsoft/Backmaster/internal/policy"
)

func (p Client) LatestBackup(ctx context.Context) (string, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	b := result{limit: 512}
	if err := p.call(ctx, false, "", &b, "latest-backup"); err != nil {
		return "", 0, err
	}
	epoch, name, ok := strings.Cut(strings.TrimSuffix(b.buf.String(), "\n"), "\t")
	n, e := policy.Number(epoch, false)
	if !ok || e != nil || !manifest.ValidName(name) {
		return "", 0, fmt.Errorf("invalid latest-backup response")
	}
	return name, n, nil
}
func (p Client) Fetch(ctx context.Context, name, dir string) error {
	return p.call(ctx, false, name, nil, "fetch", name, dir)
}
func (p Client) Recover(ctx context.Context, verb, name, dir string, args []string) error {
	return p.call(ctx, true, name, nil, append([]string{verb, dir}, args...)...)
}
