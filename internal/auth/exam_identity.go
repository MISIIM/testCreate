package auth

import "strings"

// NormalizeExamIdentifier matches the identity used by attempt uniqueness.
// Normalizes Persian/Arabic-Indic digits, Arabic ي/ك variants, ZWNJ, and whitespace/separators.
func NormalizeExamIdentifier(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.NewReplacer(
		"۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9",
		"٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4", "٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9",
		"ي", "ی", "ك", "ک",
		"\u200c", "", "\u200d", "", "\ufeff", "",
		" ", "", "\t", "", "\r", "", "\n", "", "-", "", "_", "",
	).Replace(s)
}
