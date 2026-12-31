package frontend

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	fe "github.com/Pi-in-Go/PiG/extensions/sdk/frontend"
)

func openTestSession(t *testing.T, cols, rows int, onSend func(string)) (*session, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	f := Frontend()
	raw, err := f.Open(fe.Env{
		Out:     &buf,
		Columns: cols,
		Getenv:  func(string) string { return "" },
		Send:    onSend,
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	s, ok := raw.(*session)
	if !ok {
		t.Fatalf("unexpected session type %T", raw)
	}
	s.rows = rows
	s.now = func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { _ = s.Close() })
	return s, &buf
}

func TestStructuredTranscriptDisablesFormCards(t *testing.T) {
	s, _ := openTestSession(t, 120, 30, nil)
	opts := s.StructuredTranscript()
	if opts.FormCards {
		t.Fatal("FormCards must be false unless SubmitForm is implemented and tested")
	}
	if !opts.Toasts || !opts.AssistantTurns {
		t.Fatalf("expected Toasts and AssistantTurns enabled, got %+v", opts)
	}
}

func TestSanitizeTerminalTextStripsEscapesAndControls(t *testing.T) {
	// Include CSI, OSC, ESC, tab, CR, C0, and UTF-8 C1 (U+009B).
	raw := "ok\x1b[31mred\x1b[0m\x1b]0;pwn\x07\t\r\n\x00\u009b2Jend"
	got := SanitizeTerminalText(raw)
	if strings.Contains(got, "\x1b") || strings.Contains(got, "\r") || strings.Contains(got, "\t") || strings.ContainsRune(got, 0x00) || strings.ContainsRune(got, 0x9b) {
		t.Fatalf("sanitized text still contains control/escape characters: %q", got)
	}
	if !strings.Contains(got, "okred") || !strings.Contains(got, "end") {
		t.Fatalf("expected printable text preserved, got %q", got)
	}
}

func TestSanitizePlainASCIIFastPathAndCachedPalettePrefixes(t *testing.T) {
	plain := "plain ascii text 123 # []"
	if got := SanitizeTerminalText(plain); got != plain {
		t.Fatalf("SanitizeTerminalText(%q) = %q, want unchanged", plain, got)
	}
	if got := SanitizeHostSGR(plain); got != plain {
		t.Fatalf("SanitizeHostSGR(%q) = %q, want unchanged", plain, got)
	}
	if got := paint(roleAccent, "x"); got != "\x1b[38;2;177;140;255mx\x1b[39m" {
		t.Fatalf("paint(roleAccent) = %q", got)
	}
	if got := paintBold(rolePrimary, "y"); got != "\x1b[1;38;2;212;212;212my\x1b[22;39m" {
		t.Fatalf("paintBold(rolePrimary) = %q", got)
	}
	if got := paintTint(roleAccent, "z", 0.4); got != "\x1b[38;2;126;114;163mz\x1b[39m" {
		t.Fatalf("paintTint(roleAccent, 0.4) = %q", got)
	}
	if got := paintTint(roleAccent, "z", 0); got != "\x1b[38;2;92;96;102mz\x1b[39m" {
		t.Fatalf("paintTint(roleAccent, 0) = %q", got)
	}
}

func TestResponsiveSidebarWidthAndAutoHysteresis(t *testing.T) {
	st := defaultAtelierState()
	st.SidebarMode = "manual"
	if w, _ := effectiveSidebarWidth(91, st, false); w != 0 {
		t.Fatalf("expected manual sidebar hidden below 92 cols, got %d", w)
	}
	if w, _ := effectiveSidebarWidth(120, st, false); w != defaultSidebarCols {
		t.Fatalf("expected default width %d at 120 cols, got %d", defaultSidebarCols, w)
	}

	st.SidebarMode = "auto"
	w, collapsed := effectiveSidebarWidth(120, st, false)
	if w != 0 || !collapsed {
		t.Fatalf("expected auto mode collapse below 124 cols, got w=%d collapsed=%v", w, collapsed)
	}
	// Still collapsed at 128 (< reopen threshold 132)
	w, collapsed = effectiveSidebarWidth(128, st, true)
	if w != 0 || !collapsed {
		t.Fatalf("expected auto mode hysteresis at 128 cols, got w=%d collapsed=%v", w, collapsed)
	}
	// Reopens at 132
	w, collapsed = effectiveSidebarWidth(132, st, true)
	if w != defaultSidebarCols || collapsed {
		t.Fatalf("expected auto mode reopen at 132 cols, got w=%d collapsed=%v", w, collapsed)
	}
}

func TestRenderStatusRailAndSidebarPanels(t *testing.T) {
	s, _ := openTestSession(t, 132, 42, nil)

	st := defaultAtelierState()
	st.Config.ReserveSidebarToolRows = true
	for i := range st.Config.SidebarPanelLayout {
		if st.Config.SidebarPanelLayout[i].ID == "session" || st.Config.SidebarPanelLayout[i].ID == "usage" {
			st.Config.SidebarPanelLayout[i].Visible = true
		}
	}
	st.SessionRecap = sessionRecap{Goal: "Ship pig-atelier", Status: "Writing tests"}
	st.RunActivity = runActivitySnap{
		Phase: "settled",
		Performance: &responsePerf{
			TTFTMs:          320,
			TokensPerSecond: 48.5,
			HasTPS:          true,
		},
		RecentTools: []toolAct{
			{ID: "t1", Name: "bash", Summary: "go test ./...\x1b[31m", Status: "done"},
		},
		CompletedCount: 1,
	}
	st.Todos = []todoItem{
		{ID: 1, Text: "Verify CI", Status: "in_progress"},
	}
	st.WorkspacePulse = workspacePulse{
		Status: "changed",
		Branch: "main",
		Dirty:  true,
		Files: []changedFile{
			{Path: "frontend/layout.go", Status: "modified", Added: 20, Removed: 4},
		},
	}

	payload, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}

	frame := fe.Frame{
		Ops: []fe.Op{
			{
				Kind:   fe.Insert,
				Region: fe.RegionMain,
				ID:     "tool-1",
				Index:  0,
				Node: fe.ToolCard{
					Name:     "bash",
					Header:   "$ go test\x1b[2J",
					Status:   fe.ToolDone,
					Output:   "ok\t\r\x1b]0;bad\x07",
					Expanded: true,
				},
			},
			{
				Kind:   fe.Insert,
				Region: fe.RegionDock,
				ID:     "editor",
				Index:  0,
				Node:   fe.Editor{Text: "hello\tworld", Sendable: true},
			},
			{
				Kind:   fe.Insert,
				Region: fe.RegionDock,
				ID:     "footer",
				Index:  1,
				Node: fe.Footer{
					Model:             "claude-sonnet-4",
					ThinkingLevel:     "high",
					GitBranch:         "main",
					UsageTotals:       fe.UsageTotals{Input: 1200, Output: 400, Cost: 0.012},
					ContextUsage:      fe.ContextUsage{Tokens: 20000, ContextWindow: 200000, Percent: 10},
					ExtensionStatuses: []string{atelierStatePrefix + string(payload)},
				},
			},
		},
	}
	if err := s.Apply(frame); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	screen := s.RenderScreen()
	if len(screen) != 42 {
		t.Fatalf("expected 42 rows, got %d", len(screen))
	}
	joined := strings.ToLower(SanitizeTerminalText(strings.Join(screen, "\n")))
	for _, want := range []string{"claude-sonnet-4", "ttft", "320ms", "tps", "48.5", "10.0%", "activity", "session", "ship pig-atelier", "changed files", "frontend/layout.go", "usage"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected rendered screen to contain %q", want)
		}
	}
	// Ensure injected OSC title never leaked into raw screen output.
	for _, row := range screen {
		if strings.Contains(row, "\x1b]0;") || strings.Contains(row, "\x1b[2J") {
			t.Fatalf("raw screen row leaked unsanitized escape sequence: %q", row)
		}
	}
}

