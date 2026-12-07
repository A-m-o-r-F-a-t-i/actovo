package client

import (
	"context"
	"sort"
	"strings"
	"unicode"
)

func (m *Manager) Search(ctx context.Context, query, server string, limit int) ([]ToolSummary, error) {
	return m.SearchFiltered(ctx, query, server, limit, nil)
}

// SearchFiltered is the slice-only compatibility entrypoint. Tool-facing callers
// use SearchCatalogsFiltered so unknown/stale catalogs remain explicit.
func (m *Manager) SearchFiltered(ctx context.Context, query, server string, limit int, allow func(string) bool) ([]ToolSummary, error) {
	result, err := m.SearchCatalogsFiltered(ctx, query, server, limit, allow)
	return result.Tools, err
}

func (m *Manager) searchServers(name string) ([]ServerConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if name != "" {
		cfg, exists := m.servers[name]
		if !exists {
			return nil, newError("MCP_SERVER_NOT_FOUND", "dynamic MCP server not found", false, map[string]any{"server": name}, nil)
		}
		if !cfg.Enabled {
			return nil, newError("MCP_SERVER_DISABLED", "dynamic MCP server is disabled", false, map[string]any{"server": name}, nil)
		}
		return []ServerConfig{cfg}, nil
	}
	configs := make([]ServerConfig, 0, len(m.servers))
	for _, cfg := range m.servers {
		if cfg.Enabled {
			configs = append(configs, cfg)
		}
	}
	sort.Slice(configs, func(i, j int) bool { return configs[i].Name < configs[j].Name })
	return configs, nil
}

var searchStopWords = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "are": {}, "be": {}, "been": {}, "being": {},
	"call": {}, "calls": {}, "can": {}, "could": {}, "did": {}, "do": {}, "does": {},
	"exact": {}, "for": {}, "from": {}, "is": {}, "may": {}, "might": {}, "must": {},
	"no": {}, "not": {}, "of": {}, "on": {}, "or": {}, "please": {}, "should": {},
	"that": {}, "the": {}, "these": {}, "this": {}, "those": {}, "to": {}, "tool": {},
	"tools": {}, "use": {}, "used": {}, "using": {}, "was": {}, "were": {}, "would": {},
}

func toolMatch(query string, tool Tool) (int, string) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "*" {
		return 1, "wildcard"
	}
	name := strings.ToLower(tool.Name)
	title := strings.ToLower(tool.Title)
	description := strings.ToLower(tool.Description)
	if name == query {
		return 1000, "exact_name"
	}
	if title == query {
		return 950, "exact_title"
	}
	tokens := meaningfulSearchTokens(query)
	if len(tokens) == 0 {
		return 0, "none"
	}
	if query != "" && strings.Contains(name, query) {
		return 800, "name_phrase"
	}
	if query != "" && strings.Contains(title, query) {
		return 700, "title_phrase"
	}
	strong, weak, identifier := 0, 0, false
	for _, token := range tokens {
		inNameOrTitle := strings.Contains(name, token) || strings.Contains(title, token)
		inDescription := strings.Contains(description, token)
		if !inNameOrTitle && !inDescription {
			return 0, "none"
		}
		if strings.ContainsAny(token, "_-") {
			identifier = true
			if !inNameOrTitle {
				return 0, "none"
			}
		}
		if inNameOrTitle {
			strong++
		} else {
			weak++
		}
	}
	if len(tokens) == 1 && strong == 0 {
		return 0, "none"
	}
	if strong == 0 && weak < 2 {
		return 0, "none"
	}
	score := strong*100 + weak*20
	kind := "token_coverage"
	if identifier {
		score += 200
		kind = "identifier_coverage"
	} else if strong == 0 {
		kind = "description_coverage"
	}
	if strings.Contains(description, query) {
		score += 30
	}
	return score, kind
}

func meaningfulSearchTokens(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-'
	})
	result := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, token := range fields {
		if len(token) < 2 || seen[token] {
			continue
		}
		if _, stop := searchStopWords[token]; stop {
			continue
		}
		seen[token] = true
		result = append(result, token)
	}
	return result
}

func toolMatchScore(query string, tool Tool) int {
	score, _ := toolMatch(query, tool)
	return score
}
