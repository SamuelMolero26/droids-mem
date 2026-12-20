package db

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Fingerprint hashes what makes two lessons the same: project, kind, and the
// ordered words of title and learned. `what` and tags are context, not identity.
// %q keeps field and word boundaries unambiguous.
func Fingerprint(taskType, kind, title, learned string) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q",
		taskType, kind, identityWords(title), identityWords(learned)))
	return hex.EncodeToString(h[:])
}

// identityWords normalizes only ASCII formatting: case, spacing and sentence
// punctuation at the end of a word. Word order and everything else is meaning.
func identityWords(s string) []string {
	var words []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" \t\n\r", r) }) {
		w = strings.TrimRight(w, ".,;:!?")
		if w == "" {
			continue
		}
		b := []byte(w)
		for i, c := range b {
			if 'A' <= c && c <= 'Z' {
				b[i] = c + 'a' - 'A'
			}
		}
		words = append(words, string(b))
	}
	return words
}