func TestF6ShortcutSendsAtelierCommand(t *testing.T) {
	var sent []string
	s, _ := openTestSession(t, 120, 24, func(text string) {
		sent = append(sent, text)
	})
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	})
	if !s.HandleInput("\x1b[17~") {
		t.Fatal("expected F6 to be handled")
	}
	if len(sent) != 1 || sent[0] != "/atelier" {
		t.Fatalf("expected /atelier command sent, got %v", sent)
	}
}

func TestHostLinesPreserveSGRAndBrackets(t *testing.T) {
	s, _ := openTestSession(t, 100, 24, nil)
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "ctx", Index: 0, Node: fe.Lines{
				Lines: []string{
					"\x1b[38;5;244m[Context]\x1b[0m",
					"\x1b[38;5;244m[Skills]\x1b[0m\x1b]0;evil\x07",
				},
			}},
		},
	})
	screen := s.RenderScreen()
	plain := SanitizeTerminalText(strings.Join(screen, "\n"))
	if !strings.Contains(plain, "[Context]") || !strings.Contains(plain, "[Skills]") {
		t.Fatalf("expected [Context] and [Skills] intact (not clipped), got:\n%s", plain)
	}
	raw := strings.Join(screen, "\n")
	if !strings.Contains(raw, "\x1b[38;5;244m") {
		t.Fatalf("expected valid SGR color sequence preserved on fe.Lines")
	}
	if strings.Contains(raw, "\x1b]0;evil") {
		t.Fatalf("expected OSC sequence stripped from fe.Lines")
	}
}

