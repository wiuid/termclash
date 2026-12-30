package tui

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

type terminal struct {
	in     *os.File
	out    *os.File
	old    *term.State
	raw    bool
	width  int
	height int
}

func enterTerminal(in, out *os.File) (*terminal, error) {
	if in == nil || out == nil {
		return nil, errors.New("TUI requires terminal input and output")
	}
	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return nil, err
	}
	t := &terminal{in: in, out: out, old: state, raw: true}
	// Alternate screen, disabled auto-wrap, hidden cursor, and normal mouse
	// reporting in SGR extended mode. Auto-wrap stays off while the TUI owns
	// the screen so a terminal/font width mismatch can never turn one row into
	// extra physical rows and scroll the fixed chrome away.
	if _, err := io.WriteString(out, "\x1b[?1049h\x1b[?7l\x1b[?25l\x1b[?1000h\x1b[?1006h\x1b[2J\x1b[H"); err != nil {
		_ = term.Restore(int(in.Fd()), state)
		t.raw = false
		return nil, err
	}
	t.width, t.height = t.size()
	return t, nil
}

func (t *terminal) leave() {
	if t == nil || !t.raw {
		return
	}
	// Disable mouse reporting before restoring the normal screen/cursor so the
	// shell does not receive mouse escape sequences after the TUI exits.
	_, _ = io.WriteString(t.out, "\x1b[0m\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?7h\x1b[?1049l")
	if t.old != nil {
		_ = term.Restore(int(t.in.Fd()), t.old)
	}
	t.raw = false
}

func (t *terminal) size() (int, int) {
	w, h, err := term.GetSize(int(t.out.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		w, h = 80, 24
	}
	t.width, t.height = w, h
	return w, h
}

func (t *terminal) render(frame string) error {
	_, err := io.WriteString(t.out, "\x1b[H"+frame)
	return err
}

type keyKind int

const (
	keyRune keyKind = iota
	keyEnter
	keyTab
	keyBackTab
	keyBackspace
	keyEsc
	keyUp
	keyDown
	keyLeft
	keyRight
	keyPgUp
	keyPgDn
	keyHome
	keyEnd
	keyCtrlC
	keyCtrlU
	keyDelete
	keyMouse
)

type keyEvent struct {
	kind         keyKind
	r            rune
	mouseButton  int
	mouseX       int
	mouseY       int
	mouseRelease bool
}

type keyReader struct {
	in   io.Reader
	keys chan keyEvent
	stop chan struct{}
	once sync.Once
}

func startKeyReader(in io.Reader) *keyReader {
	kr := &keyReader{in: in, keys: make(chan keyEvent, 128), stop: make(chan struct{})}
	bytesCh := make(chan byte, 256)
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := in.Read(buf)
			for i := 0; i < n; i++ {
				select {
				case bytesCh <- buf[i]:
				case <-kr.stop:
					return
				}
			}
			if err != nil {
				close(bytesCh)
				return
			}
		}
	}()
	go kr.parse(bytesCh)
	return kr
}

func (kr *keyReader) close() { kr.once.Do(func() { close(kr.stop) }) }

func (kr *keyReader) emit(k keyEvent) bool {
	select {
	case kr.keys <- k:
		return true
	case <-kr.stop:
		return false
	}
}

// nextByte waits up to timeout for the next raw input byte.
func nextByte(bytesCh <-chan byte, timeout time.Duration) (byte, bool, bool) {
	if timeout <= 0 {
		b, ok := <-bytesCh
		return b, ok, !ok
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case b, ok := <-bytesCh:
		return b, ok, !ok
	case <-timer.C:
		return 0, false, false
	}
}

func (kr *keyReader) parse(bytesCh <-chan byte) {
	for {
		b, ok, closed := nextByte(bytesCh, 0)
		if closed {
			return
		}
		if !ok {
			return
		}
		switch b {
		case 0x1b:
			kr.parseEscape(bytesCh)
		case '\r', '\n':
			if !kr.emit(keyEvent{kind: keyEnter}) {
				return
			}
		case '\t':
			if !kr.emit(keyEvent{kind: keyTab}) {
				return
			}
		case 0x7f, 0x08:
			if !kr.emit(keyEvent{kind: keyBackspace}) {
				return
			}
		case 0x03:
			if !kr.emit(keyEvent{kind: keyCtrlC}) {
				return
			}
		case 0x15:
			if !kr.emit(keyEvent{kind: keyCtrlU}) {
				return
			}
		default:
			r, complete := decodeRune(b, bytesCh)
			if !complete {
				continue
			}
			if !kr.emit(keyEvent{kind: keyRune, r: r}) {
				return
			}
		}
	}
}

