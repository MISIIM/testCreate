package panel

import "testing"

func TestNormalizeRosterHeaders(t *testing.T) {
	cases := map[string]string{
		"نام و نام خانوادگی": "name",
		"نام خانوادگی":       "last_name",
		"نام":                "first_name",
		"شماره موبایل":       "mobile",
		"کد ملی":             "identifier",
		"رمز عبور":           "password",
	}
	for input, want := range cases {
		if got := normalizeHeader(input); got != want {
			t.Errorf("normalizeHeader(%q) = %q, want %q", input, got, want)
		}
	}
}