func TestTranscriptScrollingJumpIndicatorAndCtrlE(t *testing.T) {
	s, _ := openTestSession(t, 100, 16, nil)
	var ops []fe.Op
	for i := range 25 {
		ops = append(ops, fe.Op{
			Kind: fe.Insert, Region: fe.RegionMain, ID: "m" + string(rune('a'+i)), Index: i,
			Node: fe.MarkdownText{Role: fe.RoleAssistant, Text: "line item with `code` and **bold**"},
		})
	}
	ops = append(ops,
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "t1", Index: 25, Node: fe.ToolCard{
			Name: "read", Header: "read main.go", Status: fe.ToolDone, Output: "secret output line",
		}},
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "t2", Index: 26, Node: fe.ToolCard{
			Name: "grep", Header: "grep foo", Status: fe.ToolDone, Output: "second output",
		}},
		fe.Op{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{
			Text: "hello\t\x1bworld", Cursor: 5, Sendable: true,
		}},
	)
	if err := s.Apply(fe.Frame{Ops: ops}); err != nil {
		t.Fatal(err)
	}
	// Consecutive tool cards collapsed by default.
	screen := s.RenderScreen()
	plain := SanitizeTerminalText(strings.Join(screen, "\n"))
	if !strings.Contains(plain, "2 tool calls completed") {
		t.Fatalf("expected collapsed tool group, got:\n%s", plain)
	}
	// PgUp scrolls up and shows Jump to latest ↓.
	if !s.HandleInput("\x1b[5~") {
		t.Fatal("expected PgUp to be handled")
	}
	scrolled := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if !strings.Contains(scrolled, "Jump to latest ↓") {
		t.Fatalf("expected Jump to latest indicator after PgUp, got:\n%s", scrolled)
	}
	// Ctrl+E expands tool cards and shows output.
	if !s.HandleInput("\x05") {
		t.Fatal("expected Ctrl+E to be handled")
	}
	// Scroll back to bottom.
	s.scrollOffset = 0
	expanded := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if !strings.Contains(expanded, "secret output line") {
		t.Fatalf("expected expanded tool output after Ctrl+E, got:\n%s", expanded)
	}
}

