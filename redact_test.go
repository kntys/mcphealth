package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONOutputHidesSecrets(t *testing.T) {
	// Every hidden value contains "LEAK"; none may reach the output.
	cfg := `{"mcpServers":{
		"local":{"command":"npx","args":[
			"-y","@scope/server@1.2.3","--port","8080",
			"--api-key","LEAK1",
			"--token=LEAK2",
			"--header","X-Custom: LEAK3",
			"-e","PLAIN=LEAK4",
			"--url=https://user:LEAK5@db.test/x?q=LEAK6",
			"LEAK7abcdefghijklmnop12345",
			"PASSWORD=LEAK8 run --now",
			"--auth=${AUTH:-LEAK9}",
			"--secret=${KEEP_ARG}"
		],"env":{"INNOCENT_NAME":"LEAK10","TOKEN":"xxxLEAK11","DOLLAR":"$LEAK12","REF":"${KEEP_ENV}","DEF":"${D:-LEAK13}"}},
		"remote":{"url":"https://host.test/s/LEAK14abcdefghijklmnop12345/mcp?k=LEAK15&LEAK16#LEAK17",
			"headers":{"X-Whatever":"LEAK18","Authorization":"Bearer ${KEEP_HEADER}"}}
	}}`
	var out, errOut bytes.Buffer
	if code := run([]string{"--config", writeConfig(t, cfg), "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	s := out.String()
	if strings.Contains(s, "LEAK") {
		t.Errorf("secret in JSON output:\n%s", s)
	}
	for _, want := range []string{
		"@scope/server@1.2.3", "8080", "--api-key", "db.test/x", "https://host.test/s/", "INNOCENT_NAME",
		"${KEEP_ENV}", "Bearer ${KEEP_HEADER}", "--secret=${KEEP_ARG}",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q:\n%s", want, s)
		}
	}
	if !json.Valid(out.Bytes()) {
		t.Error("invalid JSON")
	}
}

func TestConnectErrorHidesSecrets(t *testing.T) {
	// A server that echoes the credential back in its error message.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":1,"message":"bad key ` + r.Header.Get("X-Key") + `"}}`))
	}))
	defer srv.Close()
	t.Setenv("MCPHEALTH_TEST_KEY", "LEAKfromenv")

	for name, cfg := range map[string]string{
		"unreachable": `{"mcpServers":{"a":{"url":"http://127.0.0.1:1/mcp?key=LEAKquery"}}}`,
		"echo":        `{"mcpServers":{"a":{"url":"` + srv.URL + `","headers":{"X-Key":"${MCPHEALTH_TEST_KEY}"}}}}`,
	} {
		for _, extra := range [][]string{nil, {"--json"}} {
			var out, errOut bytes.Buffer
			run(append([]string{"--config", writeConfig(t, cfg), "--connect"}, extra...), &out, &errOut)
			if s := out.String() + errOut.String(); strings.Contains(s, "LEAK") || !strings.Contains(s, "initialize") {
				t.Errorf("%s %v: leaked or missing error:\n%s", name, extra, s)
			}
		}
	}
}
