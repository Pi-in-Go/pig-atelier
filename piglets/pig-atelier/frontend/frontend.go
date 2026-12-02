// Package frontend is pig-atelier's native Pi Atelier D91 frontend slot member.
//
// It implements PiG's extensions/sdk/frontend.Frontend contract and renders:
//   - Atelier's responsive single-line status rail (activity, model, thinking,
//     git branch/dirty, tokens, cost, TTFT/TPS response speed, context %, F6 hint).
//   - Live right-hand Activity sidebar (Session, Activity with reserved rows and
//     3s completion glow, TODOs, Context meter, Workspace git status/diff counts)
//     with top/bottom anchor, framed/minimal styles, and auto/manual responsiveness.
//   - Transcript rendering for MarkdownText, Thinking, ToolCard, AssistantTurn,
//     Toast, Editor, Selector, Settings, Working, and Overlays, with full control-byte
//     and escape sanitization.
package frontend

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// Frontend is the slot member factory discovered by PiG's Piglet builder.
func Frontend() fe.Frontend {
	return &atelierFrontend{}
}

type atelierFrontend struct{}

func (f *atelierFrontend) Open(env fe.Env) (fe.Session, error) {
	if env.Getenv != nil && env.Getenv("PIG_ATELIER_STOCK_TUI") == "1" {
		return nil, nil
	}
	cols := env.Columns
	rows := 24
	// Always query real terminal rows (and cols if env.Columns <= 0) when attached to a TTY.
	// Only skip ioctl probing in unit tests that pass an explicit Columns AND a fake Getenv.
	isTestHarness := env.Columns > 0 && env.Getenv != nil
	if !isTestHarness {
		if c, r, ok := queryTerminalSize(); ok {
			if cols <= 0 && c > 0 {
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
		env:        env,
		cols:       cols,
		rows:       rows,
		state:      defaultAtelierState(),
		mainNodes:  make([]treeNode, 0, 16),
		dockNodes:  make([]treeNode, 0, 6),
		overlays:   make([]treeNode, 0, 2),
		now:        time.Now,
		watchSizes: !isTestHarness,
	}
	s.enterAltScreenLocked()
	if s.watchSizes {
		s.stopResize = watchResize(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.closed || s.suspended {
				return
			}
			if c, r, ok := queryTerminalSize(); ok {
				if c != s.cols || r != s.rows {
					s.cols = c
					s.rows = r
					s.prevLines = nil
					_ = s.paintLocked()
				}
			}
		})
	}
	return s, nil
}

type treeNode struct {
	id   string
	node fe.Node
}

type session struct {
	mu            sync.Mutex
	env           fe.Env
	cols          int
	rows          int
	closed        bool
	suspended     bool
	watchSizes    bool
	stopResize    func()
	now           func() time.Time
	state         atelierState
	otherStatuses []string
	autoCollapsed bool

	mainNodes []treeNode
	dockNodes []treeNode
	overlays  []treeNode
	prevLines []string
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

func (s *session) Columns() (main, dock int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sideW, _ := effectiveSidebarWidth(s.cols, s.state, s.autoCollapsed)
	mainW := s.cols - sideW
	if mainW < 20 {
		mainW = s.cols
	}
	return mainW, s.cols
}

func (s *session) HandleInput(data string) bool {
	// F6 (ESC [ 1 7 ~) opens Pi Atelier control center when editor is sendable.
	if data == "\x1b[17~" {
		s.mu.Lock()
		sendable := s.editorSendableLocked()
		s.mu.Unlock()
		if sendable && s.env.Send != nil {
			s.env.Send("/atelier")
			return true
		}
	}
	return false
}

func (s *session) editorSendableLocked() bool {
	if len(s.overlays) > 0 {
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
	if s.suspended {
		return
	}
	s.suspended = true
	s.leaveAltScreenLocked()
}

func (s *session) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.suspended {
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
	if s.stopResize != nil {
		s.stopResize()
		s.stopResize = nil
	}
	s.leaveAltScreenLocked()
	return nil
}

func (s *session) Apply(frame fe.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	for _, op := range frame.Ops {
		s.applyOpLocked(op)
	}
	if footer := s.findFooterLocked(); footer != nil {
		s.state, s.otherStatuses = extractAtelierState(footer.ExtensionStatuses, s.state)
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
		_, _ = io.WriteString(s.env.Out, "\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H")
	}
}

func (s *session) leaveAltScreenLocked() {
	if s.env.Out != nil {
		_, _ = io.WriteString(s.env.Out, "\x1b[?25h\x1b[?1049l")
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
	workingNode, isWorking := s.hasWorkingLocked()

	sideW, nextAuto := effectiveSidebarWidth(cols, s.state, s.autoCollapsed)
	s.autoCollapsed = nextAuto
	mainW := cols - sideW

	// Bottom status rail takes 1 row when Atelier footer is enabled.
	footerRows := 0
	if s.state.Enabled && s.state.Config.ShowFooter {
		footerRows = 1
	}

	// Dock lines (editor / selector / settings / working indicator).
	dockLines := s.renderDockLocked(mainW, workingNode, isWorking)
	maxDock := rows / 2
	if maxDock < 3 {
		maxDock = 3
	}
	if len(dockLines) > maxDock {
		dockLines = dockLines[len(dockLines)-maxDock:]
	}

	bodyRows := rows - footerRows
	transcriptRows := bodyRows - len(dockLines)
	if transcriptRows < 1 {
		transcriptRows = 1
	}

	transcriptLines := s.renderMainLocked(mainW)
	if len(transcriptLines) > transcriptRows {
		transcriptLines = transcriptLines[len(transcriptLines)-transcriptRows:]
	}
	for len(transcriptLines) < transcriptRows {
		transcriptLines = append(transcriptLines, "")
	}

	leftPane := make([]string, 0, bodyRows)
	leftPane = append(leftPane, transcriptLines...)
	leftPane = append(leftPane, dockLines...)
	for len(leftPane) < bodyRows {
		leftPane = append(leftPane, "")
	}
	if len(leftPane) > bodyRows {
		leftPane = leftPane[:bodyRows]
	}

	var sideLines []string
	if sideW > 0 {
		sideLines = renderSidebar(sideW, bodyRows, footer, s.state, isWorking, s.now())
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
		screen[rows-1] = renderStatusRail(cols, footer, s.state, isWorking, s.now())
	}

	// Paint overlays on top.
	if len(s.overlays) > 0 {
		s.compositeOverlayLocked(screen, cols, rows)
	}
	return screen
}

func (s *session) renderMainLocked(width int) []string {
	var lines []string
	for _, item := range s.mainNodes {
		switch n := item.node.(type) {
		case fe.Lines:
			for _, l := range n.Lines {
				lines = append(lines, SanitizeTerminalText(l))
			}
		case fe.MarkdownText:
			prefix := ""
			if n.Role == fe.RoleUser {
				prefix = paintBold(roleAccent, "> ")
			}
			for i, l := range strings.Split(n.Text, "\n") {
				clean := SanitizeTerminalText(l)
				if i == 0 && prefix != "" {
					lines = append(lines, prefix+paint(rolePrimary, clean))
				} else {
					lines = append(lines, paint(rolePrimary, clean))
				}
			}
		case fe.Thinking:
			if n.Hidden {
				lines = append(lines, paint(roleDim, "Thinking..."))
			} else {
				for _, l := range strings.Split(n.Text, "\n") {
					lines = append(lines, paint(roleDim, SanitizeTerminalText(l)))
				}
			}
		case fe.AssistantTurn:
			for _, part := range n.Parts {
				if part.Thinking != nil {
					if part.Thinking.Hidden {
						lines = append(lines, paint(roleDim, "Thinking..."))
					} else {
						for _, l := range strings.Split(part.Thinking.Text, "\n") {
							lines = append(lines, paint(roleDim, SanitizeTerminalText(l)))
						}
					}
				}
				if part.Markdown != nil {
					for _, l := range strings.Split(part.Markdown.Text, "\n") {
						lines = append(lines, paint(rolePrimary, SanitizeTerminalText(l)))
					}
				}
			}
			for _, errLine := range n.TerminalError {
				lines = append(lines, paint(roleError, SanitizeTerminalText(errLine)))
			}
		case fe.ToolCard:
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
			lines = append(lines, mark+" "+paintBold(rolePrimary, truncatePlain(hdr, width-3)))
			if n.Output != "" && n.Expanded {
				for _, l := range strings.Split(n.Output, "\n") {
					lines = append(lines, "  "+paint(roleMuted, truncatePlain(l, width-3)))
				}
			}
		case fe.Toast:
			r := roleMuted
			switch n.Level {
			case fe.ToastWarning:
				r = roleWarning
			case fe.ToastError:
				r = roleError
			}
			lines = append(lines, paint(r, SanitizeTerminalText(n.Text)))
		}
	}
	return lines
}

func (s *session) renderDockLocked(width int, working fe.Working, hasWorking bool) []string {
	var lines []string
	if hasWorking {
		msg := SanitizeTerminalText(working.Message)
		if msg == "" {
			msg = "Working"
		}
		lines = append(lines, paint(roleWorking, "◆ "+msg))
	}
	for _, item := range s.dockNodes {
		switch n := item.node.(type) {
		case fe.Editor:
			rule := paintTint(roleReady, strings.Repeat("─", width), 0.35)
			lines = append(lines, rule)
			edLines := strings.Split(n.Text, "\n")
			if len(edLines) == 0 || (len(edLines) == 1 && edLines[0] == "") {
				ph := SanitizeTerminalText(n.Placeholder)
				if ph == "" {
					ph = "Ask anything... (/atelier or F6)"
				}
				lines = append(lines, " "+paint(roleAccent, "❯ ")+paint(roleDim, truncatePlain(ph, width-4)))
			} else {
				for i, l := range edLines {
					lead := "   "
					if i == 0 {
						lead = " " + paint(roleAccent, "❯ ")
					}
					lines = append(lines, lead+paint(rolePrimary, truncatePlain(l, width-4)))
				}
			}
			lines = append(lines, rule)
		case fe.Selector:
			lines = append(lines, paint(roleAccent, strings.Repeat("─", width)))
			if n.Title != "" {
				lines = append(lines, paintBold(roleAccent, truncatePlain(n.Title, width)))
			}
			for _, it := range n.Items {
				prefix := "  "
				r := rolePrimary
				if it.ID == n.Selected {
					prefix = paint(roleAccent, "▸ ")
					r = roleAccent
				}
				lines = append(lines, prefix+paint(r, truncatePlain(it.Label, width-2)))
			}
		case fe.Settings:
			lines = append(lines, paint(roleAccent, strings.Repeat("─", width)))
			for _, it := range n.Items {
				prefix := "  "
				if it.ID == n.Selected {
					prefix = paint(roleAccent, "▸ ")
				}
				lines = append(lines, splitRowANSI(prefix+paint(rolePrimary, SanitizeTerminalText(it.Label)), paint(roleAccent, SanitizeTerminalText(it.Value)), width))
			}
		}
	}
	return lines
}

func (s *session) compositeOverlayLocked(screen []string, cols, rows int) {
	top := s.overlays[len(s.overlays)-1]
	ov, ok := top.node.(fe.Overlay)
	if !ok || len(ov.Lines) == 0 {
		return
	}
	if ov.Fullscreen {
		for r := 0; r < rows && r < len(ov.Lines); r++ {
			screen[r] = padRightANSI(SanitizeTerminalText(ov.Lines[r]), cols)
		}
		return
	}
	ovH := len(ov.Lines)
	if ovH > rows {
		ovH = rows
	}
	startRow := (rows - ovH) / 2
	for i := range ovH {
		r := startRow + i
		if r >= 0 && r < rows {
			screen[r] = padRightANSI(SanitizeTerminalText(ov.Lines[i]), cols)
		}
	}
}

func (s *session) paintLocked() error {
	if s.env.Out == nil {
		return nil
	}
	lines := s.renderScreenLocked()
	var buf strings.Builder
	buf.WriteString("\x1b[?2026h")
	for i, line := range lines {
		if i < len(s.prevLines) && s.prevLines[i] == line {
			continue
		}
		fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[2K%s", i+1, line)
	}
	buf.WriteString("\x1b[?2026l")
	s.prevLines = lines
	_, err := io.WriteString(s.env.Out, buf.String())
	return err
}