func decodeRune(b byte, bytesCh <-chan byte) (rune, bool) {
	if b < utf8.RuneSelf {
		return rune(b), true
	}
	buf := []byte{b}
	for !utf8.FullRune(buf) {
		next, ok, closed := nextByte(bytesCh, 0)
		if closed || !ok {
			return utf8.RuneError, false
		}
		buf = append(buf, next)
		if len(buf) > utf8.UTFMax {
			break
		}
	}
	r, _ := utf8.DecodeRune(buf)
	return r, true
}

func (kr *keyReader) parseEscape(bytesCh <-chan byte) {
	b, ok, closed := nextByte(bytesCh, 35*time.Millisecond)
	if closed || !ok {
		_ = kr.emit(keyEvent{kind: keyEsc})
		return
	}
	if b != '[' && b != 'O' {
		_ = kr.emit(keyEvent{kind: keyEsc})
		// Re-process the interrupted byte as a normal key where possible.
		switch {
		case b == '\t':
			_ = kr.emit(keyEvent{kind: keyTab})
		case b == 0x7f || b == 0x08:
			_ = kr.emit(keyEvent{kind: keyBackspace})
		case b >= 32:
			_ = kr.emit(keyEvent{kind: keyRune, r: rune(b)})
		}
		return
	}
	var seq strings.Builder
	for i := 0; i < 64; i++ {
		nb, nok, nclosed := nextByte(bytesCh, 35*time.Millisecond)
		if nclosed || !nok {
			break
		}
		seq.WriteByte(nb)
		if nb >= 0x40 && nb <= 0x7e {
			break
		}
	}
	code := seq.String()
	if strings.HasPrefix(code, "<") {
		if ev, ok := parseSGRMouse(code); ok {
			_ = kr.emit(ev)
			return
		}
	}
	if b == 'O' && len(code) == 1 {
		code = "\x1bO" + code // keep SS3 mapping separate from CSI by prefixing marker
	}
	var k keyKind
	found := true
	switch code {
	case "A":
		k = keyUp
	case "B":
		k = keyDown
	case "C":
		k = keyRight
	case "D":
		k = keyLeft
	case "H", "1~", "7~", "\x1bOH":
		k = keyHome
	case "F", "4~", "8~", "\x1bOF":
		k = keyEnd
	case "5~":
		k = keyPgUp
	case "6~":
		k = keyPgDn
	case "Z":
		k = keyBackTab
	case "3~":
		k = keyDelete
	default:
		found = false
	}
	if found {
		_ = kr.emit(keyEvent{kind: k})
	}
}

// parseSGRMouse decodes an SGR mouse report (the body after CSI, e.g.
// "<0;12;5M") into zero-based cell coordinates. `M` is a press and `m` is a
// release. Buttons: 0 left, 1 middle, 2 right; 64/65 are wheel up/down.
func parseSGRMouse(code string) (keyEvent, bool) {
	if len(code) < 2 || code[0] != '<' {
		return keyEvent{}, false
	}
	final := code[len(code)-1]
	if final != 'M' && final != 'm' {
		return keyEvent{}, false
	}
	parts := strings.Split(code[1:len(code)-1], ";")
	if len(parts) != 3 {
		return keyEvent{}, false
	}
	button, errB := strconv.Atoi(parts[0])
	column, errX := strconv.Atoi(parts[1])
	row, errY := strconv.Atoi(parts[2])
	if errB != nil || errX != nil || errY != nil || column < 1 || row < 1 {
		return keyEvent{}, false
	}
	return keyEvent{
		kind:         keyMouse,
		mouseButton:  button,
		mouseX:       column - 1,
		mouseY:       row - 1,
		mouseRelease: final == 'm',
	}, true
}
