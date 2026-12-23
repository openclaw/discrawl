package cli

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// bodyText marks a printText argument whose tabs and line breaks are kept.
type bodyText string

// printText formats text for people. String arguments stay on one line, and
// control characters in them appear as codes such as \u001b.
func printText(w io.Writer, format string, args ...any) (int, error) {
	for i, arg := range args {
		switch value := arg.(type) {
		case string:
			args[i] = escapeLine(value)
		case bodyText:
			args[i] = escapeText(string(value))
		}
	}
	return fmt.Fprintf(w, format, args...)
}

// escapeLine shows control characters, tabs, and line breaks in a label as
// codes so the label stays on one line.
func escapeLine(value string) string {
	return escapeControls(value, false)
}

// escapeText shows control characters as codes and keeps tabs and line breaks.
func escapeText(value string) string {
	return escapeControls(strings.ReplaceAll(value, "\r\n", "\n"), true)
}

func escapeControls(value string, multiline bool) string {
	var out strings.Builder
	out.Grow(len(value))
	for i, r := range value {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(value[i:], string(r)):
			fmt.Fprintf(&out, `\x%02x`, value[i])
		case multiline && (r == '\n' || r == '\t'):
			out.WriteRune(r)
		case unicode.IsControl(r) || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}
