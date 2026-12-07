// Package frontend is pig-atelier's native Pi Atelier D91 frontend slot member.
//
// It implements PiG's extensions/sdk/frontend.Frontend contract and renders:
//   - Atelier's responsive single-line status rail (activity, model, thinking,
//     git branch/dirty, tokens, cost, TTFT/TPS response speed, context %, \A).
//   - Live right-hand Activity sidebar (Project, Agent, Session, Activity with
//     reserved rows and 3s completion glow, TODOs, solid Context bar, 2-column
//     Usage grid, Tools) with top/bottom anchor, framed/minimal styles, and
//     auto/manual hysteresis.
//   - Full-height alt-screen transcript with PgUp/PgDn/mouse scrolling +
//     "Jump to latest ↓", styled Markdown + syntax-highlighted code blocks,
//     collapsible tool/thought cards (Ctrl+E), soft-wrapped composer with real
//     cursor, and framed Selector/Settings/Overlay modals.
package frontend

import (
	"bytes"
	"fmt"
	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	ternfe "github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func Frontend() fe.Frontend {
	return ternfe.Or(newAtelierNativeFrontend(), &atelierFrontend{})
}

type atelierFrontend struct{}

func (f *atelierFrontend) Open(env fe.Env) (fe.Session, error) {
	if env.Getenv != nil && env.Getenv("PIG_ATELIER_STOCK_TUI") == "1" {
		return nil, nil
	}
	if env.Getenv != nil {
		setNoColor(env.Getenv("NO_COLOR") != "")
	} else {
		setNoColor(os.Getenv("NO_COLOR") != "")
	}
	cols := env.Columns
	rows := 24
	ttyFD, hasTTY := ttyFileDescriptor(env.Out)
	if hasTTY {
		if c, r, ok := queryTerminalSize(ttyFD); ok {
			if c > 0 {
				cols = c
			}
			if r > 0 {
				rows = r
			}
		}
	}
	if cols <= 0 {
		cols = 80
	}
	if rows < 6 {
		rows = 24
	}
	s := &session{
		env:          env,
		cols:         cols,
		rows:         rows,
		ttyFD:        ttyFD,
		state:        defaultAtelierState(),
		mainNodes:    make([]treeNode, 0, 16),
		dockNodes:    make([]treeNode, 0, 6),
		overlays:     make([]treeNode, 0, 2),
		overlayCache: make(map[string]fe.Overlay),
		now:          time.Now,
		watchSizes:   hasTTY,
		animStop:     make(chan struct{}),
	}
	s.enterAltScreenLocked()
	if s.watchSizes {
		s.stopResize = watchResize(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.closed || s.suspended {
				return
			}
			if s.refreshTerminalSizeLocked() {
				_ = s.paintLocked()
			}
		})
	}
	go s.runAnimationLoop(s.animStop)
	return s, nil
}

// ttyFileDescriptor returns the underlying terminal file descriptor for real
// interactive sessions. PiG wraps stdout in a synchronized io.Writer before
// passing env.Out, so if env.Out is not an in-memory *bytes.Buffer (unit tests),
// we check env.Out.(*os.File) first and then fall back to defaultStdoutFD().
func ttyFileDescriptor(out io.Writer) (uintptr, bool) {
	if _, isBuf := out.(*bytes.Buffer); isBuf {
		return 0, false
	}
	if f, ok := out.(*os.File); ok && f != nil {
		fd := f.Fd()
		if _, _, ok := queryTerminalSize(fd); ok {
			return fd, true
		}
	}
	fd := defaultStdoutFD()
	if _, _, ok := queryTerminalSize(fd); ok {
		return fd, true
	}
	return 0, false
}

type treeNode struct {
	id   string
	node fe.Node
}

type session struct {
	mu                sync.Mutex
	env               fe.Env
	cols              int
	rows              int
	ttyFD             uintptr
	closed            bool
	suspended         bool
	watchSizes        bool
	stopResize        func()
	animStop          chan struct{}
	now               func() time.Time
	state             atelierState
	seenAtelierState  bool
	otherStatuses     []string
	autoCollapsed     bool
	scrollOffset      int
	maxScroll         int
	prevTranscriptLen int
	detailsExpanded   bool
	resizing          bool
	resizeStartWidth  int
	draggingDivider   bool
	sidebarOverride   int
	lastFooter        *fe.Footer
	lastEditor        *fe.Editor
	mainNodes         []treeNode
	dockNodes         []treeNode
	overlays          []treeNode
	overlayCache      map[string]fe.Overlay
	prevLines         []string
}

func (s *session) runAnimationLoop(stop <-chan struct{}) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				return
			}
			if s.suspended || s.env.Out == nil || !s.shouldAnimateLocked() {
				s.mu.Unlock()
				continue
			}
			_ = s.paintLocked()
			s.mu.Unlock()
		}
	}
}

func (s *session) shouldAnimateLocked() bool {
	if !s.state.Enabled {
		return false
	}
	if s.state.Activity == "working" {
		return true
	}
	if s.state.RunActivity.SettledAtMs > 0 {
		nowMs := s.now().UnixMilli()
		elapsed := nowMs - s.state.RunActivity.SettledAtMs
		if elapsed >= 0 && elapsed < completionGlowMs+workingAnimIntervalMs {
			return true
		}
	}
	return false
}

func (s *session) StructuredTranscript() fe.StructuredTranscriptOptions {
	return fe.StructuredTranscriptOptions{
		Toasts:         true,
		AssistantTurns: true,
		FormCards:      false,
	}
}

func (s *session) Screen() (fe.Screen, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.suspended {
		return fe.Screen{}, false
	}
	return fe.Screen{
		Columns:   s.cols,
		Rows:      s.rows,
		ShowsDock: true,
	}, true
}

func (s *session) InputReady() {}

func (s *session) refreshTerminalSizeLocked() bool {
	if !s.watchSizes {
		return false
	}
	if c, r, ok := queryTerminalSize(s.ttyFD); ok && (c != s.cols || r != s.rows) {
		s.cols = c
		s.rows = r
		s.prevLines = nil
		return true
	}
	return false
}

func (s *session) Columns() (main, dock int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshTerminalSizeLocked()
	sideW, _ := s.effectiveSidebarWidthLocked(s.cols)
	mainW := s.cols - sideW
	if mainW < 20 {
		mainW = s.cols
	}
	return mainW, mainW
}

