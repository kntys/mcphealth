package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// When MCPHEALTH_FAKE_SERVER=1 the test binary acts as a tiny stdio MCP server.
func TestMain(m *testing.M) {
	if os.Getenv("MCPHEALTH_FAKE_SERVER") == "1" {
		fakeServer()
		os.Exit(0)
	}
	if mode := os.Getenv("MCPHEALTH_FAKE_MODE"); mode != "" {
		fakeProcess(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeServer() {
	sc := bufio.NewScanner(os.Stdin)
	fmt.Println(`this line is noise that a real server might log to stdout`)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"0"}}`
		case "tools/list":
			if req.Params.Cursor == "" {
				result = `{"tools":[
					{"name":"read_file","description":"Read a file","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},
					{"name":"delete_file","description":"Delete a file","inputSchema":{"type":"object"}}
				],"nextCursor":"p2"}`
			} else {
				result = `{"tools":[
					{"name":"dropTable","description":"Drop","inputSchema":{"type":"object"},"annotations":{"destructiveHint":true}},
					{"name":"runtime_info","description":"Info","inputSchema":{"type":"object"},"annotations":{"destructiveHint":false}}
				]}`
			}
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", req.ID, strings.Join(strings.Fields(result), " "))
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadFileClaudeCodeProjects(t *testing.T) {
	p := writeConfig(t, `{
		"mcpServers": {"b": {"command": "x"}, "a": {"url": "https://example.test/mcp"}},
		"projects": {"/repo": {"mcpServers": {"p": {"type": "sse", "url": "https://e.test/sse"}}}}
	}`)
	got, err := loadFile("claude-code", p)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range got {
		names = append(names, s.Name+":"+s.Transport()+":"+s.Scope)
	}
	want := "a:http:,b:stdio:,p:sse:/repo"
	if strings.Join(names, ",") != want {
		t.Fatalf("got %v want %s", names, want)
	}
}

func TestFindSecrets(t *testing.T) {
	s := Server{
		Env: map[string]string{
			"GITHUB_PERSONAL_ACCESS_TOKEN": "ghp_" + strings.Repeat("a", 36),
			"MY_API_KEY":                   "plainvalue123",
			"FROM_ENV":                     "${MY_TOKEN}",
			"PLACEHOLDER_TOKEN":            "<your-token-here>",
			"LOG_LEVEL":                    "debugdebug",
		},
		Args:    []string{"--api-key", "abcdefgh1234", "--port", "8080", "--token=${T}"},
		Headers: map[string]string{"Authorization": "Bearer abcdefghijklmnopqrstuvwxyz", "X-Api-Key": "Bearer ${API_KEY}"},
		URL:     "https://example.test/mcp?apiKey=supersecretvalue",
	}
	got := FindSecrets(s)
	where := map[string]string{}
	for _, f := range got {
		where[f.Where] = f.Reason
	}
	for _, w := range []string{"env.GITHUB_PERSONAL_ACCESS_TOKEN", "env.MY_API_KEY", "args[1]", "headers.Authorization", "url?apiKey"} {
		if where[w] == "" {
			t.Errorf("expected finding at %s; got %v", w, where)
		}
	}
	for _, w := range []string{"env.FROM_ENV", "env.PLACEHOLDER_TOKEN", "env.LOG_LEVEL", "headers.X-Api-Key", "args[3]", "args[4]"} {
		if where[w] != "" {
			t.Errorf("unexpected finding at %s (%s)", w, where[w])
		}
	}
}

func TestLooksDestructive(t *testing.T) {
	for name, want := range map[string]bool{
		"delete_file": true, "deleteFile": true, "DropTable": true, "repo.push": true,
		"runtime_info": false, "read_file": false, "list_issues": false, "clearly_named": false,
		// names seen on real servers
		"mail_tidy_approved": true, "mail_copy_approved": true, "document_save": true, "grep_replace": true,
		"page_add": true, "list_applyToParagraph": true, "list_deploy_keys": false, "effect_applyDropShadow": true, "dataMerge_listFields": false, "get_merge_requests": false,
		"get_or_create_user": true, "search_replace": true, "delete_list": true, "read_and_archive": true,
	} {
		if got := looksDestructive(name); got != want {
			t.Errorf("looksDestructive(%q)=%v want %v", name, got, want)
		}
	}
}

func TestConnectStdioEndToEnd(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"fake": map[string]any{
			"command": exe,
			"env":     map[string]string{"MCPHEALTH_FAKE_SERVER": "1"},
		},
	}})
	p := writeConfig(t, string(cfg))

	var out, errOut bytes.Buffer
	if code := run([]string{"--config", p, "--connect", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var res struct {
		Servers []Row `json:"servers"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err, out.String())
	}
	r := res.Servers[0]
	if r.ProbeErr != "" || r.Stats == nil {
		t.Fatalf("probe failed: %q", r.ProbeErr)
	}
	s := r.Stats
	if s.Tools != 4 || s.ReadOnly != 1 || s.DestructiveTrue != 1 || s.DestructiveFalse != 1 || s.NoHint != 1 {
		t.Errorf("unexpected stats %+v", s)
	}
	if strings.Join(s.DestructiveNameNoHint, ",") != "delete_file" {
		t.Errorf("DestructiveNameNoHint=%v", s.DestructiveNameNoHint)
	}
	if s.EstTokens <= 0 {
		t.Errorf("EstTokens=%d", s.EstTokens)
	}
}

func TestTableWithoutConnect(t *testing.T) {
	p := writeConfig(t, `{"mcpServers":{"gh":{"command":"npx","env":{"GITHUB_TOKEN":"ghp_`+strings.Repeat("b", 36)+`"}}}}`)
	var out, errOut bytes.Buffer
	run([]string{"--config", p}, &out, &errOut)
	s := out.String()
	for _, want := range []string{"gh", "stdio", "github-token", "need --connect", "not mean a server is safe"} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, strings.Repeat("b", 36)) {
		t.Error("secret leaked into output")
	}
}
