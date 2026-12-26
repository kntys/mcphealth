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

	ReadOnly                 int      `json:"read_only"`                   // readOnlyHint: true
	DestructiveTrue          int      `json:"destructive_true"`            // destructiveHint: true (explicit)
	DestructiveFalse         int      `json:"destructive_false"`           // destructiveHint: false (explicit)
	NoHint                   int      `json:"no_hint"`                     // neither readOnlyHint:true nor destructiveHint set
	DestructiveNameNoHint    []string `json:"destructive_name_no_hint"`    // name looks like a write/delete and there is no hint
	DestructiveNameHintFalse []string `json:"destructive_name_hint_false"` // same, but the author set destructiveHint: false
}

// Verbs that suggest a tool changes or removes something. Name-based only:
// the result is a list of candidates for a human to look at.
var destructiveVerbs = map[string]bool{}

func init() {
	for _, v := range strings.Fields(`delete del remove rm drop destroy purge truncate wipe kill terminate
		reset overwrite revoke uninstall erase clear merge push deploy exec execute run shell
		write update edit patch put set move rename send post transfer pay cancel archive close
		add create insert save copy duplicate replace apply import upload install publish modify change
		trash tidy`) {
		destructiveVerbs[v] = true
	}
	for _, v := range strings.Fields(`list get read fetch count describe show view query`) {
		readVerbs[v] = true
	}
}

// A name that starts with one of these, such as get_merge_requests or
// dataMerge_listFields, reads something even if a later word looks like a write.
var readVerbs = map[string]bool{}

// Words that keep readVerbs from excusing a name: get_or_create, read_and_delete.
var alwaysWrite = map[string]bool{
	"and": true, "or": true, "delete": true, "remove": true, "destroy": true, "purge": true,
	"wipe": true, "erase": true, "overwrite": true, "replace": true,
}

// splitWords turns "deleteFile", "delete_file", "repo.delete-file" into lowercase words.
var wordRe = regexp.MustCompile(`[A-Z]+[a-z0-9]*|[a-z0-9]+`)

func looksDestructive(name string) bool {
	write, strong := false, false
	for _, w := range wordRe.FindAllString(name, -1) {
		w = strings.ToLower(w)
		write = write || destructiveVerbs[w]
		strong = strong || alwaysWrite[w]
	}
	return write && (strong || !startsWithRead(name))
}

// startsWithRead looks at the word that acts as the verb: the first word of the
// name, or of its last part when that part has several words of its own
// (dataMerge_listFields reads, list_applyToParagraph does not).
func startsWithRead(name string) bool {
	parts := strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune("_-./:", r) })
	if len(parts) == 0 {
		return false
	}
	words := wordRe.FindAllString(parts[len(parts)-1], -1)
	if len(words) < 2 {
		words = wordRe.FindAllString(parts[0], -1)
	}
	return len(words) > 0 && readVerbs[strings.ToLower(words[0])]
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
	st := ToolStats{Tools: len(tools), DestructiveNameNoHint: []string{}, DestructiveNameHintFalse: []string{}}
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
			if dh == nil {
				st.DestructiveNameNoHint = append(st.DestructiveNameNoHint, t.Name)
			} else {
				st.DestructiveNameHintFalse = append(st.DestructiveNameHintFalse, t.Name)
			}
		}
	}
	return st
}
