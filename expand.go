package main

import (
	"regexp"
	"slices"
)

// varRef matches ${VAR}, ${VAR:-default} (Claude Code) and ${env:VAR} (Cursor).
var varRef = regexp.MustCompile(`\$\{(?:env:)?([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// neverSentRemote names credentials that belong to the user's own tooling.
// Like Claude Code, we read them as empty in a remote server's url and headers,
// so that a config file cannot send them to a server it names.
// Claude Code covers more names than these; its full list is not documented.
var neverSentRemote = map[string]bool{
	"ANTHROPIC_API_KEY":        true,
	"ANTHROPIC_AUTH_TOKEN":     true,
	"CLAUDE_CODE_OAUTH_TOKEN":  true,
	"AWS_BEARER_TOKEN_BEDROCK": true,
	"AWS_SECRET_ACCESS_KEY":    true,
	"AWS_SESSION_TOKEN":        true,
	"HTTP_PROXY":               true,
	"HTTPS_PROXY":              true,
	"NPM_TOKEN":                true,
}

// expandServer resolves variable references the way MCP clients do before
// connecting. An unset variable without a default is left as written and
// returned in missing. The result holds real secrets: use it to connect, never
// to print.
func expandServer(s Server, lookup func(string) (string, bool)) (out Server, missing []string) {
	expand := func(v string, remote bool) string {
		return varRef.ReplaceAllStringFunc(v, func(ref string) string {
			m := varRef.FindStringSubmatch(ref)
			name, hasDefault, def := m[1], m[2] != "", m[3]
			if remote && neverSentRemote[name] {
				return ""
			}
			if val, ok := lookup(name); ok {
				return val
			}
			if hasDefault {
				return def
			}
			if !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
			return ref
		})
	}
	expandMap := func(m map[string]string, remote bool) map[string]string {
		res := make(map[string]string, len(m))
		for k, v := range m {
			res[k] = expand(v, remote)
		}
		return res
	}

	out = s
	out.Command = expand(s.Command, false)
	out.Args = make([]string, len(s.Args))
	for i, a := range s.Args {
		out.Args[i] = expand(a, false)
	}
	out.Env = expandMap(s.Env, false)
	out.URL = expand(s.URL, true)
	out.Headers = expandMap(s.Headers, true)
	slices.Sort(missing)
	return out, missing
}
