package manifest

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestManifest(t *testing.T) {
	b, e := os.ReadFile("../../protocol/v1/fixtures/legacy.json")
	if e != nil {
		t.Fatal(e)
	}
	if m, e := Read(b); e != nil || m.Artifact.Layout != "files" {
		t.Fatal(m, e)
	}
	n := 0
	for _, a := range []Artifact{{Layout: "files"}, {Layout: "archive", Format: "zip", File: "backup.zip", Level: &n, SHA256: strings.Repeat("a", 64)}} {
		m := Manifest{Schema: 2, Name: "test", Instance: "test", Driver: "pg", Node: "node", Epoch: 1, Artifact: a}
		p := t.TempDir() + "/manifest.json"
		if e := m.Write(p); e != nil {
			t.Fatal(e)
		}
		b, _ := os.ReadFile(p)
		if want, e := Read(b); e != nil || !reflect.DeepEqual(m, want) {
			t.Fatal(string(b), e)
		}
	}
	for _, s := range []string{`{`, `{"backup_name":".."}`, `{"backup_name":"x","schema":2}`, `{"backup_name":"x","schema":3}`, `{"backup_name":"x","artifact":null}`, `{"backup_name":"x","artifact":{"layout":"bad"}}`, `{"backup_name":"x","artifact":{"layout":"archive"}}`, `{"backup_name":"x","artifact":{"layout":"archive","format":"zip","file":"../x"}}`} {
		if _, e := Read([]byte(s)); e == nil {
			t.Error(s)
		}
	}
}
func FuzzManifest(f *testing.F) {
	f.Add([]byte(`{"backup_name":"x"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, e := Read(b); e == nil {
			r, _ := json.Marshal(m)
			if _, e = Read(r); e != nil {
				t.Fatal(e)
			}
		}
	})
}