func (s *session) HandleInput(data string) bool {
	s.mu.Lock()
	hasOverlay := s.hasKeyCapturingOverlayLocked()
	hasDockModal := s.hasDockModalLocked()
	sendable := s.editorSendableLocked()
	resizing := s.resizing
	dragging := s.draggingDivider
	cfg := s.state.Config
	s.mu.Unlock()

	// When an interactive overlay or Selector/Settings modal is open, let the host
	// route all keys directly to it without intercepting scroll/shortcuts.
	if hasOverlay || hasDockModal {
		return false
	}

	// Active keyboard/mouse resize mode intercepts resize keys, mouse drag, Enter, and Esc.
	if resizing || dragging {
		if handled := s.handleResizeInput(data); handled {
			return true
		}
	}

	// Configured open shortcut + default F6 (ESC [ 1 7 ~) opens Pi Atelier control center.
	if data == "\x1b[17~" || (cfg.Shortcut != "" && matchesShortcut(data, cfg.Shortcut)) {
		if sendable && s.env.Send != nil {
			s.env.Send("/atelier")
			return true
		}
		return false
	}

	// Configured toggle shortcut toggles sidebar visibility.
	if cfg.ToggleShortcut != "" && matchesShortcut(data, cfg.ToggleShortcut) {
		if sendable && s.env.Send != nil {
			s.env.Send("/atelier sidebar toggle")
			return true
		}
		return false
	}

	// Configured resize shortcut (default Ctrl+Shift+R) enters keyboard resize mode.
	resizeKey := cfg.ResizeShortcut
	if resizeKey == "" {
		resizeKey = "ctrl+shift+r"
	}
	if matchesShortcut(data, resizeKey) {
		s.mu.Lock()
		entered := s.beginResizeLocked()
		if entered {
			s.prevLines = nil
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		return entered
	}

	// Ctrl+E toggles expanded tool outputs / diffs / thoughts in transcript.
	if matchesShortcut(data, "ctrl+e") {
		s.mu.Lock()
		s.detailsExpanded = !s.detailsExpanded
		s.prevLines = nil
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}

	// SGR mouse events: divider drag-to-resize, clicking \A on status rail, and wheel scroll.
	if ev, ok := parseSgrMouseEvent(data); ok {
		if ev.wheelDelta != 0 {
			s.mu.Lock()
			next := s.scrollOffset + ev.wheelDelta
			if next < 0 {
				next = 0
			}
			if next > s.maxScroll {
				next = s.maxScroll
			}
			if next != s.scrollOffset {
				s.scrollOffset = next
				_ = s.paintLocked()
			}
			s.mu.Unlock()
			return true
		}
		if ev.button == 0 {
			s.mu.Lock()
			cols, rows := s.cols, s.rows
			sideW, _ := s.effectiveSidebarWidthLocked(cols)
			dividerX := cols - sideW + 1
			if !ev.release && !ev.motion {
				if s.state.Enabled && s.state.Config.ShowFooter && ev.y == rows && ev.x >= cols-4 && sendable && s.env.Send != nil {
					s.mu.Unlock()
					s.env.Send("/atelier")
					return true
				}
				if sideW > 0 && ev.y < rows && absInt(ev.x-dividerX) <= 1 {
					s.resizeStartWidth = s.currentSidebarWidthLocked(sideW)
					s.resizing = true
					s.draggingDivider = true
					s.sidebarOverride = sideW
					s.prevLines = nil
					_ = s.paintLocked()
					s.mu.Unlock()
					return true
				}
			}
			s.mu.Unlock()
		}
		return true
	}

	// Transcript scrolling: PgUp / PgDn / Shift+Up / Shift+Down / X10 mouse wheel.
	delta := 0
	switch data {
	case "\x1b[5~", "\x1b[1;2A": // PgUp, Shift+Up
		s.mu.Lock()
		delta = max(3, s.rows/2)
		s.mu.Unlock()
	case "\x1b[6~", "\x1b[1;2B": // PgDn, Shift+Down
		s.mu.Lock()
		delta = -max(3, s.rows/2)
		s.mu.Unlock()
	default:
		if wheelDelta, ok := parseMouseWheelDelta(data); ok {
			delta = wheelDelta
		}
	}
	if delta != 0 {
		s.mu.Lock()
		next := s.scrollOffset + delta
		if next < 0 {
			next = 0
		}
		if next > s.maxScroll {
			next = s.maxScroll
		}
		if next != s.scrollOffset {
			s.scrollOffset = next
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		return true
	}
	return false
}

func (s *session) currentSidebarWidthLocked(fallback int) int {
	if s.sidebarOverride >= minSidebarCols {
		return s.sidebarOverride
	}
	if s.state.Config.SidebarWidth >= minSidebarCols {
		return s.state.Config.SidebarWidth
	}
	if fallback >= minSidebarCols {
		return fallback
	}
	return defaultSidebarCols
}

func (s *session) clampResizeWidthLocked(w int) int {
	if w < minSidebarCols {
		w = minSidebarCols
	}
	limit := maxSidebarCols
	if avail := s.cols - minMainCols; avail < limit {
		limit = avail
	}
	if limit < minSidebarCols {
		limit = minSidebarCols
	}
	if w > limit {
		w = limit
	}
	return w
}

func (s *session) beginResizeLocked() bool {
	if s.state.SidebarMode == "auto" {
		return false
	}
	if s.resizing {
		return true
	}
	if !s.state.Enabled || !s.state.SidebarVisible {
		return false
	}
	sideW, _ := s.effectiveSidebarWidthLocked(s.cols)
	if sideW <= 0 {
		return false
	}
	s.resizeStartWidth = s.currentSidebarWidthLocked(sideW)
	s.sidebarOverride = sideW
	s.resizing = true
	s.draggingDivider = false
	return true
}

func (s *session) cancelResizeLocked() {
	if !s.resizing && !s.draggingDivider {
		return
	}
	if s.resizeStartWidth >= minSidebarCols {
		if s.resizeStartWidth == s.state.Config.SidebarWidth {
			s.sidebarOverride = 0
		} else {
			s.sidebarOverride = s.resizeStartWidth
		}
	} else {
		s.sidebarOverride = 0
	}
	s.resizing = false
	s.draggingDivider = false
	s.resizeStartWidth = 0
}

func (s *session) handleResizeInput(data string) bool {
	if ev, ok := parseSgrMouseEvent(data); ok {
		s.mu.Lock()
		if ev.release {
			wasDragging := s.draggingDivider
			finalW := s.sidebarOverride
			startW := s.resizeStartWidth
			sendable := s.editorSendableLocked()
			s.draggingDivider = false
			if wasDragging {
				s.resizing = false
				s.resizeStartWidth = 0
				s.prevLines = nil
				_ = s.paintLocked()
			}
			s.mu.Unlock()
			if wasDragging && finalW >= minSidebarCols && finalW != startW && sendable && s.env.Send != nil {
				s.env.Send(fmt.Sprintf("/atelier sidebar width %d", finalW))
			}
			return true
		}
		if !ev.motion && ev.button == 0 && ev.wheelDelta == 0 {
			sideW, _ := s.effectiveSidebarWidthLocked(s.cols)
			dividerX := s.cols - sideW + 1
			if sideW > 0 && absInt(ev.x-dividerX) <= 1 {
				s.draggingDivider = true
			}
		} else if ev.motion && s.draggingDivider {
			newW := s.clampResizeWidthLocked(s.cols - ev.x + 1)
			if newW != s.sidebarOverride {
				s.sidebarOverride = newW
				s.prevLines = nil
				_ = s.paintLocked()
			}
		}
		s.mu.Unlock()
		return true
	}

	// Keyboard steps while in resize mode: sidebar grows to the left.
	step := 0
	switch data {
	case "\x1b[D", "\x1bOD": // Left
		step = 1
	case "\x1b[C", "\x1bOC": // Right
		step = -1
	case "\x1b[1;2D": // Shift+Left
		step = 4
	case "\x1b[1;2C": // Shift+Right
		step = -4
	case "\r", "\n", "\x1b[13u": // Enter -> commit
		s.mu.Lock()
		finalW := s.sidebarOverride
		s.resizing = false
		s.draggingDivider = false
		s.resizeStartWidth = 0
		s.prevLines = nil
		_ = s.paintLocked()
		s.mu.Unlock()
		if finalW >= minSidebarCols && s.env.Send != nil {
			s.env.Send(fmt.Sprintf("/atelier sidebar width %d", finalW))
		}
		return true
	case "\x1b", "\x1b[27u": // Esc -> cancel and restore resizeStartWidth
		s.mu.Lock()
		s.cancelResizeLocked()
		s.prevLines = nil
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}
	if step != 0 {
		s.mu.Lock()
		curW, _ := s.effectiveSidebarWidthLocked(s.cols)
		if curW <= 0 {
			curW = s.currentSidebarWidthLocked(defaultSidebarCols)
		}
		newW := s.clampResizeWidthLocked(curW + step)
		if newW != s.sidebarOverride {
			s.sidebarOverride = newW
			s.prevLines = nil
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		return true
	}
	return false
}

// matchesShortcut matches common terminal escape sequences (legacy xterm, SS3,
// CSI-u / Kitty keyboard protocol, and control bytes) against a normalized
// shortcut spec like "f6", "ctrl+shift+r", "ctrl+b", "alt+s".
func matchesShortcut(data, spec string) bool {
	spec = strings.ToLower(strings.TrimSpace(spec))
	if spec == "" || data == "" {
		return false
	}
	parts := strings.Split(spec, "+")
	var ctrl, alt, shift bool
	key := ""
	for _, p := range parts {
		p = strings.TrimSpace(p)
		switch p {
		case "ctrl", "control":
			ctrl = true
		case "alt", "meta", "opt", "option":
			alt = true
		case "shift":
			shift = true
		default:
			key = p
		}
	}
	if key == "" {
		return false
	}

	// Function keys F1..F12 (unmodified).
	if !ctrl && !alt && !shift {
		switch key {
		case "f1":
			return data == "\x1bOP" || data == "\x1b[11~"
		case "f2":
			return data == "\x1bOQ" || data == "\x1b[12~"
		case "f3":
			return data == "\x1bOR" || data == "\x1b[13~"
		case "f4":
			return data == "\x1bOS" || data == "\x1b[14~"
		case "f5":
			return data == "\x1b[15~"
		case "f6":
			return data == "\x1b[17~"
		case "f7":
			return data == "\x1b[18~"
		case "f8":
			return data == "\x1b[19~"
		case "f9":
			return data == "\x1b[20~"
		case "f10":
			return data == "\x1b[21~"
		case "f11":
			return data == "\x1b[23~"
		case "f12":
			return data == "\x1b[24~"
		}
	}

	// Single ASCII letter keys with modifiers.
	if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
		ch := key[0]
		upper := ch - 'a' + 'A'
		// CSI-u modifier bitmask: 1 + (shift:1) + (alt:2) + (ctrl:4).
		mod := 1
		if shift {
			mod += 1
		}
		if alt {
			mod += 2
		}
		if ctrl {
			mod += 4
		}
		if mod > 1 {
			// Standard CSI-u forms: ESC [ <lower>;<mod>u, ESC [ <upper>;<mod>u,
			// Kitty shifted/base-layout/event-type forms, and xterm modifyOtherKeys:
			// ESC [ 27;<mod>;<codepoint>~
			if data == fmt.Sprintf("\x1b[%d;%du", ch, mod) ||
				data == fmt.Sprintf("\x1b[%d;%du", upper, mod) ||
				data == fmt.Sprintf("\x1b[27;%d;%d~", mod, ch) ||
				data == fmt.Sprintf("\x1b[27;%d;%d~", mod, upper) {
				return true
			}
			if shift && (data == fmt.Sprintf("\x1b[%d:%d;%du", ch, upper, mod) ||
				data == fmt.Sprintf("\x1b[%d;%d;%du", upper, mod, ch) ||
				data == fmt.Sprintf("\x1b[%d;%d;%du", ch, mod, upper)) {
				return true
			}
			if matchesKittyLetterCSIu(data, ch, upper, mod) {
				return true
			}
		}
		// Legacy Ctrl+<letter> (without Shift/Alt): 0x01..0x1A.
		if ctrl && !alt && !shift {
			if len(data) == 1 && data[0] == ch-'a'+1 {
				return true
			}
		}
		// Legacy Alt+<letter>: ESC + letter.
		if alt && !ctrl {
			if !shift && len(data) == 2 && data[0] == 0x1b && data[1] == ch {
				return true
			}
			if shift && len(data) == 2 && data[0] == 0x1b && data[1] == upper {
				return true
			}
		}
	}
	return false
}

// matchesKittyLetterCSIu matches Kitty CSI-u sequences with optional shifted/base
// codepoints and event-type sub-parameters (e.g. \x1b[114:82;6:1u, \x1b[82::114;6u,
// or modifier bits with CapsLock/NumLock 64/128 masked out).
func matchesKittyLetterCSIu(data string, lower, upper byte, wantMod int) bool {
	if !strings.HasPrefix(data, "\x1b[") || !strings.HasSuffix(data, "u") {
		return false
	}
	body := data[2 : len(data)-1]
	parts := strings.Split(body, ";")
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	// Parse modifier (strip optional :eventType, ignore release :3, mask CapsLock/NumLock).
	modParts := strings.Split(parts[1], ":")
	if len(modParts) >= 2 && modParts[1] == "3" {
		return false
	}
	modVal, err := strconv.Atoi(modParts[0])
	if err != nil || modVal < 1 {
		return false
	}
	effectiveMod := ((modVal - 1) &^ (64 | 128)) + 1
	if effectiveMod != wantMod {
		return false
	}
	// Check codepoint field (may be codepoint[:shifted[:base]]).
	for _, cpStr := range strings.Split(parts[0], ":") {
		if cpStr == "" {
			continue
		}
		cp, err := strconv.Atoi(cpStr)
		if err == nil && (cp == int(lower) || cp == int(upper)) {
			return true
		}
	}
	return false
}

type sgrMouseEvent struct {
	button     int
	x, y       int
	motion     bool
	release    bool
	wheelDelta int
}

func parseSgrMouseEvent(data string) (sgrMouseEvent, bool) {
	if !strings.HasPrefix(data, "\x1b[<") || len(data) < 7 {
		return sgrMouseEvent{}, false
	}
	last := data[len(data)-1]
	if last != 'M' && last != 'm' {
		return sgrMouseEvent{}, false
	}
	parts := strings.Split(data[3:len(data)-1], ";")
	if len(parts) != 3 {
		return sgrMouseEvent{}, false
	}
	cb, err1 := strconv.Atoi(parts[0])
	x, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || x < 1 || y < 1 {
		return sgrMouseEvent{}, false
	}
	ev := sgrMouseEvent{
		button:  cb & 3,
		x:       x,
		y:       y,
		motion:  (cb & 32) != 0,
		release: last == 'm',
	}
	if (cb & 64) != 0 {
		if (cb & 3) == 0 {
			ev.wheelDelta = 3
		} else if (cb & 3) == 1 {
			ev.wheelDelta = -3
		}
	}
	return ev, true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (s *session) effectiveSidebarWidthLocked(totalCols int) (int, bool) {
	st := s.state
	if s.sidebarOverride >= minSidebarCols {
		st.Config.SidebarWidth = s.sidebarOverride
	}
	return effectiveSidebarWidth(totalCols, st, s.autoCollapsed)
}

func parseMouseWheelDelta(data string) (int, bool) {
	// SGR mouse: ESC [ < btn ; col ; row M
	if strings.HasPrefix(data, "\x1b[<") && (strings.HasSuffix(data, "M") || strings.HasSuffix(data, "m")) {
		inner := data[3 : len(data)-1]
		parts := strings.Split(inner, ";")
		if len(parts) == 3 {
			btn, err := strconv.Atoi(parts[0])
			if err == nil {
				if btn == 64 {
					return 3, true
				}
				if btn == 65 {
					return -3, true
				}
			}
		}
	}
	// X10 mouse: ESC [ M btn col row
	if len(data) == 6 && strings.HasPrefix(data, "\x1b[M") {
		btn := int(data[3]) - 32
		if btn == 64 {
			return 3, true
		}
		if btn == 65 {
			return -3, true
		}
	}
	return 0, false
}

func (s *session) hasDockModalLocked() bool {
	for _, n := range s.dockNodes {
		switch n.node.(type) {
		case fe.Selector, fe.Settings:
			return true
		}
	}
	return false
}

func (s *session) hasCapturingOverlayLocked() bool {
	for _, item := range s.overlays {
		if ov, ok := item.node.(fe.Overlay); ok && !ov.NonCapturing && !ov.Fullscreen {
			return true
		}
	}
	return false
}

func (s *session) hasKeyCapturingOverlayLocked() bool {
	for _, item := range s.overlays {
		if ov, ok := item.node.(fe.Overlay); ok && !ov.NonCapturing {
			return true
		}
	}
	return false
}

func (s *session) editorSendableLocked() bool {
	if s.hasKeyCapturingOverlayLocked() {
		return false
	}
	for _, n := range s.dockNodes {
		if ed, ok := n.node.(fe.Editor); ok {
			return ed.Sendable
		}
	}
	return false
}

func (s *session) Suspend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.suspended {
		return
	}
	s.suspended = true
	s.leaveAltScreenLocked()
}

func (s *session) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.suspended {
		return
	}
	s.suspended = false
	s.prevLines = nil
	s.enterAltScreenLocked()
	_ = s.paintLocked()
}

func (s *session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.animStop != nil {
		close(s.animStop)
		s.animStop = nil
	}
	if s.stopResize != nil {
		s.stopResize()
		s.stopResize = nil
	}
	if !s.suspended {
		s.leaveAltScreenLocked()
	}
	return nil
}

func (s *session) Apply(frame fe.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.refreshTerminalSizeLocked()
	for _, op := range frame.Ops {
		if op.Region == fe.RegionMain && op.Kind == fe.Insert && op.Index >= len(s.mainNodes) {
			if md, ok := op.Node.(fe.MarkdownText); ok && md.Role == fe.RoleUser {
				s.scrollOffset = 0
			}
		}
		s.applyOpLocked(op)
	}
	if footer := s.findFooterLocked(); footer != nil {
		s.lastFooter = footer
		prevW := s.state.Config.SidebarWidth
		prevMode := s.state.SidebarMode
		prevVisible := s.state.SidebarVisible
		var found bool
		s.state, s.otherStatuses, found = extractAtelierState(footer.ExtensionStatuses, s.state)
		if found {
			s.seenAtelierState = true
		} else if s.seenAtelierState {
			s.state.Enabled = false
			s.state.SidebarVisible = false
			s.state.Activity = "ready"
			s.state.RunActivity = runActivitySnap{}
			s.state.Prefill = nil
		}
		if s.state.SidebarMode != prevMode || s.state.SidebarVisible != prevVisible {
			s.autoCollapsed = false
			if s.resizing || s.draggingDivider {
				s.cancelResizeLocked()
			}
		}
		if !s.draggingDivider && !s.resizing && s.state.Config.SidebarWidth != prevW {
			s.sidebarOverride = 0
		}
	}
	if s.suspended {
		return nil
	}
	return s.paintLocked()
}

func (s *session) regionSlicePtr(region fe.Region) *[]treeNode {
	switch region {
	case fe.RegionMain:
		return &s.mainNodes
	case fe.RegionDock:
		return &s.dockNodes
	case fe.RegionOverlay:
		return &s.overlays
	default:
		return nil
	}
}

func (s *session) applyOpLocked(op fe.Op) {
	list := s.regionSlicePtr(op.Region)
	if list == nil {
		return
	}
	nodes := *list
	if op.Region == fe.RegionOverlay {
		switch op.Kind {
		case fe.Insert, fe.Update:
			if ov, ok := op.Node.(fe.Overlay); ok {
				if len(ov.Lines) > 0 {
					s.overlayCache[op.ID] = ov
				} else if cached, has := s.overlayCache[op.ID]; has {
					// During SIGWINCH before the remote overlay pushes resized lines,
					// PiG's customOverlay.Render returns nil because c.width != width.
					// Retain the last non-empty overlay lines so the overlay never
					// vanishes on resize until the updated frame arrives.
					ov.Lines = cached.Lines
					op.Node = ov
				}
			}
		case fe.Remove:
			delete(s.overlayCache, op.ID)
		}
	}
	switch op.Kind {
	case fe.Insert:
		idx := op.Index
		if idx < 0 {
			idx = 0
		}
		if idx > len(nodes) {
			idx = len(nodes)
		}
		nodes = append(nodes, treeNode{})
		copy(nodes[idx+1:], nodes[idx:])
		nodes[idx] = treeNode{id: op.ID, node: op.Node}
	case fe.Update:
		updated := false
		for i := range nodes {
			if nodes[i].id == op.ID {
				nodes[i].node = op.Node
				updated = true
				break
			}
		}
		if !updated {
			nodes = append(nodes, treeNode{id: op.ID, node: op.Node})
		}
	case fe.Remove:
		for i := range nodes {
			if nodes[i].id == op.ID {
				nodes = append(nodes[:i], nodes[i+1:]...)
				break
			}
		}
	}
	*list = nodes
}

func (s *session) findFooterLocked() *fe.Footer {
	for i := len(s.dockNodes) - 1; i >= 0; i-- {
		if f, ok := s.dockNodes[i].node.(fe.Footer); ok {
			cp := f
			return &cp
		}
	}
	return nil
}

func (s *session) hasWorkingLocked() (fe.Working, bool) {
	for _, n := range s.dockNodes {
		if w, ok := n.node.(fe.Working); ok {
			return w, true
		}
	}
	return fe.Working{}, false
}

func (s *session) enterAltScreenLocked() {
	if s.env.Out != nil {
		seq := "\x1b[?1049h\x1b[?7l"
		if !noMouseEnabled() {
			seq += "\x1b[?1002h\x1b[?1006h"
		}
		seq += "\x1b[?25l\x1b[2J\x1b[H"
		_, _ = io.WriteString(s.env.Out, seq)
	}
}

func (s *session) leaveAltScreenLocked() {
	if s.env.Out != nil {
		seq := ""
		if !noMouseEnabled() {
			seq += "\x1b[?1006l\x1b[?1002l"
		}
		seq += "\x1b[?7h\x1b[?25h\x1b[?1049l"
		_, _ = io.WriteString(s.env.Out, seq)
	}
}

// RenderScreen builds the full cols x rows screen buffer. Exported for testing.
func (s *session) RenderScreen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renderScreenLocked()
}

