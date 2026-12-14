package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

// Server is one MCP server entry found in a client config file.
type Server struct {
	Client  string            `json:"client"`
	File    string            `json:"file"`
	Scope   string            `json:"scope,omitempty"` // e.g. project path inside ~/.claude.json
	Name    string            `json:"name"`
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// Transport returns stdio / http / sse, inferred when "type" is absent.
func (s Server) Transport() string {
	switch s.Type {
	case "stdio", "http", "sse":
		return s.Type
	case "streamable-http", "streamableHttp":
		return "http"
	}
	if s.Command != "" {
		return "stdio"
	}
	if s.URL != "" {
		return "http"
	}
	return "unknown"
}

// candidate is a config file path tied to the client that reads it.
type candidate struct {
	Client string
	Path   string
}

// defaultCandidates lists well-known config locations for the current OS.
// Missing files are skipped silently by the caller.
func defaultCandidates(home, cwd string) []candidate {
	var desktop string
	switch runtime.GOOS {
	case "darwin":
		desktop = filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		appdata := os.Getenv("APPDATA")
		if appdata == "" {
			appdata = filepath.Join(home, "AppData", "Roaming")
		}
		desktop = filepath.Join(appdata, "Claude", "claude_desktop_config.json")
	default:
		desktop = filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
	return []candidate{
		{"claude-desktop", desktop},
		{"claude-code", filepath.Join(home, ".claude.json")},
		{"claude-code", filepath.Join(cwd, ".mcp.json")},
		{"cursor", filepath.Join(home, ".cursor", "mcp.json")},
		{"cursor", filepath.Join(cwd, ".cursor", "mcp.json")},
	}
}

type rawServer struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

type rawConfig struct {
	MCPServers map[string]rawServer `json:"mcpServers"`
	// ~/.claude.json keeps per-project servers under projects.<path>.mcpServers.
	Projects map[string]struct {
		MCPServers map[string]rawServer `json:"mcpServers"`
	} `json:"projects"`
}

// loadFile parses one config file and returns the servers it declares.
func loadFile(client, path string) ([]Server, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rc rawConfig
	if err := json.Unmarshal(data, &rc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []Server
	out = append(out, toServers(client, path, "", rc.MCPServers)...)
	projects := make([]string, 0, len(rc.Projects))
	for p := range rc.Projects {
		projects = append(projects, p)
	}
	sort.Strings(projects)
	for _, p := range projects {
		out = append(out, toServers(client, path, p, rc.Projects[p].MCPServers)...)
	}
	return out, nil
}

func toServers(client, path, scope string, m map[string]rawServer) []Server {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Server, 0, len(m))
	for _, n := range names {
		r := m[n]
		out = append(out, Server{
			Client: client, File: path, Scope: scope, Name: n,
			Type: r.Type, Command: r.Command, Args: r.Args, Env: r.Env,
			URL: r.URL, Headers: r.Headers,
		})
	}
	return out
}
