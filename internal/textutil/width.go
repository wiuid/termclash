// Package textutil provides terminal display-width helpers without external
// dependencies. It is shared by the CLI tables and the TUI renderer.
package textutil

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type runeRange struct {
	lo rune
	hi rune
}

func inRuneRanges(r rune, ranges []runeRange) bool {
	lo, hi := 0, len(ranges)
	for lo < hi {
		mid := lo + (hi-lo)/2
		switch {
		case r < ranges[mid].lo:
			hi = mid
		case r > ranges[mid].hi:
			lo = mid + 1
		default:
			return true
		}
	}
	return false
}

// RuneWidth returns the maximum number of terminal cells r can occupy. East
// Asian ambiguous runes are counted as two cells so CJK terminals that render
// them wide cannot overflow a line; terminals that render them narrow simply
// leave extra padding instead of wrapping.
func RuneWidth(r rune) int {
	if r == 0 {
		return 0
	}
	if r < 32 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) ||
		r == 0x200b || r == 0xfeff {
		return 0
	}
	if inRuneRanges(r, eawWideRanges) || inRuneRanges(r, eawFullwidthRanges) ||
		(r >= 0x1f300 && r <= 0x1faff) || inRuneRanges(r, eawAmbiguousRanges) {
		return 2
	}
	return 1
}

const (
	variationSelector16 = 0xfe0f
	zeroWidthJoiner     = 0x200d
)

func isRegionalIndicator(r rune) bool {
	return r >= 0x1f1e6 && r <= 0x1f1ff
}

// NextCluster returns the byte length and conservative cell width of the first
// grapheme-like cluster in s. It keeps a base rune with its combining marks,
// variation selectors, ZWJ extensions and emoji modifiers so callers never cut
// a cluster in half.
func NextCluster(s string) (size, width int) {
	if s == "" {
		return 0, 0
	}
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n == 1 {
		return 1, 1
	}
	size = n
	width = RuneWidth(r)
	if isRegionalIndicator(r) && size < len(s) {
		next, nextN := utf8.DecodeRuneInString(s[size:])
		if isRegionalIndicator(next) {
			size += nextN
			width += RuneWidth(next)
		}
	}
	for size < len(s) {
		next, nextN := utf8.DecodeRuneInString(s[size:])
		switch {
		case next == variationSelector16:
			if width > 0 && width < 2 {
				width = 2
			}
			size += nextN
		case next == zeroWidthJoiner:
			size += nextN
			if size < len(s) {
				joined, joinedN := utf8.DecodeRuneInString(s[size:])
				width += RuneWidth(joined)
				size += joinedN
			}
		case next >= 0x1f3fb && next <= 0x1f3ff:
			width += RuneWidth(next)
			size += nextN
		case RuneWidth(next) == 0:
			size += nextN
		default:
			return size, width
		}
	}
	return size, width
}

