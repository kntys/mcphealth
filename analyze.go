package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

// ToolStats summarises the tool definitions a server advertises.
type ToolStats struct {
	Tools     int `json:"tools"`
	EstTokens int `json:"est_tokens"` // rough: JSON bytes / 4, not a real tokenizer

	ReadOnly              int      `json:"read_only"`                // readOnlyHint: true
	DestructiveTrue       int      `json:"destructive_true"`         // destructiveHint: true (explicit)
	DestructiveFalse      int      `json:"destructive_false"`        // destructiveHint: false (explicit)
	NoHint                int      `json:"no_hint"`                  // neither readOnlyHint:true nor destructiveHint set
	DestructiveNameNoHint []string `json:"destructive_name_no_hint"` // name looks like a write/delete but destructiveHint is not true
}

// Verbs that suggest a tool changes or removes something. Name-based only:
// the result is a list of candidates for a human to look at.
var destructiveVerbs = map[string]bool{}

func init() {
	for _, v := range strings.Fields(`delete del remove rm drop destroy purge truncate wipe kill terminate
		reset overwrite revoke uninstall erase clear merge push deploy exec execute run shell
		write update edit patch put set move rename send post transfer pay cancel archive close`) {
		destructiveVerbs[v] = true
	}
}

// splitWords turns "deleteFile", "delete_file", "repo.delete-file" into lowercase words.
var wordRe = regexp.MustCompile(`[A-Z]+[a-z0-9]*|[a-z0-9]+`)

func looksDestructive(name string) bool {
	for _, w := range wordRe.FindAllString(name, -1) {
		if destructiveVerbs[strings.ToLower(w)] {
			return true
		}
	}
	return false
}

// EstimateTokens approximates how many tokens a tool definition adds to the context.
// It serialises the fields a client typically forwards to the model and divides by 4.
func EstimateTokens(t Tool) int {
	b, _ := json.Marshal(struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		InputSchema json.RawMessage `json:"input_schema,omitempty"`
	}{t.Name, t.Description, t.InputSchema})
	return (len(b) + 3) / 4
}

func Analyze(tools []Tool) ToolStats {
	st := ToolStats{Tools: len(tools), DestructiveNameNoHint: []string{}}
	for _, t := range tools {
		st.EstTokens += EstimateTokens(t)
		var ro, dh *bool
		if t.Annotations != nil {
			ro, dh = t.Annotations.ReadOnlyHint, t.Annotations.DestructiveHint
		}
		readOnly := ro != nil && *ro
		switch {
		case readOnly:
			st.ReadOnly++
		case dh != nil && *dh:
			st.DestructiveTrue++
		case dh != nil && !*dh:
			st.DestructiveFalse++
		default:
			st.NoHint++
		}
		if !readOnly && !(dh != nil && *dh) && looksDestructive(t.Name) {
			st.DestructiveNameNoHint = append(st.DestructiveNameNoHint, t.Name)
		}
	}
	return st
}
