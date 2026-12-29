package main

import (
	"net/url"
	"strings"
)

type node struct {
	Link     string `json:"link"`
	Title    string `json:"title"`
	Endpoint string `json:"detail"`
}
type imports struct {
	Nodes      []node `json:"nodes"`
	Added      int    `json:"added"`
	Duplicates int    `json:"duplicates"`
	Invalid    int    `json:"invalid"`
	Error      string `json:"error,omitempty"`
}

// Preserve input order: the first stored link is the selected node. Names
// are display-only. A renamed or reordered copy does not create a new node.
func parseLinks(input string) imports {
	result := imports{Nodes: []node{}}
	seen := make(map[string]bool)
	for _, line := range strings.FieldsFunc(input, func(c rune) bool { return c == '\r' || c == '\n' }) {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" {
			continue
		}
		if len(line) > 4096 || len(result.Nodes) >= 100 {
			result.Invalid++
			result.Error = "最多 100 个节点，每条不超过 4096 字节"
			continue
		}
		if _, err := config(line); err != nil {
			result.Invalid++
			result.Error = err.Error()
			continue
		}
		u, _ := url.Parse(line)
		name := strings.TrimSpace(u.Fragment)
		if name == "" {
			name = u.Hostname()
		}
		u.Fragment = ""
		u.RawFragment = ""
		u.RawQuery = u.Query().Encode()
		key := u.String()
		if seen[key] {
			result.Duplicates++
			continue
		}
		seen[key] = true
		result.Nodes = append(result.Nodes, node{line, name, u.Host})
		result.Added++
	}
	return result
}
