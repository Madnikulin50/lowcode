package storage

import "testing"

func TestSafeKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"a/b/c.pdf", "a/b/c.pdf", true},
		{"/a/b.pdf", "a/b.pdf", true},
		{"a\\b.pdf", "a/b.pdf", true},
		{"..", "", false},
		{"../x", "", false},
		{"a/../../x", "", false},
		{"", "", false},
		{".", "", false},
	}
	for _, tc := range cases {
		got, err := SafeKey(tc.in)
		if tc.ok && (err != nil || got != tc.want) {
			t.Errorf("SafeKey(%q) = %q,%v want %q", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("SafeKey(%q) expected error", tc.in)
		}
	}
}
