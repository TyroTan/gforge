package rag

import "strings"

// stem strips common English inflectional suffixes.
// Deterministic: same input always produces same output.
// Pragmatic subset — handles the most common inflections in technical prose.
// Rules are ordered longest-suffix-first to avoid incorrect partial stripping.
func stem(w string) string {
	n := len(w)
	switch {
	case n > 7 && strings.HasSuffix(w, "ations"):
		return w[:n-6] + "ate"
	case n > 6 && strings.HasSuffix(w, "ation"):
		return w[:n-5] + "ate"
	case n > 6 && strings.HasSuffix(w, "ments"):
		return w[:n-5]
	case n > 5 && strings.HasSuffix(w, "ment"):
		return w[:n-4]
	case n > 5 && strings.HasSuffix(w, "ness"):
		return w[:n-4]
	case n > 5 && strings.HasSuffix(w, "able"):
		return w[:n-4]
	case n > 5 && strings.HasSuffix(w, "ible"):
		return w[:n-4]
	case n > 5 && strings.HasSuffix(w, "ings"):
		return w[:n-4]
	case n > 4 && strings.HasSuffix(w, "ing"):
		return w[:n-3]
	case n > 5 && strings.HasSuffix(w, "tion"):
		return w[:n-4]
	case n > 5 && strings.HasSuffix(w, "sion"):
		return w[:n-4]
	case n > 4 && strings.HasSuffix(w, "ies"):
		return w[:n-3] + "y"
	case n > 4 && strings.HasSuffix(w, "ied"):
		return w[:n-3] + "y"
	case n > 3 && strings.HasSuffix(w, "es"):
		return w[:n-2]
	case n > 3 && strings.HasSuffix(w, "ed"):
		return w[:n-2]
	case n > 3 && strings.HasSuffix(w, "ly"):
		return w[:n-2]
	case n > 3 && strings.HasSuffix(w, "er"):
		return w[:n-2]
	}
	return w
}
