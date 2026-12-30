package tui

import (
	"strconv"
	"strings"

	"github.com/termclash/termclash/internal/textutil"
)

// style is a small ANSI SGR description. Colours use the 256-colour palette;
// the TUI uses reverse video for selection so it remains readable on the light
// and dark terminal themes common on servers.
type style struct {
	fg        string
	bold      bool
	dim       bool
	reverse   bool
	underline bool
}

func (s style) ansi() string {
	if s == (style{}) {
		return ""
	}
	codes := []string{"0"}
	if s.bold {
		codes = append(codes, "1")
	}
	if s.dim {
		codes = append(codes, "2")
	}
	if s.reverse {
		codes = append(codes, "7")
	}
	if s.underline {
		codes = append(codes, "4")
	}
	if s.fg != "" {
		codes = append(codes, s.fg)
	}
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

const ansiReset = "\x1b[0m"

type span struct {
	text  string
	style style
}

type line []span

var (
	accent     = style{fg: "38;5;44", bold: true}
	accentOnly = style{fg: "38;5;44"}
	good       = style{fg: "38;5;42", bold: true}
	warn       = style{fg: "38;5;214", bold: true}
	bad        = style{fg: "38;5;203", bold: true}
	muted      = style{fg: "38;5;244"}
	dimStyle   = style{dim: true}
	bold       = style{bold: true}
	selected   = style{reverse: true, bold: true, fg: "38;5;44"}
)

func text(s string) line { return line{{text: s}} }

func styled(s string, st style) line { return line{{text: s, style: st}} }

func (l line) add(s string, st style) line {
	return append(l, span{text: s, style: st})
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

func spansWidth(l line) int {
	w := 0
	for _, sp := range l {
		w += textutil.Width(strings.ReplaceAll(sp.text, "\n", " "))
	}
	return w
}

// clipLine removes content beyond width cells without emitting ANSI codes. It
// returns complete spans; a wide rune that would cross the boundary is dropped.
func clipLine(l line, width int) line {
	if width <= 0 {
		return nil
	}
	out := make(line, 0, len(l))
	used := 0
	for _, sp := range l {
		clean := textutil.Sanitize(sp.text)
		var b strings.Builder
		for i := 0; i < len(clean); {
			size, rw := textutil.NextCluster(clean[i:])
			if size == 0 {
				break
			}
			if used+rw > width {
				if b.Len() > 0 {
					out = append(out, span{text: b.String(), style: sp.style})
				}
				return out
			}
			b.WriteString(clean[i : i+size])
			i += size
			used += rw
		}
		if b.Len() > 0 {
			out = append(out, span{text: b.String(), style: sp.style})
		}
	}
	return out
}

// fitLine emits a line padded to exactly width cells with ANSI SGR applied.
func fitLine(l line, width int) string {
	if width <= 0 {
		return ""
	}
	clipped := clipLine(l, width)
	var b strings.Builder
	used := 0
	for _, sp := range clipped {
		if sp.style == (style{}) {
			b.WriteString(sp.text)
		} else {
			b.WriteString(sp.style.ansi())
			b.WriteString(sp.text)
			b.WriteString(ansiReset)
		}
		used += textutil.Width(sp.text)
	}
	if used < width {
		b.WriteString(strings.Repeat(" ", width-used))
	}
	return b.String()
}

func renderFrame(lines []line, width, height int) string {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	var b strings.Builder
	for i := 0; i < height; i++ {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString("\x1b[")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(";1H\x1b[2K")
		if i < len(lines) {
			b.WriteString(fitLine(lines[i], width))
		} else {
			b.WriteString(spaces(width))
		}
	}
	b.WriteString(ansiReset)
	return b.String()
}

// boxLines renders a bordered section of exactly len(content)+2 lines. Every
// returned line has display width == width.
func boxLines(width int, title string, content []line, border, titleStyle style) []line {
	if width < 8 {
		width = 8
	}
	maxTitle := width - 6
	title = textutil.Truncate(title, maxTitle)
	fill := width - textutil.Width(title) - 5
	if fill < 1 {
		fill = 1
	}
	top := line{
		{text: "+- ", style: border},
		{text: title, style: titleStyle},
		{text: " " + strings.Repeat("-", fill) + "+", style: border},
	}
	out := make([]line, 0, len(content)+2)
	out = append(out, top)
	inner := width - 4
	for _, contentLine := range content {
		clipped := clipLine(contentLine, inner)
		row := line{{text: "| ", style: border}}
		row = append(row, clipped...)
		used := spansWidth(clipped)
		row = append(row, span{text: spaces(inner-used) + " |", style: border})
		out = append(out, row)
	}
	out = append(out, line{{text: "+" + strings.Repeat("-", width-2) + "+", style: border}})
	return out
}

// plainRow converts fixed-width cells into a single styled row.
func plainRow(cells []string, widths []int, st style) line {
	var b strings.Builder
	for i := range widths {
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}
		b.WriteString(textutil.PadRight(cell, widths[i]))
		if i < len(widths)-1 {
			b.WriteString("  ")
		}
	}
	return line{{text: b.String(), style: st}}
}

func blankBody(n int) []line {
	out := make([]line, n)
	return out
}

// padLine clips a line to width and pads it with plain spaces to exactly width.
func padLine(l line, width int) line {
	if width <= 0 {
		return nil
	}
	out := clipLine(l, width)
	used := spansWidth(out)
	if used < width {
		out = append(out, span{text: strings.Repeat(" ", width-used)})
	}
	return out
}

// tailFit keeps the end of s (where the typing cursor is) within width cells.
func tailFit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	used := textutil.Width(s)
	if used <= width {
		return s
	}
	for i := 0; i < len(s) && used > width; {
		size, cells := textutil.NextCluster(s[i:])
		if size == 0 {
			return ""
		}
		i += size
		used -= cells
		if used <= width {
			return s[i:]
		}
	}
	return ""
}
