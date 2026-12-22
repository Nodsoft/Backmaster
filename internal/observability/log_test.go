package observability

import (
	"errors"
	"strings"
	"testing"
)

func TestLog(t *testing.T) {
	var b strings.Builder
	l := Log{&b, &b, "test", "node\ninjected"}
	l.Print("action=start url=https://host/?sig=hidden PASSWORD=hidden RCLONE_CONFIG_REMOTE_KEY=hidden")
	l.Error(errors.New("AZCOPY_SAS_TOKEN=hidden"))
	if strings.Contains(b.String(), "hidden") || strings.Count(b.String(), "\n") != 2 || !strings.Contains(b.String(), "action=start") {
		t.Fatal(b.String())
	}
}