func (s *session) renderScreenLocked() []string {
	cols := s.cols
	rows := s.rows
	if cols < 20 {
		cols = 20
	}
	if rows < 6 {
		rows = 6
	}

	footer := s.findFooterLocked()
	if footer == nil {
		footer = s.lastFooter
	}
	workingNode, isWorking := s.hasWorkingLocked()
	sideW, nextAuto := s.effectiveSidebarWidthLocked(cols)
	if sideW == 0 && (s.resizing || s.draggingDivider) {
		s.cancelResizeLocked()
		sideW, nextAuto = s.effectiveSidebarWidthLocked(cols)
	}
	s.autoCollapsed = nextAuto
	mainW := cols - sideW

	// Bottom status rail takes 1 row when Atelier footer is enabled.
	footerRows := 0
	if s.state.Enabled && s.state.Config.ShowFooter {
		footerRows = 1
	}

	// Dock lines (editor / selector / settings / working indicator).
	maxDock := rows / 2
	if maxDock < 4 {
		maxDock = 4
	}
	dockLines := s.renderDockLocked(mainW, maxDock, footer, workingNode, isWorking)
	if len(dockLines) > maxDock {
		dockLines = dockLines[len(dockLines)-maxDock:]
	}
	bodyRows := rows - footerRows
	transcriptBudget := bodyRows - len(dockLines)
	if transcriptBudget < 1 {
		transcriptBudget = 1
	}

	allTranscript := s.renderMainLocked(mainW)
	if s.scrollOffset > 0 && len(allTranscript) > s.prevTranscriptLen {
		s.scrollOffset += len(allTranscript) - s.prevTranscriptLen
	}
	s.prevTranscriptLen = len(allTranscript)

	if len(allTranscript) > transcriptBudget && transcriptBudget >= 2 {
		s.maxScroll = len(allTranscript) - (transcriptBudget - 1)
	} else {
		s.maxScroll = len(allTranscript) - transcriptBudget
	}
	if s.maxScroll < 0 {
		s.maxScroll = 0
	}
	if s.scrollOffset > s.maxScroll {
		s.scrollOffset = s.maxScroll
	}
	if s.scrollOffset < 0 {
		s.scrollOffset = 0
	}

	showJump := s.scrollOffset > 0 && transcriptBudget >= 2
	viewBudget := transcriptBudget
	if showJump {
		viewBudget = transcriptBudget - 1
	}

	var visibleTranscript []string
	if len(allTranscript) > viewBudget {
		end := len(allTranscript) - s.scrollOffset
		if end > len(allTranscript) {
			end = len(allTranscript)
		}
		start := end - viewBudget
		if start < 0 {
			start = 0
			end = min(len(allTranscript), viewBudget)
		}
		visibleTranscript = allTranscript[start:end]
	} else {
		visibleTranscript = allTranscript
	}

	for len(visibleTranscript) < viewBudget {
		visibleTranscript = append(visibleTranscript, "")
	}
	if showJump {
		jumpLabel := paint(roleReady, "Jump to latest ↓")
		visibleTranscript = append(visibleTranscript, splitRowANSI("", jumpLabel, mainW))
	}

	leftPane := make([]string, 0, bodyRows)
	leftPane = append(leftPane, visibleTranscript...)
	leftPane = append(leftPane, dockLines...)
	for len(leftPane) < bodyRows {
		leftPane = append(leftPane, "")
	}
	if len(leftPane) > bodyRows {
		leftPane = leftPane[:bodyRows]
	}

	var sideLines []string
	if sideW > 0 {
		sideLines = renderSidebar(sideW, bodyRows, s.state, footer, s.otherStatuses, s.resizing || s.draggingDivider, s.now())
	}

	screen := make([]string, rows)
	for r := range bodyRows {
		left := padRightANSI(leftPane[r], mainW)
		if sideW > 0 && r < len(sideLines) {
			screen[r] = left + sideLines[r]
		} else {
			screen[r] = left
		}
	}
	if footerRows == 1 {
		screen[rows-1] = renderStatusRail(cols, s.state, footer, s.otherStatuses, s.now())
	}
	// Paint overlays on top (preserving host/custom-component SGR styling).
	if len(s.overlays) > 0 {
		s.compositeOverlayLocked(screen, cols, rows)
	}
	// Clip emitted screen to actual terminal dimensions when terminal is tiny.
	if s.rows > 0 && len(screen) > s.rows {
		screen = screen[:s.rows]
	}
	if s.cols > 0 && s.cols < cols {
		for i := range screen {
			screen[i] = truncateANSI(screen[i], s.cols)
		}
	}
	return screen
}

