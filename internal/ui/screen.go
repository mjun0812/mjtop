package ui

import (
	"bufio"
	"cmp"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/gdamore/tcell/v2/terminfo"
	"github.com/rivo/uniseg"
)

// Screen is the drawing surface shared by real and simulated terminals.
type Screen interface {
	Size() (int, int)
	ShowCursor(int, int)
	HideCursor()
	PutStrStyled(int, int, string, tcell.Style)
	Show()
}

type InteractiveScreen interface {
	Screen
	Init() error
	Fini()
	Events() <-chan tcell.Event
}

func NewScreen() (InteractiveScreen, error) {
	return newScreen(nil)
}

func newScreen(tty tcell.Tty) (InteractiveScreen, error) {
	ti, err := tcell.LookupTerminfo(os.Getenv("TERM"))
	if err != nil {
		return nil, err
	}
	locale := strings.ToLower(cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG"), "utf-8"))
	// Other terminals need tcell's cursor addressing, color or charset conversion.
	if os.Getenv("NO_COLOR") != "" || !ti.XTermLike || ti.Colors < 16 || ti.SetCursor != "\x1b[%i%p1%d;%p2%dH" ||
		(!strings.Contains(locale, "utf-8") && !strings.Contains(locale, "utf8")) {
		screen, err := tcell.NewTerminfoScreenFromTtyTerminfo(tty, ti)
		if err != nil {
			return nil, err
		}
		return mouseScreen{screen}, nil
	}
	if tty == nil {
		tty, err = tcell.NewDevTty()
		if err != nil {
			return nil, err
		}
	}
	s := &terminal{tty: tty, ti: ti, palette: make(map[tcell.Style]uint8)}
	s.registerStyle(plain)
	return s, nil
}

type mouseScreen struct{ tcell.Screen }

func (s mouseScreen) Init() error {
	if err := s.Screen.Init(); err != nil {
		return err
	}
	s.EnableMouse(tcell.MouseButtonEvents)
	return nil
}

func (s mouseScreen) Events() <-chan tcell.Event {
	ch := make(chan tcell.Event)
	go s.ChannelEvents(ch, nil)
	return ch
}

type terminal struct {
	events           chan tcell.Event
	stopped          chan struct{}
	tty              tcell.Tty
	ti               *terminfo.Terminfo
	resized          atomic.Bool
	w, h             int
	cursorX, cursorY int
	palette          map[tcell.Style]uint8
	lastStyle        tcell.Style
	lastID           uint8
	styles           []string
	prev, next       frame
	buf              []byte
	reset            bool
}

// The common case is a single rune with one of a handful of styles. Keep
// multi-rune graphemes separately, so the grid contains no Go pointers.
type frame struct {
	cells    []glyph
	clusters map[int]string
}

// The upper byte holds the palette index. The remaining bits fit any
// Unicode code point and two markers outside the Unicode range.
type glyph uint32

const (
	continuation = utf8.MaxRune + 1
	cluster      = utf8.MaxRune + 2
)

func cell(r rune, style uint8) glyph { return glyph(r) | glyph(style)<<24 }

func (s *terminal) Init() error {
	if err := s.tty.Start(); err != nil {
		return err
	}
	ti := s.ti
	if os.Getenv("TCELL_ALTSCREEN") != "disable" {
		io.WriteString(s.tty, ti.EnterCA)
	}
	// Enable xterm/kitty key reporting and SGR button events, without motion.
	io.WriteString(s.tty, ti.EnterKeypad+ti.HideCursor+ti.DisableAutoMargin+ti.Clear+"\x1b[>4;2m\x1b[>1u\x1b[?1000h\x1b[?1006h")

	// tcell clips mouse coordinates to its grid. Size just the decoder so we
	// don't allocate a second screen-sized cell buffer for input.
	s.events = make(chan tcell.Event, 64)
	s.stopped = make(chan struct{})
	input := tcell.NewInputProcessor(s.events)
	notify := func() {
		if size, err := s.tty.WindowSize(); err == nil {
			s.resized.Store(true)
			input.SetSize(size.Width, size.Height)
		}
	}
	s.tty.NotifyResize(notify)
	notify()
	go s.readInput(input)
	return nil
}

func (s *terminal) readInput(input tcell.InputProcessor) {
	defer close(s.stopped)
	reader := bufio.NewReader(s.tty)
	var buf [utf8.UTFMax]byte
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			s.events <- tcell.NewEventError(err)
			return
		}
		input.ScanUTF8(buf[:utf8.EncodeRune(buf[:], r)])
	}
}

func (s *terminal) Events() <-chan tcell.Event { return s.events }

