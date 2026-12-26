package main

import (
	"cmp"
	"errors"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const redacted = "[redacted]"

// Redaction is deliberately broader than FindSecrets. FindSecrets lists likely
// credentials for a human; redaction decides what may be printed, so when in
// doubt it hides the value.

var (
	// A value made only of references, e.g. "${TOKEN}" or "Bearer ${TOKEN}".
	onlyRefs = regexp.MustCompile(`^(?i:(?:bearer|basic|token)\s+)?(?:\$\{(?:env:[A-Za-z_][A-Za-z0-9_]*|input:[A-Za-z0-9_.\-]+|[A-Za-z_][A-Za-z0-9_]*)\})+$`)
	urlLike  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://[^\s"']+`)

	secretWord = `(?:key|token|secret|passw|pwd|credential|auth|cookie|session)`
	secretFlag = regexp.MustCompile(`(?i)^-.*` + secretWord)
	secretPair = regexp.MustCompile(`(?i)([A-Za-z0-9_\-]*` + secretWord + `[A-Za-z0-9_\-]*\s*[=:]\s*)(.+)`)

	opaque   = regexp.MustCompile(`^[A-Za-z0-9_\-]{20,}$`)
	hasDigit = regexp.MustCompile(`[0-9]`)
)

// Flags whose next argument is a NAME=VALUE or "Name: value" pair.
var pairFlags = map[string]bool{"-e": true, "--env": true, "-H": true, "--header": true}

// redactServer returns a copy of s that is safe to print. Names, hosts and
// ${VAR} references stay; literal env and header values are always hidden.
func redactServer(s Server) Server {
	out := s
	out.Command = redactText(s.Command)
	out.Args = make([]string, len(s.Args))
	for i, a := range s.Args {
		prev := ""
		if i > 0 {
			prev = s.Args[i-1]
		}
		out.Args[i] = redactArg(prev, a)
	}
	out.Env = redactMap(s.Env)
	out.Headers = redactMap(s.Headers)
	out.URL = redactTokens(redactURL(hideDefaults(s.URL)))
	return out
}

func redactMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = redactValue(v)
	}
	return out
}

func redactValue(v string) string {
	if v == "" || onlyRefs.MatchString(v) {
		return v
	}
	return redacted
}

func redactArg(prev, a string) string {
	if pairFlags[prev] {
		if i := strings.IndexAny(a, "=:"); i >= 0 {
			return a[:i+1] + redactValue(strings.TrimSpace(a[i+1:]))
		}
	}
	if secretFlag.MatchString(prev) && !strings.Contains(prev, "=") && !strings.HasPrefix(a, "--") {
		return redactValue(a)
	}
	return redactText(a)
}

func redactText(v string) string {
	v = hideDefaults(v)
	v = urlLike.ReplaceAllStringFunc(v, redactURL)
	v = secretPair.ReplaceAllStringFunc(v, func(pair string) string {
		m := secretPair.FindStringSubmatch(pair)
		return m[1] + redactValue(m[2])
	})
	v = redactTokens(v)
	if isOpaque(v) {
		return redacted
	}
	return v
}

func redactTokens(v string) string {
	for _, p := range tokenPatterns {
		v = p.re.ReplaceAllLiteralString(v, redacted)
	}
	return v
}

// hideDefaults hides the fallback in ${VAR:-fallback}, which may be a literal
// secret. A URL fallback is kept here and handled by redactURL.
func hideDefaults(v string) string {
	return varRef.ReplaceAllStringFunc(v, func(ref string) string {
		m := varRef.FindStringSubmatch(ref)
		if m[3] == "" || strings.Contains(m[3], "://") {
			return ref
		}
		return strings.TrimSuffix(ref, m[3]+"}") + redacted + "}"
	})
}

// isOpaque reports strings that look like a random ID rather than a word.
func isOpaque(s string) bool {
	return opaque.MatchString(s) && hasDigit.MatchString(s)
}

