// Package plaintext checks words that people or plugins write and others
// read, such as the welcome message and a plugin's tour.
package plaintext

import (
	"strings"
	"unicode"
)

// Control says whether s holds a character that could disguise what it
// says: a control character (a line break is fine when newlines is set) or
// one that changes the direction of the text around it.
func Control(s string, newlines bool) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return (unicode.IsControl(r) && !(newlines && r == '\n')) || unicode.Is(unicode.Bidi_Control, r)
	}) >= 0
}