func (s *terminal) Fini() {
	s.tty.NotifyResize(nil)
	s.tty.Drain()
	// The UI may quit in the middle of a paste while the decoder is sending.
drain:
	for {
		select {
		case <-s.events:
		case <-s.stopped:
			break drain
		}
	}
	ti := s.ti
	io.WriteString(s.tty, "\x1b[?1006l\x1b[?1000l\x1b[<u\x1b[>4;0m"+ti.ShowCursor+ti.ResetFgBg+ti.AttrOff+ti.ExitKeypad+ti.EnableAutoMargin)
	if os.Getenv("TCELL_ALTSCREEN") != "disable" {
		io.WriteString(s.tty, ti.ExitCA)
	}
	s.tty.Stop()
	s.tty.Close()
}

func (s *terminal) Size() (int, int) {
	resize := s.resized.Swap(false)
	size, err := s.tty.WindowSize()
	if err == nil && (resize || s.w != size.Width || s.h != size.Height) {
		s.w, s.h = size.Width, size.Height
		s.prev = frame{cells: make([]glyph, s.w*s.h)}
		s.next = frame{cells: make([]glyph, s.w*s.h)}
		s.reset = true
	}
	return s.w, s.h
}

func (s *terminal) HideCursor()         { s.cursorX = -1 }
func (s *terminal) ShowCursor(x, y int) { s.cursorX, s.cursorY = x, y }

func (s *terminal) styleID(style tcell.Style) uint8 {
	// Plain is registered first. Plots often repeat one style for hundreds of cells.
	if style == plain {
		return 0
	}
	if style == s.lastStyle {
		return s.lastID
	}
	id, ok := s.palette[style]
	if !ok {
		id = s.registerStyle(style)
	}
	s.lastStyle, s.lastID = style, id
	return id
}

func (s *terminal) registerStyle(style tcell.Style) uint8 {
	fg, bg, attrs := style.Decompose()
	ti := s.ti
	code := ti.AttrOff
	if fg.Valid() {
		code += ti.TParm(ti.SetFg, int(fg&255))
	}
	if bg.Valid() {
		code += ti.TParm(ti.SetBg, int(bg&255))
	}
	if attrs&tcell.AttrBold != 0 {
		code += ti.Bold
	}
	if attrs&tcell.AttrDim != 0 {
		code += ti.Dim
	}
	if attrs&tcell.AttrItalic != 0 {
		code += ti.Italic
	}
	id := uint8(len(s.styles))
	s.palette[style] = id
	s.styles = append(s.styles, code)
	return id
}

func (s *terminal) PutStrStyled(x, y int, text string, style tcell.Style) {
	s.put(x, y, s.w-x, text, style)
}

func (s *terminal) put(x, y, columns int, text string, style tcell.Style) {
	id := s.styleID(style)
	i := y*s.w + x
	end := i + columns
	for text != "" && i < end {
		r := rune(text[0])
		width := 1
		if r < utf8.RuneSelf && (len(text) == 1 || text[1] < utf8.RuneSelf) {
			text = text[1:]
			if r < ' ' || r == 127 {
				continue
			}
		} else {
			var g string
			g, text, width, _ = uniseg.FirstGraphemeClusterInString(text, -1)
			if width == 0 {
				continue
			}
			if i+width > end {
				break
			}
			ch, n := utf8.DecodeRuneInString(g)
			r = ch
			if n < len(g) {
				if s.next.clusters == nil {
					s.next.clusters = make(map[int]string)
				}
				s.next.clusters[i] = g
				r = cluster
			}
		}
		if r == ' ' && id == 0 {
			r = 0
		}
		s.next.cells[i] = cell(r, id)
		for j := 1; j < width; j++ {
			s.next.cells[i+j] = continuation
		}
		i += width
	}
}

func moveTo(b []byte, x, y int) []byte {
	b = append(b, '\x1b', '[')
	b = strconv.AppendInt(b, int64(y+1), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(x+1), 10)
	return append(b, 'H')
}

func (s *terminal) Show() {
	b := append(s.buf[:0], "\x1b[?2026h\x1b[?25l"...)
	if s.reset {
		b = append(b, "\x1b[0m\x1b[2J"...)
		s.reset = false
	}
	xpos, style := -1, -1
	for i, g := range s.next.cells {
		char := rune(g & 0xffffff)
		if char == continuation {
			if xpos == i {
				xpos++
			}
			continue
		}
		if g == s.prev.cells[i] && (char != cluster || s.next.clusters[i] == s.prev.clusters[i]) {
			continue
		}
		if xpos != i || i%s.w == 0 {
			b = moveTo(b, i%s.w, i/s.w)
		}
		if style != int(g>>24) {
			style = int(g >> 24)
			b = append(b, s.styles[style]...)
		}
		switch char {
		case 0:
			b = append(b, ' ')
		case cluster:
			b = append(b, s.next.clusters[i]...)
		default:
			b = utf8.AppendRune(b, char)
		}
		xpos = i + 1
	}
	if s.cursorX >= 0 {
		b = moveTo(b, s.cursorX, s.cursorY)
		b = append(b, "\x1b[?25h"...)
	}
	b = append(b, "\x1b[?2026l"...)
	s.tty.Write(b)
	s.buf = b
	s.prev, s.next = s.next, s.prev
	clear(s.next.cells)
	clear(s.next.clusters)
}
