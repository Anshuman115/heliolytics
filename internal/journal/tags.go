// Package journal holds the rules of the day journal: which tags a day may
// carry, and how the nights after a tag compare with the other nights. No I/O.
package journal

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxTags      = 8
	MaxTagRunes  = 24
	MaxTextRunes = 500
)

// FixedTags are the tags every owner has, by ID.
var FixedTags = []string{"alcohol", "late_meal", "late_caffeine", "travel", "ill", "stressed"}

// CleanTag returns the stored form of a tag, or false when it is not allowed.
func CleanTag(raw string) (string, bool) {
	tag := strings.ToLower(strings.TrimSpace(raw))
	for strings.Contains(tag, "  ") {
		tag = strings.ReplaceAll(tag, "  ", " ")
	}
	// "Late meal" typed by hand is the fixed tag, not a second one beside it.
	words := strings.FieldsFunc(tag, func(r rune) bool { return r == ' ' || r == '-' || r == '_' })
	if id := strings.Join(words, "_"); slices.Contains(FixedTags, id) {
		return id, true
	}
	if tag == "" || utf8.RuneCountInString(tag) > MaxTagRunes {
		return "", false
	}
	for _, r := range tag {
		// Vowel signs, as in Hindi, are marks and not letters.
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' {
			return "", false
		}
	}
	return tag, true
}

// CleanTags cleans each tag and drops repeats, keeping the order.
func CleanTags(raw []string) ([]string, bool) {
	tags := make([]string, 0, min(len(raw), MaxTags))
	for _, value := range raw {
		tag, ok := CleanTag(value)
		if !ok {
			return nil, false
		}
		if slices.Contains(tags, tag) {
			continue
		}
		if len(tags) == MaxTags {
			return nil, false
		}
		tags = append(tags, tag)
	}
	return tags, true
}

// CleanText returns the stored form of a note, or false when it is not allowed.
// PostgreSQL cannot store a NUL.
func CleanText(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if utf8.RuneCountInString(text) > MaxTextRunes || strings.ContainsRune(text, 0) {
		return "", false
	}
	return text, true
}
