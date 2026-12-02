// Package governments reads the source registry (sources.yaml from union-county-records): one
// entry per government in Union County, NJ, with its website platform and status.
//
// The Python tool also reports which governments have a collection adapter. That lives in the
// Python code and is not ported, so this package reports only what sources.yaml says.
package governments

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// StatusWorking is the status of a government the pipeline collects by default.
const StatusWorking = "working"

// Government is one entry of the governments list in sources.yaml.
type Government struct {
	ID       string `yaml:"id" json:"id"`
	Name     string `yaml:"name" json:"name"`
	Type     string `yaml:"type" json:"type"`
	Platform string `yaml:"platform" json:"platform"`
	Status   string `yaml:"status" json:"status"`
	IndexURL string `yaml:"index_url" json:"index_url"`
	Verify   bool   `yaml:"verify" json:"verify"`
	Notes    string `yaml:"notes" json:"notes"`
}

type registry struct {
	Governments []Government `yaml:"governments"`
}

// Load reads the governments from a sources.yaml file.
func Load(path string) ([]Government, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var reg registry
	if err := yaml.Unmarshal(raw, &reg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, g := range reg.Governments {
		if g.ID == "" {
			return nil, fmt.Errorf("%s: a government has no id", path)
		}
		if seen[g.ID] {
			return nil, fmt.Errorf("%s: duplicate id %q", path, g.ID)
		}
		seen[g.ID] = true
	}
	return reg.Governments, nil
}

// Working keeps the governments whose status is working.
func Working(all []Government) []Government {
	var out []Government
	for _, g := range all {
		if g.Status == StatusWorking {
			out = append(out, g)
		}
	}
	return out
}

// Table is a plain-text table of the governments with a footer count.
func Table(list []Government) string {
	cols := []string{"id", "type", "platform", "status", "verify", "index_url"}
	rows := [][]string{cols}
	for _, g := range list {
		verify := "false"
		if g.Verify {
			verify = "true"
		}
		rows = append(rows, []string{g.ID, g.Type, g.Platform, g.Status, verify, g.IndexURL})
	}
	widths := make([]int, len(cols))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], len(cell))
		}
	}
	var lines []string
	for n, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = cell + strings.Repeat(" ", widths[i]-len(cell))
		}
		lines = append(lines, strings.TrimRight(strings.Join(cells, "  "), " "))
		if n == 0 {
			lines = append(lines, strings.Repeat("-", len(lines[0])))
		}
	}
	working := len(Working(list))
	lines = append(lines, "", fmt.Sprintf("%d governments, %d working", len(list), working))
	return strings.Join(lines, "\n")
}
