package jalali

import "testing"

func TestAnchors(t *testing.T) {
	cases := []struct {
		y, m, d int
		iso     string
	}{
		{1403, 1, 1, "2024-03-20"},
		{1402, 12, 29, "2024-03-19"},
		{1399, 12, 30, "2021-03-20"},
		{1404, 1, 1, "2025-03-21"},
		{1404, 9, 12, "2025-12-03"},
	}
	for _, c := range cases {
		got, err := ToGregorian(c.y, c.m, c.d)
		if err != nil {
			t.Fatalf("%v: %v", c, err)
		}
		if got.Format("2006-01-02") != c.iso {
			t.Errorf("ToGregorean(%d/%d/%d)=%s want %s", c.y, c.m, c.d, got.Format("2006-01-02"), c.iso)
		}
		gy, gm, gd := FromGregorian(got)
		if gy != c.y || gm != c.m || gd != c.d {
			t.Errorf("roundtrip %d/%d/%d -> %d/%d/%d", c.y, c.m, c.d, gy, gm, gd)
		}
	}
}

func TestParse(t *testing.T) {
	y, m, d, err := Parse("۱۴۰۴/۹/۱۲")
	if err != nil || y != 1404 || m != 9 || d != 12 {
		t.Fatalf("parse fa: %d/%d/%d %v", y, m, d, err)
	}
	if _, _, _, err := Parse("1404/13/01"); err == nil {
		t.Error("month 13 accepted")
	}
	if _, _, _, err := Parse("1402/12/30"); err == nil {
		t.Error("esfand 30 in non-leap accepted")
	}
	if h, mi, err := ParseClock("۹:۵"); err != nil || h != 9 || mi != 5 {
		t.Errorf("clock: %d:%d %v", h, mi, err)
	}
}

func TestLeap(t *testing.T) {
	if !IsLeap(1399) || IsLeap(1402) || !IsLeap(1403) {
		t.Error("leap wrong")
	}
}
