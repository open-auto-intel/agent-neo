// Package neomd parses and manages NEO.md files.
// NEO.md is the contract between a service and neo-agent.
// Day 1 it's a simple goal + constraints. The agent updates it
// with learned operational knowledge over time.
package neomd

import (
	"os"
	"path/filepath"
	"strings"
)

// NeoMD represents a parsed NEO.md file.
type NeoMD struct {
	Path        string // filesystem path to the NEO.md
	Service     string // service name (derived from parent dir)
	Raw         string // raw file contents
	Goal        string // extracted ## Goal section
	Directive   string // extracted ## Directive section
	Constraints string // extracted ## Constraints section
}

// Load reads and parses a NEO.md file.
func Load(path string) (*NeoMD, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	raw := string(data)
	service := filepath.Base(filepath.Dir(path))

	neo := &NeoMD{
		Path:        path,
		Service:     service,
		Raw:         raw,
		Goal:        extractSection(raw, "## Goal"),
		Directive:   extractSection(raw, "## Directive"),
		Constraints: extractSection(raw, "## Constraints"),
	}

	return neo, nil
}

// Update appends content to a named section, or creates it if missing.
func (n *NeoMD) Update(section, content string) error {
	header := "## " + section
	if idx := strings.Index(n.Raw, header); idx >= 0 {
		// Find end of section (next ## or EOF)
		rest := n.Raw[idx+len(header):]
		nextH2 := strings.Index(rest[1:], "\n## ")
		var insertAt int
		if nextH2 >= 0 {
			insertAt = idx + len(header) + 1 + nextH2
		} else {
			insertAt = len(n.Raw)
		}
		n.Raw = n.Raw[:insertAt] + "\n" + content + "\n" + n.Raw[insertAt:]
	} else {
		n.Raw += "\n" + header + "\n" + content + "\n"
	}

	return os.WriteFile(n.Path, []byte(n.Raw), 0644)
}

// extractSection pulls the content under a ## header until the next ## or EOF.
func extractSection(raw, header string) string {
	idx := strings.Index(raw, header)
	if idx < 0 {
		return ""
	}
	rest := raw[idx+len(header):]
	nextH2 := strings.Index(rest[1:], "\n## ")
	if nextH2 >= 0 {
		rest = rest[:nextH2+1]
	}
	return strings.TrimSpace(rest)
}

// Discover finds all NEO.md files in the given directories.
func Discover(dirs []string) ([]*NeoMD, error) {
	var results []*NeoMD
	for _, dir := range dirs {
		path := filepath.Join(dir, "NEO.md")
		if _, err := os.Stat(path); err != nil {
			continue
		}
		neo, err := Load(path)
		if err != nil {
			continue
		}
		results = append(results, neo)
	}
	return results, nil
}
