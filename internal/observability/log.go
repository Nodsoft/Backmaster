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

// Diagnostics may contain quoted values with spaces, headers, or JSON.
// Once a credential starts, suppress the rest of that line rather than
// guessing where the secret ends. Keep the preceding diagnostic intact.
var sensitive = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://\S+|(?:[\w.-]*(?:password|secret|token|_key|accountkey|signature|sas|sig|authorization)["']?\s*[:=]|--(?:password|token|secret)\s+).*)`)
var escapeLines = strings.NewReplacer("\n", "\\n", "\r", "\\r")

func Redact(s string) string {
	return sensitive.ReplaceAllString(escapeLines.Replace(s), "[redacted]")
}
func (l Log) Print(format string, a ...any) { l.write(l.Out, format, a...) }
func (l Log) Error(err error)               { l.write(l.Err, "level=error message=%s", err) }
func (l Log) write(w io.Writer, format string, a ...any) {
	fmt.Fprintf(w, "%s instance=%s node=%s %s\n", time.Now().Format(time.RFC3339), Redact(l.Instance), Redact(l.Node), Redact(fmt.Sprintf(format, a...)))
}
