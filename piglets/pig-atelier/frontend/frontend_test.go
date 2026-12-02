package frontend

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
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
	st.Config.SidebarPanelLayout = append(st.Config.SidebarPanelLayout, layoutEntry{ID: "session", Visible: true})
	for i := range st.Config.SidebarPanelLayout {
		if st.Config.SidebarPanelLayout[i].ID == "session" {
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
	for _, want := range []string{"claude-sonnet-4", "ttft", "320ms", "tps", "48.5", "10.0%", "activity", "session", "ship pig-atelier", "project", "frontend/layout.go", "usage"} {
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
