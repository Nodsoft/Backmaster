package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
)

type Artifact struct {
	Layout string `json:"layout"`
	Format string `json:"format,omitempty"`
	File   string `json:"file,omitempty"`
	Level  *int   `json:"compression_level,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}
type Manifest struct {
	Schema   int      `json:"schema"`
	Name     string   `json:"backup_name"`
	Instance string   `json:"instance"`
	Driver   string   `json:"driver"`
	Node     string   `json:"node"`
	Epoch    int64    `json:"created_epoch"`
	Artifact Artifact `json:"artifact"`
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func ValidName(name string) bool { return validName.MatchString(name) }

var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Shell exporters use jq, which looks up keys by exact name. Go's struct
// decoder also folds case and merges repeated objects. Reject ambiguous
// metadata before either reader can choose a different backup or layout.
func fields(data []byte, known ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("expected manifest object")
	}
	out := make(map[string]json.RawMessage)
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok || out[key] != nil {
			return nil, errors.New("invalid or duplicate manifest field")
		}
		for _, name := range known {
			if key != name && strings.EqualFold(key, name) {
				return nil, errors.New("incorrectly cased manifest field")
			}
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, err
		}
		out[key] = raw
	}
	_, err := d.Token()
	return out, err
}

func Read(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	root, err := fields(data, "schema", "backup_name", "instance", "driver", "node", "created_epoch", "artifact")
	if err != nil {
		return m, err
	}
	if raw, ok := root["artifact"]; ok {
		if _, err := fields(raw, "layout", "format", "file", "compression_level", "sha256"); err != nil {
			return m, err
		}
	}
	if m.Schema < 0 || m.Schema > 2 || !validName.MatchString(m.Name) ||
		root["created_epoch"] == nil || string(root["created_epoch"]) == "null" ||
		m.Epoch < 0 || m.Epoch > 999999999999999 {
		return m, errors.New("invalid manifest metadata")
	}
	if m.Schema == 2 && (m.Instance == "" || m.Driver == "" || m.Node == "" || m.Epoch == 0) {
		return m, errors.New("incomplete schema 2 manifest")
	}
	a := m.Artifact
	switch a.Layout {
	case "":
		if root["artifact"] != nil {
			return m, errors.New("invalid artifact")
		}
		m.Artifact.Layout = "files"
	case "files":
	case "archive":
		switch a.Format {
		case "zip", "tar.gz", "tar.xz", "tar.zst":
		default:
			return m, errors.New("invalid archive format")
		}
		if a.File != "backup."+a.Format || a.Level == nil || !digest.MatchString(a.SHA256) {
			return m, errors.New("invalid archive")
		}
	default:
		return m, errors.New("unsupported layout")
	}
	return m, nil
}

func (m Manifest) Write(path string) error {
	m.Schema = 2
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}
