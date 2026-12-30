package scripthelpers

import "strings"

// ScriptBlockLength returns the byte length of the "< { ... }" or
// "> {% ... %}" block at the start of text. Braces inside strings, comments
// and regular expressions are ignored. An unterminated block spans all of
// text.
func ScriptBlockLength(text string) int {
	open := strings.IndexByte(text, '{')
	if open < 0 {
		return len(text)
	}
	if strings.HasPrefix(text[open:], "{%") {
		if end := strings.Index(text, "%}"); end >= 0 {
			return end + 2
		}
		return len(text)
	}
	depth := 0
	last := byte('{') // last significant character, to tell regex from division
	for i := open; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '{':
			depth++
		case c == '}':
			if depth--; depth == 0 {
				return i + 1
			}
		case c == '"' || c == '\'' || c == '`':
			i = skipQuoted(text, i, c)
		case c == '/' && strings.HasPrefix(text[i:], "//"):
			for i+1 < len(text) && text[i+1] != '\n' {
				i++
			}
			continue
		case c == '/' && strings.HasPrefix(text[i:], "/*"):
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return len(text)
			}
			i += end + 3
			continue
		case c == '/' && strings.IndexByte("(,=:[!&|?{};+-*%<>~^", last) >= 0:
			i = skipRegex(text, i)
		}
		if c != ' ' && c != '\t' && c != '\n' {
			last = c
		}
	}
	return len(text)
}

func skipQuoted(text string, i int, quote byte) int {
	for j := i + 1; j < len(text); j++ {
		switch {
		case text[j] == '\\':
			j++
		case text[j] == quote:
			return j
		case text[j] == '\n' && quote != '`':
			return j
		}
	}
	return len(text)
}

func skipRegex(text string, i int) int {
	inClass := false
	for j := i + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '\n':
			return i // not a regex after all
		case '/':
			if !inClass {
				return j
			}
		}
	}
	return i
}

// CleanScript strips the "< { }" / "> {% %}" markers from a script block,
// returning plain JavaScript with its indentation intact.
func CleanScript(script string) string {
	s := script
	if t := strings.TrimSpace(script); t != "" && (t[0] == '<' || t[0] == '>') {
		s = strings.TrimSpace(t[1:])
		if inner, ok := strings.CutPrefix(s, "{%"); ok {
			s = strings.TrimSuffix(inner, "%}")
		} else if inner, ok := strings.CutPrefix(s, "{"); ok {
			s = strings.TrimSuffix(inner, "}")
		}
	}
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	return strings.TrimRight(strings.Join(lines, "\n"), " \t\n")
}
