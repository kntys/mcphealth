package main

import "bytes"

// stripJSONC turns JSON with comments and trailing commas, which editors such
// as VS Code accept, into plain JSON. String contents are left alone.
func stripJSONC(b []byte) []byte {
	out := make([]byte, 0, len(b))
	comma := -1 // index in out of a comma that has only seen whitespace since
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"':
			start := i
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
			out = append(out, b[start:min(i+1, len(b))]...)
			comma = -1
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return b // unterminated: let the JSON parser report it
			}
			i += 2 + end + 1
			out = append(out, ' ')
		case c == ',':
			comma = len(out)
			out = append(out, c)
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
			out = append(out, c)
		default:
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				comma = -1
			}
			out = append(out, c)
		}
	}
	return out
}