func (s *session) renderMainLocked(width int) []string {
	var lines []string
	for i := 0; i < len(s.mainNodes); i++ {
		item := s.mainNodes[i]
		switch n := item.node.(type) {
		case fe.Lines:
			for _, l := range n.Lines {
				lines = append(lines, wrapANSI(SanitizeHostSGR(l), width)...)
			}
		case fe.MarkdownText:
			if n.Role == fe.RoleUser {
				rawLines := strings.Split(strings.ReplaceAll(n.Text, "\r\n", "\n"), "\n")
				first := true
				for _, rl := range rawLines {
					clean := SanitizeTerminalText(rl)
					for _, wl := range wrapPlain(clean, max(4, width-3)) {
						if first {
							lines = append(lines, " "+paintBold(roleAccent, "❯ ")+paint(rolePrimary, wl))
							first = false
						} else {
							lines = append(lines, "   "+paint(rolePrimary, wl))
						}
					}
				}
				lines = append(lines, "")
			} else if strings.TrimSpace(n.Text) != "" {
				lines = append(lines, renderMarkdownBody(n.Text, width)...)
				lines = append(lines, "")
			}
		case fe.Thinking:
			if n.Hidden && !s.detailsExpanded {
				lines = append(lines, paint(roleDim, "▸ Thought (Ctrl+E to expand)"))
			} else {
				lines = append(lines, paint(roleDim, "▾ Thought"))
				for _, l := range strings.Split(strings.ReplaceAll(n.Text, "\r\n", "\n"), "\n") {
					for _, wl := range wrapPlain(SanitizeTerminalText(l), max(4, width-2)) {
						lines = append(lines, "  "+paint(roleDim, wl))
					}
				}
			}
		case fe.AssistantTurn:
			for _, part := range n.Parts {
				if part.Thinking != nil {
					if part.Thinking.Hidden && !s.detailsExpanded {
						lines = append(lines, paint(roleDim, "▸ Thought (Ctrl+E to expand)"))
					} else {
						lines = append(lines, paint(roleDim, "▾ Thought"))
						for _, l := range strings.Split(strings.ReplaceAll(part.Thinking.Text, "\r\n", "\n"), "\n") {
							for _, wl := range wrapPlain(SanitizeTerminalText(l), max(4, width-2)) {
								lines = append(lines, "  "+paint(roleDim, wl))
							}
						}
					}
				}
				if part.Markdown != nil && strings.TrimSpace(part.Markdown.Text) != "" {
					lines = append(lines, renderMarkdownBody(part.Markdown.Text, width)...)
				}
			}
			for _, errLine := range n.TerminalError {
				for _, wl := range wrapPlain(SanitizeTerminalText(errLine), max(4, width)) {
					lines = append(lines, paint(roleError, wl))
				}
			}
			lines = append(lines, "")
		case fe.ToolCard:
			// Group consecutive completed tool cards when collapsed.
			if !s.detailsExpanded && !n.Expanded && n.Status == fe.ToolDone && n.Diff == nil {
				j := i + 1
				for j < len(s.mainNodes) {
					nextCard, ok := s.mainNodes[j].node.(fe.ToolCard)
					if !ok || nextCard.Expanded || nextCard.Status != fe.ToolDone || nextCard.Diff != nil {
						break
					}
					j++
				}
				if j-i >= 2 {
					lines = append(lines, paint(roleSuccess, "▸ ")+paint(roleMuted, fmt.Sprintf("%d tool calls completed (Ctrl+E to expand)", j-i)))
					i = j - 1
					continue
				}
			}
			lines = append(lines, s.renderToolCardLocked(n, width)...)
		case fe.Toast:
			r := roleMuted
			switch n.Level {
			case fe.ToastWarning:
				r = roleWarning
			case fe.ToastError:
				r = roleError
			}
			for _, rl := range strings.Split(strings.ReplaceAll(n.Text, "\r\n", "\n"), "\n") {
				for _, wl := range wrapPlain(SanitizeTerminalText(rl), max(4, width)) {
					lines = append(lines, paint(r, wl))
				}
			}
		}
	}
	return lines
}

