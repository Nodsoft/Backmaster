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
	for _, s := range []string{
		`{`, `{"backup_name":"..","created_epoch":1}`,
		`{"backup_name":"x","created_epoch":1,"schema":2}`,
		`{"backup_name":"x","created_epoch":1,"schema":3}`,
		`{"backup_name":"x","created_epoch":1,"artifact":null}`,
		`{"backup_name":"x","created_epoch":1,"artifact":{}}`,
		`{"backup_name":"x","created_epoch":1,"artifact":{"layout":"bad"}}`,
		`{"backup_name":"x","created_epoch":1,"artifact":{"layout":"archive"}}`,
		`{"backup_name":"x","created_epoch":1,"artifact":{"layout":"archive","format":"zip","file":"../x"}}`,
	} {
		if _, e := Read([]byte(s)); e == nil {
			t.Error(s)
		}
	}
}
func TestAmbiguousMetadata(t *testing.T) {
	// jq in the v1 exporters reads exact field names. Go's struct decoder
	// also accepts case-insensitive matches and merges repeated objects.
	for _, data := range []string{
		`{"BACKUP_NAME":"x","created_epoch":1}`,
		`{"backup_name":"one","Backup_Name":"two","created_epoch":1}`,
		`{"backup_name":"one","backup_name":"two","created_epoch":1}`,
		`{"backup_name":"one","created_epoch":1,"artifact":{"layout":"files","LAYOUT":"files"}}`,
		`{"backup_name":"one","created_epoch":1,"artifact":{"layout":"files"},"artifact":{}}`,
		`{"backup_name":"one"}`,
		`{"backup_name":"one","created_epoch":null}`,
		`{"backup_name":"one","created_epoch":1000000000000000}`,
	} {
		if _, err := Read([]byte(data)); err == nil {
			t.Errorf("ambiguous manifest accepted: %s", data)
		}
	}
	if _, err := Read([]byte(`{"backup_name":"one","created_epoch":1,"future_field":{"extra":1},"artifact":{"layout":"files","extra":true}}`)); err != nil {
		t.Fatal("additive metadata", err)
	}
}

func FuzzManifest(f *testing.F) {
	f.Add([]byte(`{"backup_name":"x","created_epoch":1}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, e := Read(b); e == nil {
			r, _ := json.Marshal(m)
			if _, e = Read(r); e != nil {
				t.Fatal(e)
			}
		}
	})
}