func TestMouseDividerDragAndStatusRailClick(t *testing.T) {
	var sent []string
	s, _ := openTestSession(t, 140, 30, func(cmd string) {
		sent = append(sent, cmd)
	})
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	})
	// Click `\A` at right edge of row 30 (x=139, y=30) -> sends /atelier.
	if !s.HandleInput("\x1b[<0;139;30M") {
		t.Fatal("expected click on \\A to be handled")
	}
	if len(sent) != 1 || sent[0] != "/atelier" {
		t.Fatalf("expected /atelier on \\A click, got %v", sent)
	}

	// Grab divider at col 140 - 44 + 1 = 97, drag left to col 85 (width = 56), release.
	if !s.HandleInput("\x1b[<0;97;10M") {
		t.Fatal("expected divider press to start drag")
	}
	if !s.HandleInput("\x1b[<32;85;10M") {
		t.Fatal("expected divider motion to resize")
	}
	if s.sidebarOverride != 56 {
		t.Fatalf("expected sidebarOverride=56, got %d", s.sidebarOverride)
	}
	if !s.HandleInput("\x1b[<0;85;10m") {
		t.Fatal("expected divider release to commit width")
	}
	if len(sent) != 2 || sent[1] != "/atelier sidebar width 56" {
		t.Fatalf("expected /atelier sidebar width 56, got %v", sent)
	}
}

func TestKeyboardResizeModeAndCancelRestore(t *testing.T) {
	var sent []string
	s, _ := openTestSession(t, 140, 30, func(cmd string) {
		sent = append(sent, cmd)
	})
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	})
	// Enter keyboard resize mode via Ctrl+Shift+R (CSI-u).
	if !s.HandleInput("\x1b[82;6u") {
		t.Fatal("expected Ctrl+Shift+R to enter resize mode")
	}
	// Resize banner should render while resizing.
	screen := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if !strings.Contains(screen, "RESIZE") {
		t.Fatalf("expected RESIZE banner while in resize mode, got:\n%s", screen)
	}
	// Shift+Left widens sidebar by 4 (44 -> 48), then Esc cancels and restores 44.
	if !s.HandleInput("\x1b[1;2D") {
		t.Fatal("expected Shift+Left to adjust width in resize mode")
	}
	if s.sidebarOverride != 48 {
		t.Fatalf("expected sidebarOverride=48, got %d", s.sidebarOverride)
	}
	if !s.HandleInput("\x1b") {
		t.Fatal("expected Esc to cancel resize mode")
	}
	if s.resizing || len(sent) != 0 {
		t.Fatalf("expected Esc to cancel without sending command; resizing=%v sent=%v", s.resizing, sent)
	}
}

func TestSidebarVerticalOverflowPreservesActivityAndContext(t *testing.T) {
	s, _ := openTestSession(t, 140, 18, nil)
	st := defaultAtelierState()
	for i := range st.Config.SidebarPanelLayout {
		st.Config.SidebarPanelLayout[i].Visible = true
	}
	st.SessionRecap = sessionRecap{Goal: "Long goal", Status: "Working"}
	st.Todos = []todoItem{
		{ID: 1, Text: "Task 1", Status: "in_progress"},
		{ID: 2, Text: "Task 2", Status: "pending"},
	}
	st.WorkspacePulse = workspacePulse{
		Status: "changed",
		Files: []changedFile{
			{Path: "a/b/c.go", Status: "modified", Added: 10, Removed: 2},
			{Path: "d/e/f.go", Status: "modified", Added: 5, Removed: 1},
		},
	}
	payload, _ := json.Marshal(st)
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 0, Node: fe.Footer{
				Model:             "claude-sonnet-4",
				ContextUsage:      fe.ContextUsage{Tokens: 50000, ContextWindow: 200000, Percent: 25},
				UsageTotals:       fe.UsageTotals{Input: 1000, Output: 200, Cost: 0.01},
				ExtensionStatuses: []string{atelierStatePrefix + string(payload)},
			}},
		},
	})
	screen := strings.ToLower(SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n")))
	if !strings.Contains(screen, "activity") || !strings.Contains(screen, "context") {
		t.Fatalf("expected Activity and Context to survive short-terminal DROP_RANK overflow, got:\n%s", screen)
	}
}

