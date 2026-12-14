package main

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// SecretFinding is a value in the config that looks like a literal credential.
type SecretFinding struct {
	Where  string `json:"where"`  // e.g. env.GITHUB_TOKEN, args[3], headers.Authorization
	Reason string `json:"reason"` // which rule matched
	Masked string `json:"masked"` // never the full value
}

// Known token shapes. Kept deliberately small; this is a listing aid, not a scanner of record.
var tokenPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"anthropic-key", regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{20,}`)},
	{"openai-style-key", regexp.MustCompile(`sk-(proj-)?[A-Za-z0-9_\-]{20,}`)},
	{"github-token", regexp.MustCompile(`(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}`)},
	{"gitlab-token", regexp.MustCompile(`glpat-[A-Za-z0-9_\-]{20,}`)},
	{"slack-token", regexp.MustCompile(`xox[abprs]-[A-Za-z0-9\-]{10,}`)},
	{"aws-access-key", regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"google-api-key", regexp.MustCompile(`AIza[A-Za-z0-9_\-]{35}`)},
	{"stripe-key", regexp.MustCompile(`(sk|rk)_live_[A-Za-z0-9]{20,}`)},
	{"bearer-token", regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._\-]{16,}`)},
	{"url-credentials", regexp.MustCompile(`[a-z][a-z0-9+.\-]*://[^/\s:@]+:[^/\s@]+@`)},
}

var envRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_:\-]*\}|^(?i:bearer|token|basic)\s+\$[A-Za-z_]`)

var sensitiveName = regexp.MustCompile(`(?i)(api[_-]?key|token|secret|passw(or)?d|credential|private[_-]?key|auth)`)

// isReference reports values that point elsewhere instead of holding the secret.
func isReference(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return true
	}
	if strings.HasPrefix(v, "${") || strings.HasPrefix(v, "$") || strings.HasPrefix(v, "%") {
		return true
	}
	// "Bearer ${TOKEN}" and similar: the secret itself lives elsewhere.
	if envRef.MatchString(v) {
		return true
	}
	if strings.HasPrefix(v, "op://") || strings.HasPrefix(v, "env:") {
		return true
	}
	lower := strings.ToLower(v)
	for _, p := range []string{"your", "xxx", "<", "changeme", "example", "placeholder", "redacted"} {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

func mask(v string) string {
	r := []rune(v)
	if len(r) <= 8 {
		return strings.Repeat("*", len(r))
	}
	return string(r[:4]) + strings.Repeat("*", 6) + string(r[len(r)-2:]) + " (len " + strconv.Itoa(len(r)) + ")"
}

func matchPattern(v string) (string, string) {
	for _, p := range tokenPatterns {
		if m := p.re.FindString(v); m != "" {
			return p.name, m
		}
	}
	return "", ""
}

// FindSecrets lists config values that look like plaintext credentials.
func FindSecrets(s Server) []SecretFinding {
	var out []SecretFinding

	checkKV := func(prefix string, m map[string]string) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := m[k]
			if isReference(v) {
				continue
			}
			if name, hit := matchPattern(v); name != "" {
				out = append(out, SecretFinding{prefix + "." + k, name, mask(hit)})
			} else if sensitiveName.MatchString(k) && len(v) >= 8 {
				out = append(out, SecretFinding{prefix + "." + k, "sensitive-name-with-literal-value", mask(v)})
			}
		}
	}
	checkKV("env", s.Env)
	checkKV("headers", s.Headers)

	for i, a := range s.Args {
		if isReference(a) {
			continue
		}
		where := "args[" + strconv.Itoa(i) + "]"
		if name, hit := matchPattern(a); name != "" {
			out = append(out, SecretFinding{where, name, mask(hit)})
			continue
		}
		// --api-key=VALUE / --token VALUE
		if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(k, "-") && sensitiveName.MatchString(k) && !isReference(v) && len(v) >= 8 {
			out = append(out, SecretFinding{where, "sensitive-flag-with-literal-value", mask(v)})
			continue
		}
		if i > 0 && strings.HasPrefix(s.Args[i-1], "-") && !strings.Contains(s.Args[i-1], "=") &&
			sensitiveName.MatchString(s.Args[i-1]) && len(a) >= 8 && !strings.HasPrefix(a, "-") {
			out = append(out, SecretFinding{where, "sensitive-flag-with-literal-value", mask(a)})
		}
	}

	if s.URL != "" {
		if name, hit := matchPattern(s.URL); name != "" {
			out = append(out, SecretFinding{"url", name, mask(hit)})
		} else if u, err := url.Parse(s.URL); err == nil {
			q := u.Query()
			keys := make([]string, 0, len(q))
			for k := range q {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				v := q.Get(k)
				if sensitiveName.MatchString(k) && !isReference(v) && len(v) >= 8 {
					out = append(out, SecretFinding{"url?" + k, "sensitive-query-param", mask(v)})
				}
			}
		}
	}
	return out
}
