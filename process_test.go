package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeProcess lets the test binary act as other kinds of server.
func fakeProcess(mode string) {
	switch mode {
	case "launcher": // like npx: the real server is a child process
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "MCPHEALTH_FAKE_MODE="+os.Getenv("MCPHEALTH_FAKE_CHILD"))
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		_ = cmd.Run()
	case "server", "hang": // ignores the end of stdin, like a server that also listens on a port
		go func() {
			for i := 0; ; i++ {
				_ = os.WriteFile(os.Getenv("MCPHEALTH_HEARTBEAT"), []byte(fmt.Sprint(i)), 0o600)
				time.Sleep(20 * time.Millisecond)
			}
		}()
		if mode == "server" {
			fakeServer()
		}
		time.Sleep(20 * time.Second)
	case "tidy": // removes its temp directory when asked to stop
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGTERM)
		go fakeServer()
		<-sig
		time.Sleep(50 * time.Millisecond)
		_ = os.Remove(os.Getenv("MCPHEALTH_HEARTBEAT"))
	case "crash":
		fmt.Fprintln(os.Stderr, "starting up")
		fmt.Fprintln(os.Stderr, "Error: listen EADDRINUSE: address already in use 127.0.0.1:8120")
		fmt.Fprintln(os.Stderr, "Error: bad login token=LEAK1 "+os.Getenv("SOME_SETTING"))
		for i := 0; i < 5; i++ {
			fmt.Fprintln(os.Stderr, "    at somewhere (file.js:1)")
		}
		os.Exit(1)
	}
}

func fakeConfig(t *testing.T, env map[string]string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"fake": map[string]any{"command": exe, "env": env}}})
	return writeConfig(t, string(cfg))
}

func TestConnectStopsChildProcesses(t *testing.T) {
	for _, mode := range []string{"server", "hang"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			beat := filepath.Join(t.TempDir(), "beat")
			p := fakeConfig(t, map[string]string{
				"MCPHEALTH_FAKE_MODE": "launcher", "MCPHEALTH_FAKE_CHILD": mode, "MCPHEALTH_HEARTBEAT": beat,
			})
			var out, errOut bytes.Buffer
			start := time.Now()
			run([]string{"--config", p, "--connect", "--timeout", "1s"}, &out, &errOut)
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %v", d)
			}
			if ok := strings.Contains(out.String(), "Total: 4 tools"); ok != (mode == "server") {
				t.Errorf("unexpected result:\n%s", out.String())
			}
			before, err := os.ReadFile(beat)
			if err != nil {
				t.Fatal("child never ran:", err)
			}
			time.Sleep(200 * time.Millisecond)
			if after, _ := os.ReadFile(beat); !bytes.Equal(before, after) {
				t.Error("child process is still running")
			}
		})
	}
}

func TestConnectLetsServerCleanUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	tmp := filepath.Join(t.TempDir(), "tmp")
	if err := os.WriteFile(tmp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := fakeConfig(t, map[string]string{
		"MCPHEALTH_FAKE_MODE": "tidy", "MCPHEALTH_HEARTBEAT": tmp,
	})
	var out, errOut bytes.Buffer
	run([]string{"--config", p, "--connect"}, &out, &errOut)
	if !strings.Contains(out.String(), "Total: 4 tools") {
		t.Fatalf("probe failed:\n%s", out.String())
	}
	if _, err := os.Stat(tmp); err == nil {
		t.Error("server was killed before it could clean up")
	}
}

func TestConnectShowsServerError(t *testing.T) {
	p := fakeConfig(t, map[string]string{"MCPHEALTH_FAKE_MODE": "crash", "SOME_SETTING": "LEAK2value"})
	for _, extra := range [][]string{nil, {"--json"}} {
		var out, errOut bytes.Buffer
		run(append([]string{"--config", p, "--connect"}, extra...), &out, &errOut)
		s := out.String()
		if !strings.Contains(s, "address already in use 127.0.0.1:8120") {
			t.Errorf("cause not shown:\n%s", s)
		}
		if strings.Contains(s, "LEAK") || strings.Contains(s, "at somewhere") {
			t.Errorf("secret or stack trace shown:\n%s", s)
		}
	}
}

func TestWriteLikeSeparatesExplicitlyNonDestructive(t *testing.T) {
	no := false
	hinted := Tool{Name: "set_workflow"}
	hinted.Annotations = &struct {
		ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
		DestructiveHint *bool `json:"destructiveHint,omitempty"`
	}{DestructiveHint: &no}
	st := Analyze([]Tool{{Name: "page_add"}, hinted})
	if strings.Join(st.DestructiveNameNoHint, ",") != "page_add" || strings.Join(st.DestructiveNameHintFalse, ",") != "set_workflow" {
		t.Errorf("got %+v", st)
	}
}