func TestOverlayDockCapturePreservesFooterComposerAndSidebar(t *testing.T) {
	s, _ := openTestSession(t, 140, 36, nil)
	st := defaultAtelierState()
	payload, _ := json.Marshal(st)
	// Initial normal frame with Editor + Footer.
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model:             "gpt-6.1-sol",
				ThinkingLevel:     "medium",
				ContextUsage:      fe.ContextUsage{Tokens: 1000, ContextWindow: 1100000, Percent: 0.1},
				ExtensionStatuses: []string{atelierStatePrefix + string(payload)},
			}},
		},
	})
	// Host captures dock into raw fe.Lines (including raw atelier-state JSON) while opening a centered overlay.
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Remove, Region: fe.RegionDock, ID: "editor"},
			{Kind: fe.Remove, Region: fe.RegionDock, ID: "footer"},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "dock", Index: 0, Node: fe.Lines{
				Lines: []string{"───", " ", "───", atelierStatePrefix + string(payload)},
			}},
			{Kind: fe.Insert, Region: fe.RegionOverlay, ID: "ov1", Index: 0, Node: fe.Overlay{
				Lines: []string{"╭─ Atelier Control Center ─╮", "│ General                  │", "╰──────────────────────────╯"},
			}},
		},
	})
	screen := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if strings.Contains(screen, atelierStatePrefix) {
		t.Fatalf("raw atelier-state JSON leaked during overlay capture:\n%s", screen)
	}
	if strings.Contains(screen, "Unavailable") {
		t.Fatalf("context panel should stay cached instead of flipping to Unavailable during overlay:\n%s", screen)
	}
	if !strings.Contains(screen, "Atelier Control Center") || !strings.Contains(screen, "Activity") {
		t.Fatalf("expected both centered overlay and right-hand sidebar to remain visible:\n%s", screen)
	}
}

func TestUnmodeledDockLinesRenderWithoutOverlayAndSelectorWindowsAroundSelection(t *testing.T) {
	s, _ := openTestSession(t, 120, 24, nil)
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	})
	// Replace editor with an unmodeled host dock component (NO capturing overlay open).
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Remove, Region: fe.RegionDock, ID: "editor"},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "dock", Index: 0, Node: fe.Lines{
				Lines: []string{"Custom Inline Picker Row"},
			}},
		},
	})
	screen := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if !strings.Contains(screen, "Custom Inline Picker Row") {
		t.Fatalf("expected non-overlay dock Lines component to render, got:\n%s", screen)
	}

	// Selector with 30 items on a 24-row screen must window around selection and keep title visible.
	items := make([]fe.SelectorItem, 30)
	for i := range items {
		items[i] = fe.SelectorItem{ID: fmt.Sprintf("m%d", i), Label: fmt.Sprintf("model-%02d", i)}
	}
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Remove, Region: fe.RegionDock, ID: "dock"},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "sel", Index: 0, Node: fe.Selector{
				Title:      "Choose Model",
				Searchable: true,
				Query:      "model",
				Selected:   "m0",
				Items:      items,
			}},
		},
	})
	selScreen := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if !strings.Contains(selScreen, "Choose Model") || !strings.Contains(selScreen, "model-00") || !strings.Contains(selScreen, "more") {
		t.Fatalf("expected windowed selector to keep title, selection, and overflow indicator visible:\n%s", selScreen)
	}
}

