package observability

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

type Log struct {
	Out, Err       io.Writer
	Instance, Node string
}

var sensitive = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://\S+|(?:[^\s=]*(?:password|secret|token|_key|signature|sas|sig))=\S+)`)

func Redact(s string) string {
	return sensitive.ReplaceAllString(strings.NewReplacer("\n", "\\n", "\r", "\\r").Replace(s), "[redacted]")
}
func (l Log) Print(format string, a ...any) { l.write(l.Out, format, a...) }
func (l Log) Error(err error)               { l.write(l.Err, "level=error message=%s", err) }
func (l Log) write(w io.Writer, format string, a ...any) {
	fmt.Fprintf(w, "%s instance=%s node=%s %s\n", time.Now().Format(time.RFC3339), Redact(l.Instance), Redact(l.Node), Redact(fmt.Sprintf(format, a...)))
}
