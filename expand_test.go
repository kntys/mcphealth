package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestExpandServer(t *testing.T) {
	env := map[string]string{"A": "one", "EMPTY": "", "NPM_TOKEN": "npm"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }

	s, missing := expandServer(Server{
		Command: "${A}/bin",
		Args:    []string{"${A}", "${env:A}", "${UNSET:-dflt}", "${EMPTY:-dflt}", "${UNSET}", "$A", "${NPM_TOKEN}"},
		Env:     map[string]string{"K": "x-${A}"},
	}, lookup)
	if s.Command != "one/bin" || s.Env["K"] != "x-one" {
		t.Errorf("command=%q env=%v", s.Command, s.Env)
	}
	if got, want := strings.Join(s.Args, "|"), "one|one|dflt||${UNSET}|$A|npm"; got != want {
		t.Errorf("args=%q want %q", got, want)
	}
	if strings.Join(missing, ",") != "UNSET" {
		t.Errorf("missing=%v", missing)
	}

	// Well-known credentials are never sent to a remote server.
	r, _ := expandServer(Server{
		URL:     "https://${A}.test/${NPM_TOKEN}",
		Headers: map[string]string{"X": "${NPM_TOKEN:-d}", "Y": "${A}"},
	}, lookup)
	if r.URL != "https://one.test/" || r.Headers["X"] != "" || r.Headers["Y"] != "one" {
		t.Errorf("url=%q headers=%v", r.URL, r.Headers)
	}
}

func TestConnectExpandsStdioVariables(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCPHEALTH_TEST_EXE", exe)
	t.Setenv("MCPHEALTH_TEST_ONE", "1")
	p := writeConfig(t, `{"mcpServers":{"fake":{"command":"${MCPHEALTH_TEST_EXE}","env":{"MCPHEALTH_FAKE_SERVER":"${MCPHEALTH_TEST_ONE}"}}}}`)
	var out, errOut bytes.Buffer
	run([]string{"--config", p, "--connect", "--json"}, &out, &errOut)
	var res struct {
		Servers []Row `json:"servers"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if r := res.Servers[0]; r.Stats == nil || r.Stats.Tools != 4 {
		t.Fatalf("probe failed: %q", r.ProbeErr)
	}
	if strings.Contains(out.String(), exe) {
		t.Error("expanded value reached the output")
	}
}

func TestConnectNamesUnsetVariables(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	p := writeConfig(t, `{"mcpServers":{"a":{"url":"`+srv.URL+`","headers":{"Authorization":"Bearer ${MCPHEALTH_TEST_UNSET}"}}}}`)
	var out, errOut bytes.Buffer
	run([]string{"--config", p, "--connect"}, &out, &errOut)
	if !strings.Contains(out.String(), "unset variables: MCPHEALTH_TEST_UNSET") {
		t.Errorf("no hint about the unset variable:\n%s", out.String())
	}
}