func TestRuneCellWidthEmojiAndDisableDetection(t *testing.T) {
	for _, r := range []rune{'✅', '❌', '⭐', '⚡', '✨', '中'} {
		if got := runeCellWidth(r); got != 2 {
			t.Fatalf("expected runeCellWidth(%U) == 2, got %d", r, got)
		}
	}
	for _, r := range []rune{'\u0301', '\u200d', '\ufe0f'} {
		if got := runeCellWidth(r); got != 0 {
			t.Fatalf("expected runeCellWidth(%U) == 0, got %d", r, got)
		}
	}
	s, _ := openTestSession(t, 140, 30, nil)
	st := defaultAtelierState()
	payload, _ := json.Marshal(st)
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 0, Node: fe.Footer{
				Model:             "gpt-6.1-sol",
				ExtensionStatuses: []string{atelierStatePrefix + string(payload)},
			}},
		},
	})
	if !s.state.Enabled {
		t.Fatal("expected Enabled=true after initial state")
	}
	// Publish disabled snapshot (as /atelier disable now sends).
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Update, Region: fe.RegionDock, ID: "footer", Node: fe.Footer{
				Model:             "gpt-6.1-sol",
				ExtensionStatuses: []string{atelierStatePrefix + `{"enabled":false,"sidebarVisible":false,"activity":"ready"}`},
			}},
		},
	})
	if s.state.Enabled || s.state.SidebarVisible {
		t.Fatalf("expected disabled snapshot to turn off Enabled/SidebarVisible, got %+v", s.state)
	}
}

func TestSubagentsSidebarPanelRendersCostSparklineAndRuns(t *testing.T) {
	s, _ := openTestSession(t, 140, 38, nil)
	st := defaultAtelierState()
	st.SubagentUsage = &subagentUsageSnap{
		Runs: []subagentUsageRun{
			{ID: "r1:0", RunID: "r1", Agent: "scout", Cost: 0.042, Priced: true},
		},
		CostHistory: []subagentCostSeries{
			{
				ID:        "r1:0",
				RunID:     "r1",
				Agent:     "scout",
				StartedAt: 1000,
				Points:    []subagentCostPoint{{At: 1000, Cost: 0}, {At: 2000, Cost: 0.042}},
			},
		},
	}
	payload, _ := json.Marshal(st)
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 0, Node: fe.Footer{
				Model:             "gpt-6.1-sol",
				ExtensionStatuses: []string{atelierStatePrefix + string(payload)},
			}},
		},
	})
	screen := SanitizeTerminalText(strings.Join(s.RenderScreen(), "\n"))
	if !strings.Contains(screen, "Subagents") || !strings.Contains(screen, "scout") || !strings.Contains(screen, "$0.042") {
		t.Fatalf("expected Subagents sidebar panel with scout and $0.042, got:\n%s", screen)
	}
}

func TestOverlayPreservedOnSIGWINCHEmptyUpdateAndClampedAt60x18(t *testing.T) {
	s, _ := openTestSession(t, 160, 45, nil)
	ovLines := make([]string, 0, 26)
	ovLines = append(ovLines, "╭─ Atelier Control Center ──────────────────╮")
	for i := range 24 {
		ovLines = append(ovLines, fmt.Sprintf("│ Row %02d                                    │", i))
	}
	ovLines = append(ovLines, "╰───────────────────────────────────────────╯")
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionOverlay, ID: "overlay.1", Index: 0, Node: fe.Overlay{
				Lines:  ovLines,
				Anchor: "center",
			}},
		},
	})

	// Simulate SIGWINCH shrink to 60x18 where host emits an empty-lines update before
	// the remote component sends its re-rendered frame.
	s.mu.Lock()
	s.cols = 60
	s.rows = 18
	s.prevLines = nil
	s.mu.Unlock()
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Update, Region: fe.RegionOverlay, ID: "overlay.1", Node: fe.Overlay{
				Lines:  nil,
				Anchor: "center",
			}},
		},
	})

	screen := s.RenderScreen()
	if len(screen) != 18 {
		t.Fatalf("expected 18 rows at 60x18, got %d", len(screen))
	}
	plain := SanitizeTerminalText(strings.Join(screen, "\n"))
	if !strings.Contains(plain, "Atelier Control Center") {
		t.Fatalf("overlay vanished on SIGWINCH empty-lines update:\n%s", plain)
	}
	if !strings.Contains(plain, "╭─") || !strings.Contains(plain, "╰─") {
		t.Fatalf("expected both top and bottom borders preserved at 60x18:\n%s", plain)
	}
}