func (s *session) renderToolCardLocked(n fe.ToolCard, width int) []string {
	mark := paint(roleMuted, "•")
	switch n.Status {
	case fe.ToolRunning:
		mark = paint(roleWorking, "◐")
	case fe.ToolDone:
		mark = paint(roleSuccess, "✓")
	case fe.ToolError:
		mark = paint(roleError, "✗")
	case fe.ToolCancelled:
		mark = paint(roleWarning, "×")
	}
	hdr := SanitizeTerminalText(n.Header)
	if hdr == "" {
		hdr = SanitizeTerminalText(n.Name)
	}
	out := []string{mark + " " + paintBold(rolePrimary, truncatePlain(hdr, max(4, width-3)))}
	expanded := n.Expanded || s.detailsExpanded
	if n.Diff != nil && strings.TrimSpace(n.Diff.Text) != "" {
		out = append(out, renderToolDiff(n.Diff, width, expanded)...)
		return out
	}
	if n.Output != "" && expanded {
		rawLines := strings.Split(strings.TrimRight(strings.ReplaceAll(n.Output, "\r\n", "\n"), "\n"), "\n")
		limit := min(len(rawLines), 12)
		if s.detailsExpanded {
			limit = min(len(rawLines), 24)
		}
		for _, l := range rawLines[:limit] {
			for _, wl := range wrapPlain(SanitizeTerminalText(l), max(4, width-4)) {
				out = append(out, "  "+paint(roleDim, "│ ")+paint(roleMuted, wl))
			}
		}
		if len(rawLines) > limit {
			out = append(out, "  "+paint(roleDim, fmt.Sprintf("… (%d more lines)", len(rawLines)-limit)))
		}
	}
	return out
}

