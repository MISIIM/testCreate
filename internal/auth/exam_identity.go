package auth

import "strings"

// NormalizeExamIdentifier matches the identity used by attempt uniqueness.
func NormalizeExamIdentifier(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.NewReplacer("۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9", " ", "", "-", "", "_", "").Replace(s)
}
