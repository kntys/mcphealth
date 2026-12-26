package main

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
)

const (
	stderrKeep    = 16 << 10
	stderrLines   = 3
	stderrLineLen = 200
)

// tailBuffer keeps the last stderrKeep bytes written to it.
type tailBuffer struct {
	mu        sync.Mutex
	buf       []byte
	truncated bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if n := len(t.buf) - stderrKeep; n > 0 {
		t.buf = append([]byte(nil), t.buf[n:]...)
		t.truncated = true
	}
	return len(p), nil
}

var (
	ansi      = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	errorLine = regexp.MustCompile(`(?i)error|fail|fatal|panic|exception|denied|not found|cannot|unable`)
)

// summary picks the lines most likely to explain a failure: those that mention
// an error, or else the last ones. secrets are hidden before anything is cut,
// other credentials as far as they can be recognised.
func (t *tailBuffer) summary(secrets []string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buf
	if t.truncated { // the first line may be cut, possibly inside a secret
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			return nil
		}
	}
	var all, errs []string
	for _, l := range strings.Split(hideKnown(string(b), secrets), "\n") {
		l = strings.TrimSpace(ansi.ReplaceAllString(l, ""))
		if l == "" {
			continue
		}
		all = append(all, l)
		if errorLine.MatchString(l) {
			errs = append(errs, l)
		}
	}
	pick := errs
	if len(pick) > stderrLines {
		pick = pick[:stderrLines]
	}
	if len(pick) == 0 {
		pick = all[max(0, len(all)-stderrLines):]
	}
	out := make([]string, len(pick))
	for i, l := range pick {
		l = redactText(l)
		if r := []rune(l); len(r) > stderrLineLen {
			l = string(r[:stderrLineLen]) + "…"
		}
		out[i] = l
	}
	return out
}