func TestMatchesShortcutCtrlShiftRVariants(t *testing.T) {
	for _, seq := range []string{
		"\x1b[114;6u",
		"\x1b[82;6u",
		"\x1b[27;6;82~",
		"\x1b[27;6;114~",
		"\x1b[82;6;114u",
		"\x1b[114;6;82u",
		"\x1b[114:82;6u",
		"\x1b[114:82;6:1u",
		"\x1b[114:82;70u", // CapsLock (64) + Shift(1) + Ctrl(4) + 1 = 70
	} {
		if !matchesShortcut(seq, "ctrl+shift+r") {
			t.Errorf("expected matchesShortcut(%q, \"ctrl+shift+r\") == true", seq)
		}
	}
	// Key release (:3) must not match.
	if matchesShortcut("\x1b[114:82;6:3u", "ctrl+shift+r") {
		t.Error("expected key release event not to match ctrl+shift+r")
	}
}

var ansiColorSGRPattern = regexp.MustCompile(`\x1b\[[0-9;:]*?(?:3[0-9]|4[0-9]|9[0-7]|10[0-7])(?:[;:][0-9;:]*)?m`)

func TestNoColorEnvSuppressesAllColorSGR(t *testing.T) {
	var buf bytes.Buffer
	f := Frontend()
	raw, err := f.Open(fe.Env{
		Out:     &buf,
		Columns: 120,
		Getenv: func(k string) string {
			if k == "NO_COLOR" {
				return "1"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	s := raw.(*session)
	s.rows = 30
	s.now = func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() {
		_ = s.Close()
		setNoColor(false)
	})

	st := defaultAtelierState()
	st.RunActivity = runActivitySnap{
		Phase: "working",
		RecentTools: []toolAct{
			{ID: "t1", Name: "bash", Summary: "go test", Status: "done"},
		},
		CompletedCount: 1,
	}
	st.Todos = []todoItem{{ID: 1, Text: "verify NO_COLOR", Status: "in_progress"}}
	st.WorkspacePulse = workspacePulse{Status: "changed", Branch: "main", Dirty: true}
	stPayload, _ := json.Marshal(st)

	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "hdr", Index: 0, Node: fe.Lines{
				Lines: []string{
					"\x1b[38;2;200;150;100mPiG. v0.9.0\x1b[0m",
					"\x1b[38;5;244mescape interrupt · ctrl+c/ctrl+d\x1b[0m",
					"\x1b[1;31mbold red\x1b[0m",
				},
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "md", Index: 1, Node: fe.MarkdownText{
				Role: fe.RoleAssistant,
				Text: "# Heading\n\nSome **bold** and `code`.\n\n```go\nfunc main() { return }\n```",
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc", Index: 2, Node: fe.ToolCard{
				Name: "bash", Header: "$ echo hi", Status: fe.ToolDone, Output: "hi",
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{
				Text: "hello world", Cursor: 5, Sendable: true,
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ft", Index: 1, Node: fe.Footer{
				ExtensionStatuses: []string{atelierStatePrefix + string(stPayload)},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	screen := s.RenderScreen()
	joined := strings.Join(screen, "\n")
	if matches := ansiColorSGRPattern.FindAllString(joined, -1); len(matches) > 0 {
		t.Fatalf("expected 0 ANSI color SGR codes under NO_COLOR=1, found %d: %q", len(matches), matches)
	}
	if matches := ansiColorSGRPattern.FindAllString(buf.String(), -1); len(matches) > 0 {
		t.Fatalf("expected 0 ANSI color SGR codes in painted output under NO_COLOR=1, found %d: %q", len(matches), matches)
	}
	plain := SanitizeTerminalText(joined)
	if !strings.Contains(plain, "PiG. v0.9.0") || !strings.Contains(plain, "escape interrupt") {
		t.Fatalf("expected host header/hint text preserved under NO_COLOR=1, got:\n%s", plain)
	}
}