func (s *session) renderEditorBoxLocked(n fe.Editor, width, editorMaxRows int, thinkingLevel string, hasWorking bool, headerFn func(int) string) []string {
	borderRole := composerBorderRole(thinkingLevel, hasWorking || s.state.Activity == "working")
	innerW := max(4, width-editorFrameChrome)
	var body []string
	aboveCount, belowCount := 0, 0
	if n.Text == "" {
		ph := SanitizeTerminalText(n.Placeholder)
		if ph == "" {
			ph = "Ask anything... (/atelier or F6)"
		}
		body = []string{paint(roleAccent, "❯ ") + paintFgBg(cursorFg, cursorBg, " ") + paint(roleDim, truncatePlain(ph, max(4, innerW-3)))}
	} else {
		edLines, above, below := renderEditorWithCursor(n.Text, n.Cursor, max(4, innerW-2), editorMaxRows)
		aboveCount, belowCount = above, below
		body = make([]string, 0, len(edLines))
		for i, l := range edLines {
			lead := "  "
			if i == 0 {
				lead = paint(roleAccent, "❯ ")
			}
			body = append(body, lead+l)
		}
	}
	return renderComposerBox(body, width, borderRole, headerFn, aboveCount, belowCount)
}

func (s *session) renderDockLocked(width, maxDock int, footer *fe.Footer, working fe.Working, hasWorking bool) []string {
	var lines []string
	if hasWorking {
		msg := SanitizeTerminalText(working.Message)
		if msg == "" {
			msg = "Working"
		}
		lines = append(lines, " "+paint(roleWorking, "◆ "+truncatePlain(msg, max(4, width-3))))
	}
	thinkingLevel := ""
	if footer != nil {
		thinkingLevel = footer.ThinkingLevel
	}
	var headerFn func(int) string
	if s.state.Enabled && s.state.Config.ShowFooter {
		headerFn = func(availW int) string {
			return renderHeaderRail(availW, s.state, footer, s.otherStatuses, s.now())
		}
	}
	editorMaxRows := max(6, s.rows/3)
	hasEditor := false
	for _, item := range s.dockNodes {
		if ed, ok := item.node.(fe.Editor); ok {
			cp := ed
			s.lastEditor = &cp
			hasEditor = true
		}
	}
	captured := !hasEditor && s.hasCapturingOverlayLocked()
	for _, item := range s.dockNodes {
		switch n := item.node.(type) {
		case fe.Editor:
			lines = append(lines, s.renderEditorBoxLocked(n, width, editorMaxRows, thinkingLevel, hasWorking, headerFn)...)
		case fe.Selector:
			lines = append(lines, renderSelectorModal(n, width, maxDock)...)
		case fe.Settings:
			lines = append(lines, renderSettingsModal(n, width, maxDock)...)
		case fe.Lines:
			// Only skip raw dock lines when a capturing overlay replaced the editor
			// and we are rendering Atelier's cached composer underneath.
			if captured && s.lastEditor != nil && s.state.Enabled {
				continue
			}
			for _, l := range n.Lines {
				clean := SanitizeHostSGR(l)
				plain := SanitizeTerminalText(clean)
				if strings.Contains(plain, atelierStatePrefix) {
					continue
				}
				lines = append(lines, wrapANSI(clean, width)...)
			}
		}
	}
	if captured && s.lastEditor != nil && s.state.Enabled {
		lines = append(lines, s.renderEditorBoxLocked(*s.lastEditor, width, editorMaxRows, thinkingLevel, hasWorking, headerFn)...)
	}
	return lines
}

