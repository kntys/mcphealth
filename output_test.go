package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretFindingsNeverShowCharacters(t *testing.T) {
	p := writeConfig(t, `{"mcpServers":{"gh":{"command":"npx","env":{"GITHUB_TOKEN":"QZ9wJ4kVbX7m"}}}}`)
	for _, args := range [][]string{{"--config", p}, {"--config", p, "--json"}} {
		var out, errOut bytes.Buffer
		run(args, &out, &errOut)
		s := out.String()
		if !strings.Contains(s, "env.GITHUB_TOKEN") {
			t.Errorf("%v: finding not listed:\n%s", args, s)
		}
		if strings.Contains(s, "QZ9w") || strings.Contains(s, "len 12") {
			t.Errorf("%v: part of the secret is visible:\n%s", args, s)
		}
	}
}

func TestVSCodeConfig(t *testing.T) {
	p := writeConfig(t, `{
		// VS Code allows comments
		"inputs": [{"type":"promptString","id":"gh-token","password":true}],
		"servers": {
			"gh": {"type":"http","url":"https://api.test/mcp","headers":{"Authorization":"Bearer ${input:gh-token}"}}, /* and trailing commas */
		},
	}`)
	got, err := loadFile("vscode", p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "gh" || got[0].URL != "https://api.test/mcp" {
		t.Fatalf("got %+v", got)
	}
	if h := redactServer(got[0]).Headers["Authorization"]; h != "Bearer ${input:gh-token}" {
		t.Errorf("input reference hidden: %q", h)
	}
	found := map[string]bool{}
	for _, c := range defaultCandidates("/h", "/w") {
		if c.Client == "vscode" {
			found[filepath.Base(filepath.Dir(c.Path))] = true
		}
	}
	if !found[".vscode"] || !found["User"] {
		t.Errorf("VS Code locations missing: %v", found)
	}
}

func TestStripJSONC(t *testing.T) {
	in := `{"a":"// kept, ] /* kept */ \" ,}", /* x */ "b":[1,2, // y
	],}`
	var v struct {
		A string
		B []int
	}
	if err := json.Unmarshal(stripJSONC([]byte(in)), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != `// kept, ] /* kept */ " ,}` || len(v.B) != 2 {
		t.Errorf("got %+v", v)
	}
}

func TestEmptyConfigFile(t *testing.T) {
	var out, errOut bytes.Buffer
	run([]string{"--config", writeConfig(t, " \n")}, &out, &errOut)
	if !strings.Contains(errOut.String(), "file is empty") {
		t.Errorf("stderr=%q", errOut.String())
	}
}

func TestHomePathIsShortened(t *testing.T) {
	home := filepath.Join(t.TempDir(), "someuser")
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg, _ := json.Marshal(map[string]any{"projects": map[string]any{proj: map[string]any{"mcpServers": map[string]any{
		"s": map[string]any{"command": filepath.Join(home, "bin", "srv"), "args": []string{home, "--dir=" + proj, home + "2"}},
	}}}})
	p := filepath.Join(home, "c.json")
	if err := os.WriteFile(p, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{nil, {"--json"}, {"--connect"}} {
		var out, errOut bytes.Buffer
		run(append([]string{"--config", p, "--config", filepath.Join(home, "nope.json")}, extra...), &out, &errOut)
		s := strings.ReplaceAll(out.String()+errOut.String(), "someuser2", "")
		if strings.Contains(s, "someuser") || !strings.Contains(s, "~") {
			t.Errorf("%v: home path visible:\n%s", extra, s)
		}
	}
}

func TestHomeShortenerMatchesQuotedWindowsPaths(t *testing.T) {
	short := homeShortener(`C:\Users\me`)
	for in, want := range map[string]string{
		`C:\Users\me\x`:                 `~\x`,
		`exec: "C:\\Users\\me\\bin\\s"`: `exec: "~\\bin\\s"`, // as printed with %q
		`C:\Users\meg\x`:                `C:\Users\meg\x`,
	} {
		if got := short(in); got != want {
			t.Errorf("short(%s) = %s, want %s", in, got, want)
		}
	}
}
