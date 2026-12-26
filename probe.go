package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

const protocolVersion = "2025-06-18"

// stopGrace is how long a server may take to clean up after it is asked to stop.
const stopGrace = time.Second

// Tool is the subset of an MCP tool definition this CLI looks at.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	Annotations *struct {
		ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
		DestructiveHint *bool `json:"destructiveHint,omitempty"`
	} `json:"annotations,omitempty"`
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type rpcClient interface {
	call(ctx context.Context, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string, params any) error
	close()
}

// ListTools connects to the server, performs the MCP handshake, and pages through tools/list.
func ListTools(ctx context.Context, s Server) ([]Tool, error) {
	var c rpcClient
	var err error
	switch s.Transport() {
	case "stdio":
		c, err = newStdioClient(ctx, s)
	case "http":
		c = &httpClient{url: s.URL, headers: s.Headers}
	default:
		return nil, fmt.Errorf("transport %q not supported yet", s.Transport())
	}
	if err != nil {
		return nil, err
	}
	tools, err := listTools(ctx, c)
	c.close() // also waits, so that all of stderr has arrived
	if sc, ok := c.(*stdioClient); ok && err != nil {
		if lines := sc.stderr.summary(knownSecrets(s)); len(lines) > 0 {
			err = fmt.Errorf("%w; server stderr: %s", err, strings.Join(lines, " | "))
		}
	}
	return tools, err
}

func listTools(ctx context.Context, c rpcClient) ([]Tool, error) {
	_, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "mcphealth", "version": version},
	})
	if err != nil {
		return nil, fmt.Errorf("initialize: %w", err)
	}
	if err := c.notify(ctx, "notifications/initialized", nil); err != nil {
		return nil, err
	}

	var tools []Tool
	cursor := ""
	for page := 0; page < 100; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, fmt.Errorf("tools/list: %w", err)
		}
		var res struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("tools/list: %w", err)
		}
		tools = append(tools, res.Tools...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return tools, nil
}

// ---- stdio ----

type stdioClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan []byte
	stderr *tailBuffer
	nextID int
}

func newStdioClient(ctx context.Context, s Server) (*stdioClient, error) {
	cmd := exec.CommandContext(ctx, s.Command, s.Args...)
	cmd.Env = os.Environ()
	for k, v := range s.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	startInGroup(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	// Do not wait forever for a stray child that still holds stderr open.
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &stdioClient{cmd: cmd, stdin: stdin, lines: make(chan []byte, 16), stderr: stderr}
	go func() {
		defer close(c.lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20) // tool lists can be large
		for sc.Scan() {
			b := append([]byte(nil), sc.Bytes()...)
			c.lines <- b
		}
	}()
	return c, nil
}

func (c *stdioClient) send(msg map[string]any) error {
	msg["jsonrpc"] = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

func (c *stdioClient) notify(_ context.Context, method string, params any) error {
	m := map[string]any{"method": method}
	if params != nil {
		m["params"] = params
	}
	return c.send(m)
}

func (c *stdioClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	if err := c.send(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	want := fmt.Sprint(id)
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-c.lines:
			if !ok {
				return nil, errors.New("server exited before responding")
			}
			var r rpcResponse
			if json.Unmarshal(line, &r) != nil || string(r.ID) != want {
				continue // logs on stdout, server->client requests, notifications
			}
			if r.Error != nil {
				return nil, fmt.Errorf("rpc error %d: %s", r.Error.Code, r.Error.Message)
			}
			return r.Result, nil
		}
	}
}

func (c *stdioClient) close() {
	_ = c.stdin.Close()
	askToStop(c.cmd)
	deadline := time.Now().Add(stopGrace)
	done := make(chan struct{})
	go func() {
		_ = c.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stopGrace):
	}
	// The launcher may be gone while a child is still cleaning up.
	for treeAlive(c.cmd) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	_ = killTree(c.cmd) // whatever is left of the group
	<-done
}

// ---- Streamable HTTP ----

type httpClient struct {
	url       string
	headers   map[string]string
	sessionID string
	nextID    int
}

func (c *httpClient) post(ctx context.Context, msg map[string]any) (*http.Response, error) {
	msg["jsonrpc"] = "2.0"
	b, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", protocolVersion)
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	return resp, nil
}

func (c *httpClient) notify(ctx context.Context, method string, params any) error {
	m := map[string]any{"method": method}
	if params != nil {
		m["params"] = params
	}
	resp, err := c.post(ctx, m)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *httpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	resp, err := c.post(ctx, map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	want := fmt.Sprint(id)

	handle := func(b []byte) (json.RawMessage, bool, error) {
		var r rpcResponse
		if json.Unmarshal(b, &r) != nil || string(r.ID) != want {
			return nil, false, nil
		}
		if r.Error != nil {
			return nil, true, fmt.Errorf("rpc error %d: %s", r.Error.Code, r.Error.Message)
		}
		return r.Result, true, nil
	}

	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		var data strings.Builder
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
				continue
			}
			if line == "" && data.Len() > 0 {
				if res, ok, err := handle([]byte(data.String())); ok {
					return res, err
				}
				data.Reset()
			}
		}
		if data.Len() > 0 {
			if res, ok, err := handle([]byte(data.String())); ok {
				return res, err
			}
		}
		return nil, errors.New("event stream ended without a response")
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if res, ok, err := handle(b); ok {
		return res, err
	}
	return nil, errors.New("no matching response")
}

func (c *httpClient) close() {}
