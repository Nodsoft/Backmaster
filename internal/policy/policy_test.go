package policy

import (
	"errors"
	"testing"
	"time"
)

func TestPolicy(t *testing.T) {
	for _, n := range []int64{0, 1, 2, 3, 4, 5} {
		if Fresh(4, n, 3) != (n > 1 && n <= 4) {
			t.Error(n)
		}
	}
	if Fresh(1, 1, 0) {
		t.Fatal("zero max age")
	}
	now := time.Date(2026, 1, 2, 0, 1, 2, 0, time.FixedZone("one", 3600))
	for _, tc := range []struct {
		mode, s string
		n       int64
		want    string
	}{
		{"daily", "", 0, "2026-01-01"}, {"daily-time", "a", 0, "2026-01-01T230102Z-a"}, {"daily-serial", "", 7, "2026-01-01-007"}, {"daily-serial", "abc", 1000, "2026-01-01-1000-abc"}, {"daily", "..", 0, ""}, {"bad", "", 0, ""}, {"daily-serial", "", 0, ""}, {"daily-serial", "", -1, ""},
	} {
		got, err := Name(now, tc.mode, tc.s, func(day string) (int64, error) {
			if day != "2026-01-01" || tc.mode != "daily-serial" {
				t.Fatal(day)
			}
			if tc.n < 0 {
				return 0, errors.New("failed")
			}
			return tc.n, nil
		})
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatal(tc, got, err)
		}
	}
	for _, raw := range []string{"", " 2", "2x", "2\n3", "+1", "-1", "9223372036854775808", "0", "01"} {
		if _, e := Number(raw, true); e == nil {
			t.Error(raw)
		}
	}
	if n, e := Number("0\n", false); n != 0 || e != nil {
		t.Fatal(n, e)
	}
}
func FuzzNumber(f *testing.F) {
	f.Add("7\n")
	f.Fuzz(func(t *testing.T, s string) {
		if n, e := Number(s, true); e == nil && n <= 0 {
			t.Fatal(n)
		}
	})
}