// Sanitize removes terminal escape sequences, C0/C1 control characters and
// bidirectional overrides from text intended for terminal display. Tabs and line
// breaks are replaced with spaces so callers can lay text out in a single cell.
func Sanitize(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if s[i] == 0x85 {
				b.WriteByte(' ')
				i++
				continue
			}
			i = skipRawControlByte(s, i)
			continue
		}
		switch {
		case r == 0x1b:
			i = skipEscapeSequence(s, i+size)
			continue
		case r == 0x9b:
			i = skipCSI(s, i+size)
			continue
		case r == 0x90 || r == 0x98 || r == 0x9d || r == 0x9e || r == 0x9f:
			i = skipStringControl(s, i+size)
			continue
		case r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == 0x85:
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// Drop remaining C0/C1 controls and DEL.
		case isBidiControl(r):
			// Drop bidi overrides and isolates so labels cannot spoof their
			// visual direction in the terminal.
		case r == 0x200b || r == 0xfeff:
			// Invisible zero-width markers add no value to a display label.
		case r == 0x2028 || r == 0x2029:
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

func skipRawControlByte(s string, i int) int {
	switch s[i] {
	case 0x90, 0x98, 0x9d, 0x9e, 0x9f:
		return skipStringControl(s, i+1)
	case 0x9b:
		return skipCSI(s, i+1)
	default:
		return i + 1
	}
}

func skipEscapeSequence(s string, i int) int {
	if i >= len(s) {
		return i
	}
	switch s[i] {
	case '[':
		return skipCSI(s, i+1)
	case ']', 'P', 'X', '^', '_':
		return skipStringControl(s, i+1)
	}
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < len(s) && s[i] >= 0x30 && s[i] <= 0x7e {
		return i + 1
	}
	return i
}

func skipCSI(s string, i int) int {
	for i < len(s) {
		c := s[i]
		if c >= 0x40 && c <= 0x7e {
			return i + 1
		}
		if c >= 0x20 && c <= 0x3f {
			i++
			continue
		}
		return i
	}
	return i
}

func skipStringControl(s string, i int) int {
	for i < len(s) {
		if s[i] == 0x07 || s[i] == 0x9c {
			return i + 1
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		if s[i] == 0xc2 && i+1 < len(s) && s[i+1] == 0x9c {
			return i + 2
		}
		i++
	}
	return i
}

func isBidiControl(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f ||
		(r >= 0x202a && r <= 0x202e) ||
		(r >= 0x2066 && r <= 0x2069)
}

func widthClean(s string) int {
	w := 0
	for i := 0; i < len(s); {
		size, cells := NextCluster(s[i:])
		if size == 0 {
			break
		}
		w += cells
		i += size
	}
	return w
}

// Width returns the display width of s after removing terminal control
// sequences. Styling is still applied by callers as separate spans.
func Width(s string) int {
	return widthClean(Sanitize(s))
}

// Truncate shortens s to at most max cells. It never splits a cluster and uses
// ASCII dots so the result has the same width in narrow and wide ambiguous
// terminals.
func Truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	s = Sanitize(s)
	if widthClean(s) <= max {
		return s
	}
	const ell = "..."
	ellW := len(ell)
	if max <= ellW {
		return strings.Repeat(".", max)
	}
	var b strings.Builder
	w := 0
	limit := max - ellW
	for i := 0; i < len(s); {
		size, cells := NextCluster(s[i:])
		if size == 0 || w+cells > limit {
			break
		}
		b.WriteString(s[i : i+size])
		w += cells
		i += size
	}
	b.WriteString(ell)
	return b.String()
}

// PadRight pads s with spaces to exactly width cells. If s is wider, it is
// truncated. The returned string's display width is always width.
func PadRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = Truncate(s, width)
	gap := width - widthClean(s)
	if gap > 0 {
		s += strings.Repeat(" ", gap)
	}
	return s
}

// PadLeft right-aligns s in width cells.
func PadLeft(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = Truncate(s, width)
	gap := width - widthClean(s)
	if gap > 0 {
		s = strings.Repeat(" ", gap) + s
	}
	return s
}

// Wrap wraps s at cell width on whitespace where possible. It is primarily
// used for help text inside the TUI.
func Wrap(s string, width int) []string {
	if width <= 0 {
		return nil
	}
	var lines []string
	for _, raw := range strings.Split(s, "\n") {
		raw = Sanitize(raw)
		if widthClean(raw) <= width {
			lines = append(lines, raw)
			continue
		}
		type wrapCluster struct {
			text  string
			width int
		}
		var cur []wrapCluster
		curW := 0
		for i := 0; i < len(raw); {
			size, cw := NextCluster(raw[i:])
			if size == 0 {
				break
			}
			seg := raw[i : i+size]
			i += size
			if curW+cw > width && len(cur) > 0 {
				// Prefer the last ASCII whitespace in the current line so
				// English prose wraps at word boundaries. CJK text, which has
				// no spaces, still falls back to a hard character boundary.
				split := -1
				for k := len(cur) - 1; k >= 0; k-- {
					if cur[k].text == " " || cur[k].text == "\t" {
						split = k
						break
					}
				}
				if split > 0 {
					var line strings.Builder
					for _, c := range cur[:split] {
						line.WriteString(c.text)
					}
					lines = append(lines, strings.TrimRight(line.String(), " \t"))
					cur = append([]wrapCluster(nil), cur[split+1:]...)
					curW = 0
					for _, c := range cur {
						curW += c.width
					}
				} else {
					var line strings.Builder
					for _, c := range cur {
						line.WriteString(c.text)
					}
					lines = append(lines, line.String())
					cur = nil
					curW = 0
				}
				if seg == " " && len(cur) == 0 {
					continue
				}
			}
			cur = append(cur, wrapCluster{text: seg, width: cw})
			curW += cw
		}
		if len(cur) > 0 {
			var line strings.Builder
			for _, c := range cur {
				line.WriteString(c.text)
			}
			lines = append(lines, line.String())
		}
	}
	return lines
}