func windowRange(total, selIdx, visible int) (start, end int) {
	if total <= visible {
		return 0, total
	}
	if selIdx < 0 {
		selIdx = 0
	}
	if selIdx >= total {
		selIdx = total - 1
	}
	start = selIdx - visible/2
	if start < 0 {
		start = 0
	}
	if start+visible > total {
		start = total - visible
	}
	return start, start + visible
}

func renderSelectorModal(n fe.Selector, width, maxDock int) []string {
	innerW := max(4, width-2)
	var body []string

	if len(n.Tabs) > 0 {
		var tb strings.Builder
		for i, tab := range n.Tabs {
			if i > 0 {
				tb.WriteString(paintFgBg(paletteRGB[roleDim], modalBg, " │ "))
			}
			lbl := SanitizeTerminalText(tab.Label)
			if tab.ID == n.Tab {
				tb.WriteString(paintBold(roleAccent, "["+lbl+"]"))
			} else {
				tb.WriteString(paintFgBg(paletteRGB[roleMuted], modalBg, lbl))
			}
		}
		body = append(body, padRightBg(" "+tb.String(), modalBg, innerW))
	}
	if n.Description != "" {
		for _, rl := range strings.Split(strings.ReplaceAll(n.Description, "\r\n", "\n"), "\n") {
			for _, wl := range wrapPlain(SanitizeTerminalText(rl), max(4, innerW-2)) {
				body = append(body, padRightBg(" "+paintFgBg(paletteRGB[roleMuted], modalBg, wl), modalBg, innerW))
			}
		}
	}
	if n.Searchable || n.Query != "" {
		qText := SanitizeTerminalText(n.Query)
		var qRow string
		if qText == "" {
			qRow = " " + paintFgBg(paletteRGB[roleAccent], modalBg, "/ ") + paintFgBg(paletteRGB[roleDim], modalBg, "type to filter…")
		} else {
			qRow = " " + paintFgBg(paletteRGB[roleAccent], modalBg, "/ ") + paintFgBg(paletteRGB[rolePrimary], modalBg, truncatePlain(qText, max(4, innerW-4)))
		}
		body = append(body, padRightBg(qRow, modalBg, innerW))
	}
	if n.Loading {
		body = append(body, padRightBg(" "+paintFgBg(paletteRGB[roleWorking], modalBg, "◐ Loading…"), modalBg, innerW))
	}

	selIdx := 0
	for i, it := range n.Items {
		if it.ID == n.Selected {
			selIdx = i
			break
		}
	}
	visible := max(3, maxDock-4)
	start, end := windowRange(len(n.Items), selIdx, visible)
	if start > 0 {
		body = append(body, padRightBg("  "+paintFgBg(paletteRGB[roleDim], modalBg, fmt.Sprintf("↑ %d more", start)), modalBg, innerW))
	}
	for _, it := range n.Items[start:end] {
		prefix := "  "
		fg := paletteRGB[rolePrimary]
		bg := modalBg
		if it.ID == n.Selected {
			prefix = paintFgBg(paletteRGB[roleAccent], modalSelBg, "▸ ")
			fg = paletteRGB[roleAccent]
			bg = modalSelBg
		}
		indent := ""
		if it.Depth > 0 {
			depth := it.Depth
			if depth > 6 {
				depth = 6
			}
			indent = strings.Repeat("  ", depth)
		}
		check := ""
		if it.Checked {
			check = paintFgBg(paletteRGB[roleSuccess], bg, "✓ ")
		}
		left := prefix + paintFgBg(fg, bg, indent) + check + paintFgBg(fg, bg, SanitizeTerminalText(it.Label))
		if it.Detail != "" {
			detail := paintFgBg(paletteRGB[roleMuted], bg, " "+SanitizeTerminalText(it.Detail))
			left = splitRowANSI(left, detail+" ", innerW)
		}
		body = append(body, padRightBg(left, bg, innerW))
	}
	if end < len(n.Items) {
		body = append(body, padRightBg("  "+paintFgBg(paletteRGB[roleDim], modalBg, fmt.Sprintf("↓ %d more", len(n.Items)-end)), modalBg, innerW))
	}
	if n.Status != "" {
		body = append(body, padRightBg(" "+paintFgBg(paletteRGB[roleMuted], modalBg, truncatePlain(SanitizeTerminalText(n.Status), max(4, innerW-2))), modalBg, innerW))
	}
	if n.Confirm != "" {
		body = append(body, padRightBg(" "+paintFgBg(paletteRGB[roleWarning], modalBg, "⚠ "+truncatePlain(SanitizeTerminalText(n.Confirm), max(4, innerW-4))), modalBg, innerW))
	}
	return renderFramedModal(n.Title, body, width)
}

