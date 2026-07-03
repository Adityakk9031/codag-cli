package setup

import "testing"

func TestShouldColor(t *testing.T) {
	cases := []struct {
		noColor string
		isTTY   bool
		want    bool
	}{
		{"", true, true},    // interactive terminal → color
		{"", false, false},  // piped/redirected → plain
		{"1", true, false},  // NO_COLOR always wins
		{"x", false, false}, // any non-empty NO_COLOR value counts
	}
	for _, c := range cases {
		if got := shouldColor(c.noColor, c.isTTY); got != c.want {
			t.Errorf("shouldColor(%q, %v) = %v, want %v", c.noColor, c.isTTY, got, c.want)
		}
	}
}

func TestStyleIsPlainWhenColorsDisabled(t *testing.T) {
	orig := colorsEnabled
	defer func() { colorsEnabled = orig }()

	colorsEnabled = false
	for _, f := range []func(string) string{bold, dim, green, yellow, red} {
		if got := f("hello"); got != "hello" {
			t.Errorf("styled output with colors disabled = %q, want plain %q", got, "hello")
		}
	}

	colorsEnabled = true
	if got := bold("hello"); got != "\x1b[1mhello\x1b[0m" {
		t.Errorf("bold with colors enabled = %q", got)
	}
}
