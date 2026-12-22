package manifest

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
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
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func Read(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if m.Schema < 0 || m.Schema > 2 || !validName.MatchString(m.Name) || m.Epoch < 0 {
		return m, errors.New("invalid manifest metadata")
	}
	if m.Schema == 2 && (m.Instance == "" || m.Driver == "" || m.Node == "" || m.Epoch == 0) {
		return m, errors.New("incomplete schema 2 manifest")
	}
	a := m.Artifact
	switch a.Layout {
	case "":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil || fields["artifact"] != nil {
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
	return os.WriteFile(path, append(b, '\n'), 0600)
}