func renderSettingsModal(n fe.Settings, width, maxDock int) []string {
	innerW := max(4, width-2)
	var body []string

	if n.Searchable || n.Query != "" {
		qText := SanitizeTerminalText(n.Query)
		var qRow string
		if qText == "" {
			qRow = " " + paintFgBg(paletteRGB[roleAccent], modalBg, "/ ") + paintFgBg(paletteRGB[roleDim], modalBg, "type to filter…")
		} else {
			qRow = " " + paintFgBg(paletteRGB[roleAccent], modalBg, "/ ") + paintFgBg(paletteRGB[rolePrimary], modalBg, truncatePlain(qText, max(4, innerW-4)))
		}
		body = append(body, padRightBg(qRow, modalBg, innerW))
	}

	selIdx := 0
	selDesc := ""
	for i, it := range n.Items {
		if it.ID == n.Selected {
			selIdx = i
			selDesc = it.Description
			break
		}
	}
	visible := max(3, maxDock-4)
	start, end := windowRange(len(n.Items), selIdx, visible)
	if start > 0 {
		body = append(body, padRightBg("  "+paintFgBg(paletteRGB[roleDim], modalBg, fmt.Sprintf("↑ %d more", start)), modalBg, innerW))
	}
	for _, it := range n.Items[start:end] {
		prefix := "  "
		bg := modalBg
		if it.ID == n.Selected {
			prefix = paintFgBg(paletteRGB[roleAccent], modalSelBg, "▸ ")
			bg = modalSelBg
		}
		val := SanitizeTerminalText(it.Value)
		if it.Submenu {
			if val != "" {
				val += " ›"
			} else {
				val = "›"
			}
		}
		row := splitRowANSI(
			prefix+paintFgBg(paletteRGB[rolePrimary], bg, SanitizeTerminalText(it.Label)),
			paintBold(roleAccent, val)+" ",
			innerW,
		)
		body = append(body, padRightBg(row, bg, innerW))
	}
	if end < len(n.Items) {
		body = append(body, padRightBg("  "+paintFgBg(paletteRGB[roleDim], modalBg, fmt.Sprintf("↓ %d more", len(n.Items)-end)), modalBg, innerW))
	}
	if selDesc != "" {
		body = append(body, padRightBg(" "+paintFgBg(paletteRGB[roleMuted], modalBg, truncatePlain(SanitizeTerminalText(selDesc), max(4, innerW-2))), modalBg, innerW))
	}
	return renderFramedModal("Settings", body, width)
}

func (s *session) compositeOverlayLocked(screen []string, cols, rows int) {
	for _, item := range s.overlays {
		ov, ok := item.node.(fe.Overlay)
		if !ok || len(ov.Lines) == 0 {
			continue
		}
		if ov.Fullscreen {
			for r := 0; r < rows && r < len(ov.Lines); r++ {
				screen[r] = padRightANSI(SanitizeHostSGR(ov.Lines[r]), cols)
			}
			continue
		}
		srcLines := ov.Lines
		if len(srcLines) > rows && rows >= 3 {
			// Preserve the top and bottom borders so framed overlays never lose
			// their ╭─ / ╰─ borders on short viewports (e.g. 60x18).
			clamped := make([]string, 0, rows)
			clamped = append(clamped, srcLines[:rows-1]...)
			clamped = append(clamped, srcLines[len(srcLines)-1])
			srcLines = clamped
		}
		ovH := len(srcLines)
		if ovH > rows {
			ovH = rows
		}
		maxW := 0
		cleanLines := make([]string, ovH)
		for i := range ovH {
			cleanLines[i] = SanitizeHostSGR(srcLines[i])
			if w := visibleWidth(cleanLines[i]); w > maxW {
				maxW = w
			}
		}
		if maxW > cols {
			maxW = cols
		}
		startRow := (rows - ovH) / 2
		startCol := (cols - maxW) / 2
		switch strings.ToLower(strings.TrimSpace(ov.Anchor)) {
		case "top", "top-center":
			startRow = 0
		case "bottom", "bottom-center":
			startRow = rows - ovH
		case "left", "left-center":
			startCol = 0
		case "right", "right-center":
			startCol = cols - maxW
		case "top-left":
			startRow = 0
			startCol = 0
		case "top-right":
			startRow = 0
			startCol = cols - maxW
		case "bottom-left":
			startRow = rows - ovH
			startCol = 0
		case "bottom-right":
			startRow = rows - ovH
			startCol = cols - maxW
		}
		if startRow < 0 {
			startRow = 0
		}
		if startCol < 0 {
			startCol = 0
		}
		for i := range ovH {
			r := startRow + i
			if r >= 0 && r < rows {
				ovLine := padRightANSI(truncateANSI(cleanLines[i], maxW), maxW)
				screen[r] = spliceOverlayANSI(screen[r], ovLine, startCol, maxW, cols)
			}
		}
	}
}

// spliceOverlayANSI places ovLine (of visible width ovW) at column startCol on top
// of bgLine without erasing the surrounding transcript or right-hand sidebar.
func spliceOverlayANSI(bgLine, ovLine string, startCol, ovW, totalCols int) string {
	left := ""
	if startCol > 0 {
		left = padRightANSI(truncateANSI(bgLine, startCol), startCol) + "\x1b[0m"
	}
	rightStart := startCol + ovW
	right := ""
	if rightStart < totalCols {
		right = sliceANSIFrom(bgLine, rightStart, totalCols-rightStart)
	}
	return left + ovLine + "\x1b[0m" + right
}

// sliceANSIFrom returns the substring of s starting at visible column startCol,
// preserving any active SGR state and capping to maxCols visible cells.
func sliceANSIFrom(s string, startCol, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	var activeSGR strings.Builder
	var out strings.Builder
	col := 0
	written := 0
	started := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] != 'm' {
				j++
			}
			if j < len(s) {
				seq := s[i : j+1]
				if !started {
					if seq == "\x1b[0m" || seq == "\x1b[m" {
						activeSGR.Reset()
					} else {
						activeSGR.WriteString(seq)
					}
				} else {
					out.WriteString(seq)
				}
				i = j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		rw := runeCellWidth(r)
		i += size
		if !started {
			if col+rw > startCol {
				started = true
				if activeSGR.Len() > 0 {
					out.WriteString(activeSGR.String())
				}
				if col < startCol {
					// Wide rune straddling startCol: pad with space.
					out.WriteByte(' ')
					written++
					col += rw
					continue
				}
			} else {
				col += rw
				continue
			}
		}
		if written+rw > maxCols {
			break
		}
		out.WriteRune(r)
		written += rw
		col += rw
	}
	if written < maxCols {
		out.WriteString(strings.Repeat(" ", maxCols-written))
	}
	return out.String()
}

func (s *session) paintLocked() error {
	if s.env.Out == nil {
		return nil
	}
	lines := s.renderScreenLocked()
	var buf strings.Builder
	changed := false
	for i, line := range lines {
		if i < len(s.prevLines) && s.prevLines[i] == line {
			continue
		}
		if !changed {
			buf.WriteString("\x1b[?2026h")
			changed = true
		}
		fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[2K%s\x1b[0m", i+1, line)
	}
	s.prevLines = lines
	if !changed {
		return nil
	}
	buf.WriteString("\x1b[?2026l")
	_, err := io.WriteString(s.env.Out, buf.String())
	return err
}
