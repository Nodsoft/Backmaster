package orchestrator

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Nodsoft/Backmaster/internal/config"
	"github.com/Nodsoft/Backmaster/internal/observability"
)

// model records external effects. Locked is the production transition function.
type model struct {
	cancel   context.CancelFunc
	pending  Ready
	trace    []string
	fail     string
	latest   int64
	prepares int
}

func (m *model) step(s string) error {
	m.trace = append(m.trace, s)
	if s == m.fail {
		return errors.New(s)
	}
	return nil
}
func (m *model) Pending(context.Context) (Ready, error) { return m.pending, m.step("pending") }
func (m *model) Create(_ context.Context, name string, f func(string) error) (Ready, error) {
	if e := f("payload"); e != nil {
		return Ready{}, e
	}
	if e := m.step("seal"); e != nil {
		return Ready{}, e
	}
	m.pending = Ready{Name: name, Path: name + ".ready"}
	return m.pending, nil
}
func (m *model) Remove(r Ready) error {
	if e := m.step("remove"); e != nil {
		return e
	}
	m.pending = Ready{}
	return nil
}
func (m *model) Prepare(context.Context, string, string) error {
	m.prepares++
	return m.step("prepare")
}
func (m *model) Latest(context.Context) (int64, bool, error) {
	return m.latest, m.latest >= 0, m.step("latest")
}
func (m *model) Serial(context.Context, string) (int64, error) { return 1, m.step("serial") }
func (m *model) Publish(_ context.Context, name, path string) error {
	if m.pending.Name != name || m.pending.Path != path {
		panic("publishing wrong stage")
	}
	if m.cancel != nil {
		m.cancel()
	}
	return m.step("publish")
}
func (m *model) Retain(context.Context, string) error {
	if m.pending.Path != "" {
		panic("retention before cleanup")
	}
	return m.step("retain")
}

func job(m *model) Job {
	return Job{Driver: m, Stages: m, Exporter: m, Config: &config.Instance{Mode: "daily-serial", SuffixMode: "hostname", MaxAge: 5},
		Now: func() time.Time { return time.Unix(10, 0) }, Hostname: func() (string, error) { return "node", m.step("hostname") },
		Log: observability.Log{Out: io.Discard, Err: io.Discard}}
}
func TestTransitions(t *testing.T) {
	for _, tc := range []struct {
		fail   string
		latest int64
		force  bool
		trace  string
		ready  bool
	}{
		{"", 10, false, "pending latest", false},
		{"", 11, false, "pending latest hostname serial prepare seal publish remove retain", false},
		{"", -1, false, "pending latest hostname serial prepare seal publish remove retain", false},
		{"", 10, true, "pending hostname serial prepare seal publish remove retain", false},
		{"pending", 0, false, "pending", false},
		{"latest", 0, false, "pending latest", false},
		{"hostname", 0, true, "pending hostname", false},
		{"serial", 0, true, "pending hostname serial", false},
		{"prepare", 0, true, "pending hostname serial prepare", false},
		{"seal", 0, true, "pending hostname serial prepare seal", false},
		{"publish", 0, true, "pending hostname serial prepare seal publish", true},
		{"remove", 0, true, "pending hostname serial prepare seal publish remove", true},
		{"retain", 0, true, "pending hostname serial prepare seal publish remove retain", false},
	} {
		m := &model{latest: tc.latest, fail: tc.fail}
		e := job(m).Locked(context.Background(), tc.force)
		if (e != nil) != (tc.fail != "") || (m.pending.Name != "") != tc.ready || !reflect.DeepEqual(m.trace, strings.Fields(tc.trace)) {
			t.Errorf("%+v: %v %+v", tc, e, m)
		}
	}
}

func TestCancelAfterCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &model{cancel: cancel}
	if e := job(m).Locked(ctx, true); e != context.Canceled || m.pending.Path == "" {
		t.Fatal("lost ready stage on cancellation", e)
	}
}
func TestRecovery(t *testing.T) {
	for failures := 1; failures <= 4; failures++ {
		m := &model{fail: "publish"}
		for i := 0; i <= failures; i++ {
			m.trace = nil
			if i == failures {
				m.fail = ""
			}
			e := job(m).Locked(context.Background(), i%2 == 0)
			if (e == nil) != (i == failures) || m.prepares != 1 {
				t.Fatalf("step %d: %+v %v", i, m, e)
			}
			if i < failures && m.pending.Name != "1970-01-01-001-node" {
				t.Fatal("lost original stage")
			}
			if i > 0 && m.trace[1] != "publish" {
				t.Fatal(m.trace)
			}
		}
		if m.pending.Path != "" || strings.Join(m.trace, " ") != "pending publish remove retain" {
			t.Fatal(m)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := &model{pending: Ready{Name: "old", Path: "old.ready"}}
	if !errors.Is(job(m).Locked(ctx, true), context.Canceled) || len(m.trace) != 1 {
		t.Fatal(m)
	}
}
