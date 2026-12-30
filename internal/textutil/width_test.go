package textutil

import (
	"strings"
	"testing"
)

func TestSanitizeStripsTerminalSequencesAndControls(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "sgr", in: "\x1b[31mHK 01\x1b[0m", want: "HK 01"},
		{name: "osc-bel", in: "\x1b]8;;https://example.test\x07link\x1b]8;;\x07", want: "link"},
		{name: "osc-st", in: "\x1b]0;title\x1b\\visible", want: "visible"},
		{name: "c1-csi", in: "\u009b31mred\u009b0m", want: "red"},
		{name: "raw-c1-csi", in: "\x9b31mraw", want: "raw"},
		{name: "c0-and-whitespace", in: "A\tB\nC\rD\x00\x7f\x85E", want: "A B C D E"},
		{name: "bidi-override", in: "\u202eUS 01\u202c", want: "US 01"},
		{name: "invisible-markers", in: "HK\u200b 01\ufeff", want: "HK 01"},
		{name: "line-separator", in: "HK\u2028 01", want: "HK  01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sanitize(tc.in); got != tc.want {
				t.Fatalf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if got, want := Width(tc.in), Width(tc.want); got != want {
				t.Fatalf("Width(%q) = %d, want visible width %d", tc.in, got, want)
			}
		})
	}
}

func TestTruncateSanitizesAndRespectsVisibleWidth(t *testing.T) {
	got := Truncate("\x1b[31mHong Kong\x1b[0m", 5)
	if got != "Ho..." {
		t.Fatalf("Truncate = %q, want %q", got, "Ho...")
	}
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("Truncate leaked a control sequence: %q", got)
	}
	if width := Width(got); width > 5 {
		t.Fatalf("Truncate width = %d, want <= 5", width)
	}
}

func TestWidthConservativelyHandlesWideAmbiguousAndEmojiSequences(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{name: "flag pair", in: "🇺🇸", want: 2},
		{name: "cjk", in: "香港", want: 4},
		{name: "ambiguous symbols", in: "●│…—", want: 8},
		{name: "emoji variation selector", in: "☀️", want: 2},
		{name: "keycap", in: "1️⃣", want: 2},
		{name: "combining mark", in: "e\u0301", want: 1},
		{name: "zwj sequence conservative", in: "👩‍💻", want: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Width(tc.in); got != tc.want {
				t.Fatalf("Width(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}

	if got := Truncate("🇺🇸United States", 6); got != "🇺🇸U..." {
		t.Fatalf("Truncate flag name = %q, want %q", got, "🇺🇸U...")
	}
	if got := Width(Truncate("🇺🇸United States", 6)); got != 6 {
		t.Fatalf("truncated flag name width = %d, want 6", got)
	}
}

func TestWrapPreservesIntentionalNewlinesAndSanitizesLines(t *testing.T) {
	got := Wrap("first\x1b[31m\nsecond\x1b[0m", 20)
	want := []string{"first", "second"}
	if len(got) != len(want) {
		t.Fatalf("Wrap returned %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Wrap[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