// redactURL keeps scheme, host and readable path segments. It works on the raw
// text because net/url rejects hosts that contain ${VAR}.
func redactURL(raw string) string {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		scheme, rest = "", raw
	} else {
		scheme += "://"
	}
	rest, _, hasFragment := strings.Cut(rest, "#")
	rest, query, hasQuery := strings.Cut(rest, "?")

	segments := strings.Split(rest, "/")
	if i := strings.LastIndex(segments[0], "@"); i >= 0 {
		segments[0] = redacted + segments[0][i:]
	}
	for i, seg := range segments {
		if i > 0 && isOpaque(seg) {
			segments[i] = redacted
		}
	}
	out := scheme + strings.Join(segments, "/")

	if hasQuery {
		params := strings.Split(query, "&")
		for i, p := range params {
			if k, v, ok := strings.Cut(p, "="); ok {
				params[i] = k + "=" + redactValue(v)
			} else {
				params[i] = redactValue(p)
			}
		}
		out += "?" + strings.Join(params, "&")
	}
	if hasFragment {
		out += "#" + redacted
	}
	return out
}

// redactError renders a connection error without the credentials used to
// connect: Go puts the full URL in HTTP errors, and servers may echo a key.
// s is the expanded server.
func redactError(err error, s Server) string {
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		msg = strings.ReplaceAll(msg, ue.Error(), ue.Op+": "+ue.Err.Error())
	}
	return redactTokens(hideKnown(msg, knownSecrets(s)))
}

func hideKnown(msg string, secrets []string) string {
	for _, v := range secrets {
		msg = strings.ReplaceAll(msg, v, redacted)
	}
	return msg
}

var argDelims = regexp.MustCompile(`[=\s/?&@#:"']+`)

// knownSecrets lists the values of an expanded server that redactServer would
// hide, longest first, so that they can be removed from text a server echoes.
// Very short values are left out: replacing them would garble the message.
func knownSecrets(s Server) []string {
	seen := map[string]bool{}
	add := func(v string) {
		if len(v) >= 4 {
			seen[v] = true
		}
	}
	// addHidden adds the pieces of raw that no longer appear once redacted.
	addHidden := func(raw, shown string) {
		if raw == shown {
			return
		}
		visible := map[string]bool{}
		for _, p := range argDelims.Split(shown, -1) {
			visible[p] = true
		}
		add(raw)
		for _, p := range argDelims.Split(raw, -1) {
			if visible[p] {
				continue
			}
			add(p)
			if dec, err := url.QueryUnescape(p); err == nil {
				add(dec)
			}
		}
	}

	for _, m := range []map[string]string{s.Env, s.Headers} {
		for _, v := range m {
			add(v)
			for _, part := range strings.Fields(v) {
				add(part)
			}
		}
	}
	shown := redactServer(s)
	for i, a := range s.Args {
		// The value as a whole, in case it contains a delimiter.
		if _, v, ok := strings.Cut(a, "="); ok && !strings.Contains(shown.Args[i], v) {
			add(v)
		}
		addHidden(a, shown.Args[i])
	}
	addHidden(s.URL, shown.URL)

	out := slices.Collect(maps.Keys(seen))
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})
	return out
}

// homeShortener returns a function that writes the home directory as "~", so
// that output does not carry the user's account name.
func homeShortener(home string) func(string) string {
	home = strings.TrimRight(home, `/\\`)
	if home == "" {
		return func(v string) string { return v }
	}
	// Go errors print paths with %q, which doubles the backslashes on Windows.
	quoted := strings.Trim(strconv.Quote(home), `"`)
	re := regexp.MustCompile(`(?:` + regexp.QuoteMeta(home) + `|` + regexp.QuoteMeta(quoted) + `)([^A-Za-z0-9._\-]|$)`)
	return func(v string) string { return re.ReplaceAllString(v, "~$1") }
}

// mapStrings applies f to the fields of s that may hold a path; env and header
// values are already redacted.
func (s Server) mapStrings(f func(string) string) Server {
	s.File, s.Scope, s.Command, s.URL = f(s.File), f(s.Scope), f(s.Command), f(s.URL)
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = f(a)
	}
	s.Args = args
	return s
}
