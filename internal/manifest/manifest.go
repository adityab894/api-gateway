// Package manifest parses and validates schemasync.yaml consumer manifests.
package manifest

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// UseEntry declares a single asset dependency in a consumer manifest.
type UseEntry struct {
	Asset  string `yaml:"asset"`
	Access string `yaml:"access"`
}

// Manifest represents the contents of a schemasync.yaml or schemasync.yml file.
type Manifest struct {
	Consumer string     `yaml:"consumer"`
	Owner    string     `yaml:"owner"`
	Repo     string     `yaml:"repo,omitempty"`
	Uses     []UseEntry `yaml:"uses"`
	FilePath string     `yaml:"-"`
}

// ParseFile reads and validates a manifest from path.
func ParseFile(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest %s: %w", path, err)
	}
	return ParseBytes(path, data)
}

// ParseBytes unmarshals and validates YAML manifest bytes, attributing errors to path.
func ParseBytes(path string, data []byte) (Manifest, error) {
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	m.FilePath = path
	if err := Validate(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Validate checks required fields and asset URN format on a Manifest.
func Validate(m Manifest) error {
	name := m.FilePath
	if name == "" {
		name = "<memory>"
	}
	if strings.TrimSpace(m.Consumer) == "" {
		return fmt.Errorf("manifest %s: consumer is required", name)
	}
	if strings.TrimSpace(m.Owner) == "" {
		return fmt.Errorf("manifest %s: owner is required", name)
	}
	if len(m.Uses) == 0 {
		return fmt.Errorf("manifest %s: uses must declare at least one asset", name)
	}
	for i, u := range m.Uses {
		if err := ValidateURN(u.Asset); err != nil {
			return fmt.Errorf("manifest %s: uses[%d]: %w", name, i, err)
		}
		if strings.TrimSpace(u.Access) == "" {
			return fmt.Errorf("manifest %s: uses[%d]: access is required", name, i)
		}
	}
	return nil
}

// ValidateURN verifies that raw matches scheme://host/path.
func ValidateURN(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("asset URN is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid asset URN")
	}
	if u.Scheme == "" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, " \t\r\n?#") || strings.Trim(u.Path, "/") == "" {
		return fmt.Errorf("invalid asset URN: must match scheme://host/path without credentials or parameters")
	}
	return nil
}

// Discover walks root and parses every schemasync.yaml or schemasync.yml file found.
func Discover(root string) ([]Manifest, error) {
	var out []Manifest
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		base := d.Name()
		if base == "schemasync.yaml" || base == "schemasync.yml" {
			m, err := ParseFile(path)
			if err != nil {
				return err
			}
			out = append(out, m)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("discover manifests in %s: %w", root, err)
	}
	return out, nil
}
