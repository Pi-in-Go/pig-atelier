package frontend

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	ternfe "github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend"
	"github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend/terntest"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

func TestTernNativeIdleWelcomeSidebarAndFooterFilter(t *testing.T) {
	host := terntest.NewHost(t)
	sess := host.OpenReady(Frontend(), nil)

	st, ok := sess.(fe.StructuredTranscriptSession)
	if !ok {
		t.Fatalf("native session does not implement fe.StructuredTranscriptSession")
	}
	opts := st.StructuredTranscript()
	if !opts.Toasts || !opts.AssistantTurns || !opts.FormCards {
		t.Fatalf("StructuredTranscript = %+v, want all true", opts)
	}

	atState := defaultAtelierState()
	atState.Enabled = true
	atState.SidebarVisible = true
	atState.Activity = "idle"
	atState.Config.ToggleShortcut = "ctrl+b"
	atState.WorkspacePulse = workspacePulse{
		Branch:       "feat/tern",
		Dirty:        true,
		LinesAdded:   42,
		LinesRemoved: 7,
	}
	atState.RunActivity = runActivitySnap{
		CompletedCount: 3,
		Performance: &responsePerf{
			TTFTMs:          320,
			TokensPerSecond: 48.5,
			HasTPS:          true,
		},
		RecentTools: []toolAct{
			{ID: "t1", Name: "read", Summary: "main.go", Status: "done"},
		},
	}
	atState.Todos = []todoItem{
		{ID: 1, Text: "Add Tern native tests", Status: "in_progress"},
	}
	atState.SessionRecap = sessionRecap{
		Goal:   "Wire native Tern surface",
		Status: "Testing",
	}
	rawState, err := json.Marshal(atState)
	if err != nil {
		t.Fatalf("marshal atelierState: %v", err)
	}

	ops := host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "footer",
			Index:  0,
			Node: fe.Footer{
				Model:             "test-model-20260101",
				ThinkingLevel:     "high",
				Cwd:               "/tmp/atelier-demo",
				GitBranch:         "feat/tern",
				ContextUsage:      fe.ContextUsage{Percent: 35, ContextWindow: 128000},
				UsageTotals:       fe.UsageTotals{Input: 1200, Output: 400, Cost: 0.02},
				ExtensionStatuses: []string{atelierStatePrefix + string(rawState), "user-badge"},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "header",
			Index:  0,
			Node: fe.Lines{
				Lines: []string{"  pig v0.9.0", "  ctrl+o expand · esc interrupt"},
				Click: &fe.Area{Row: 0, Column: 0, Rows: 2, Columns: 6},
			},
		},
	)

	// FooterFilter must strip raw "atelier-state:" JSON from the status strip.
	wire := mustMarshalAtelier(t, ops)
	if strings.Contains(wire, atelierStatePrefix) {
		t.Fatalf("raw atelier-state: leaked into TSP wire ops: %s", wire)
	}
	if !strings.Contains(wire, "user-badge") || !strings.Contains(wire, "+42 -7") {
		t.Fatalf("expected filtered status badges in wire ops, got: %s", wire)
	}

	// Welcome card replaces startup header.
	welcomes := terntest.NodesByRole(ops, "atelier.welcome")
	if len(welcomes) != 1 {
		t.Fatalf("expected 1 atelier.welcome card, got %d in %s", len(welcomes), wire)
	}
	if head := terntest.StringProp(welcomes[0], "head"); !strings.Contains(head, atelierBrandName) {
		t.Fatalf("welcome head = %q, want %q", head, atelierBrandName)
	}

	// SideRegion renders real status, context, recap, activity, and todos.
	if sidebars := terntest.NodesByRole(ops, "atelier.sidebar"); len(sidebars) != 1 {
		t.Fatalf("expected 1 atelier.sidebar overlay, got %d", len(sidebars))
	}
	if ctxMeters := terntest.NodesByRole(ops, "atelier.sidebar.context"); len(ctxMeters) != 1 {
		t.Fatalf("expected 1 atelier.sidebar.context meter, got %d", len(ctxMeters))
	}
	if recaps := terntest.NodesByRole(ops, "atelier.sidebar.recap"); len(recaps) != 1 {
		t.Fatalf("expected 1 atelier.sidebar.recap card, got %d", len(recaps))
	}
	if todos := terntest.NodesByRole(ops, "atelier.sidebar.todos"); len(todos) != 1 {
		t.Fatalf("expected 1 atelier.sidebar.todos kv, got %d", len(todos))
	}

	// F6 opens /atelier; configured Ctrl+B toggles sidebar.
	if !sess.HandleInput("\x1b[17~") {
		t.Fatalf("expected F6 to be consumed")
	}
	if !sess.HandleInput("\x02") {
		t.Fatalf("expected Ctrl+B toggle shortcut to be consumed")
	}
	sends := host.Sends()
	if len(sends) != 2 || sends[0] != "/atelier" || sends[1] != "/atelier sidebar toggle" {
		t.Fatalf("Sends = %#v, want [\"/atelier\", \"/atelier sidebar toggle\"]", sends)
	}

	if ignored := host.IgnoredActions(); len(ignored) != 0 {
		t.Fatalf("IgnoredActions = %+v, want empty", ignored)
	}
}

func TestTernNativeTurnToolCallsAndWorkingStop(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	ops := host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "tool.bash",
			Index:  0,
			Node: fe.ToolCard{
				Name:      "bash",
				Status:    fe.ToolDone,
				Arguments: map[string]any{"command": "go vet ./..."},
				Output:    "clean\n",
				Elapsed:   180 * time.Millisecond,
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "tool.edit",
			Index:  1,
			Node: fe.ToolCard{
				Name:      "edit",
				Status:    fe.ToolDone,
				Arguments: map[string]any{"path": "layout.go"},
				Diff:      &fe.Diff{Text: "@@ -1,2 +1,2 @@\n-old\n+new\n"},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "tool.read",
			Index:  2,
			Node: fe.ToolCard{
				Name:      "read",
				Status:    fe.ToolDone,
				Arguments: map[string]any{"path": "frontend.go"},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "working",
			Index:  0,
			Node: fe.Working{
				Message:       "Streaming response",
				Interruptible: true,
				StartedAt:     time.Now().Add(-1 * time.Second),
			},
		},
	)

	if shells := terntest.NodesByRole(ops, "atelier.tool.shell"); len(shells) != 1 || shells[0]["k"] != tern.KindShell {
		t.Fatalf("expected 1 KindShell atelier.tool.shell, got %#v", shells)
	}
	if diffs := terntest.NodesByRole(ops, "atelier.tool.diff"); len(diffs) != 1 || diffs[0]["k"] != tern.KindDiff {
		t.Fatalf("expected 1 KindDiff atelier.tool.diff, got %#v", diffs)
	}
	if reads := terntest.NodesByRole(ops, "atelier.tool.read"); len(reads) != 1 || reads[0]["k"] != tern.KindTool {
		t.Fatalf("expected 1 KindTool atelier.tool.read, got %#v", reads)
	}

	stops := terntest.NodesByRole(ops, "atelier.working.stop")
	if len(stops) != 1 {
		t.Fatalf("expected 1 atelier.working.stop button, got %d", len(stops))
	}
	stopID, _ := stops[0]["id"].(string)
	host.Event(`{"ev":"action","sf":"pig","id":` + mustQuoteAtelier(stopID) + `,"act":"click"}`)
	host.Sync()
	if got := host.Interrupts(); got != 1 {
		t.Fatalf("Interrupts = %d, want 1", got)
	}
	if ignored := host.IgnoredActions(); len(ignored) != 0 {
		t.Fatalf("IgnoredActions = %+v, want empty", ignored)
	}
}

func TestTernNativeApprovalFormCardClickAnswers(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	ops := host.ApplyOps(fe.Op{
		Kind:   fe.Insert,
		Region: fe.RegionMain,
		ID:     "form.1",
		Index:  0,
		Node: fe.FormCard{
			FormID: "approve-tool",
			Title:  "Approve tool call",
			Sections: []fe.FormSection{{
				Description: "Write layout.go",
				Fields: []fe.FormField{{
					ID:   "decision",
					Kind: "select",
					Options: []fe.FormOption{
						{Value: "allow", Label: "Allow"},
						{Value: "deny", Label: "Deny"},
					},
				}},
			}},
		},
	})

	cards := terntest.NodesByRole(ops, "atelier.approval")
	if len(cards) != 1 {
		t.Fatalf("expected 1 atelier.approval card, got %d", len(cards))
	}
	choices := terntest.NodesByRole(ops, "atelier.approval.choice")
	if len(choices) != 2 {
		t.Fatalf("expected 2 atelier.approval.choice buttons, got %d", len(choices))
	}
	choiceID, _ := choices[0]["id"].(string)
	host.Event(`{"ev":"action","sf":"pig","id":` + mustQuoteAtelier(choiceID) + `,"act":"atelier.pick.0"}`)
	host.Sync()

	submits := host.FormSubmits()
	if len(submits) != 1 {
		t.Fatalf("FormSubmits = %+v, want 1", submits)
	}
	if submits[0].FormID != "approve-tool" || !submits[0].Submitted || submits[0].Values["decision"] != "allow" {
		t.Fatalf("unexpected FormSubmit: %+v", submits[0])
	}
	if ignored := host.IgnoredActions(); len(ignored) != 0 {
		t.Fatalf("IgnoredActions = %+v, want empty", ignored)
	}
}

func TestTernNativeQueuedMessagesAndOverlayDismiss(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	// Queued messages from Frame.QueuedMessages render natively in the dock.
	host.ApplyFrame(fe.Frame{
		QueuedMessages: &fe.QueuedMessages{
			Steering:  []string{"check windows vet"},
			FollowUps: []string{"report metrics"},
		},
	})
	var qOps []any
	for _, f := range host.Frames() {
		if list, ok := f.Body["ops"].([]any); ok {
			qOps = append(qOps, list...)
		}
	}
	if queued := terntest.NodesByRole(qOps, "pig.queued"); len(queued) != 1 {
		t.Fatalf("expected 1 pig.queued node, got %d in %s", len(queued), mustMarshalAtelier(t, qOps))
	}
	if wire := mustMarshalAtelier(t, qOps); !strings.Contains(wire, "check windows vet") || !strings.Contains(wire, "report metrics") {
		t.Fatalf("expected queued message text in wire ops: %s", wire)
	}

	// Capturing overlay renders as native card; Close button dismisses it via Env.Act.
	ovOps := host.ApplyOps(fe.Op{
		Kind:   fe.Insert,
		Region: fe.RegionOverlay,
		ID:     "overlay.1",
		Index:  0,
		Node: fe.Overlay{
			Lines: []string{"Atelier Control Center", "Preset: balanced"},
		},
	})
	ovCards := terntest.NodesByRole(ovOps, "atelier.overlay")
	if len(ovCards) != 1 {
		t.Fatalf("expected 1 atelier.overlay card, got %d", len(ovCards))
	}
	dismissBtns := terntest.NodesByRole(ovOps, "atelier.overlay.dismiss")
	if len(dismissBtns) != 1 {
		t.Fatalf("expected 1 atelier.overlay.dismiss button, got %d", len(dismissBtns))
	}
	dismissID, _ := dismissBtns[0]["id"].(string)
	host.Event(`{"ev":"action","sf":"pig","id":` + mustQuoteAtelier(dismissID) + `,"act":"click"}`)
	host.Sync()

	actions := host.Actions()
	if len(actions) != 1 || actions[0].Node != "overlay.1" || actions[0].Kind != fe.Dismiss {
		t.Fatalf("Actions = %+v, want [{Node:overlay.1 Kind:Dismiss}]", actions)
	}
	if ignored := host.IgnoredActions(); len(ignored) != 0 {
		t.Fatalf("IgnoredActions = %+v, want empty", ignored)
	}
}

func TestTernNativeOptOutsAndNonTernFallback(t *testing.T) {
	// Outside Tern -> ANSI session directly.
	var buf bytes.Buffer
	sess, err := Frontend().Open(fe.Env{
		Out:     &buf,
		Columns: 120,
		Getenv:  func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("Open outside Tern failed: %v", err)
	}
	if _, ok := sess.(*session); !ok {
		t.Fatalf("expected *session outside Tern, got %T", sess)
	}
	_ = sess.Close()

	// PIG_ATELIER_STOCK_TUI=1 declines both native and ANSI.
	sess, err = Frontend().Open(fe.Env{
		Out:     &buf,
		Columns: 120,
		Getenv: func(k string) string {
			switch k {
			case "TERM_PROGRAM":
				return "tern"
			case "PIG_ATELIER_STOCK_TUI":
				return "1"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("Open with stock opt-out failed: %v", err)
	}
	if sess != nil {
		_ = sess.Close()
		t.Fatalf("expected nil session when PIG_ATELIER_STOCK_TUI=1, got %T", sess)
	}

	// Compaction toast maps to KindRule.
	node, ok := atelierToastMapper("t.1", fe.Toast{Level: fe.ToastInfo, Text: "Compacted 8 messages"})
	if !ok || node.K != tern.KindRule {
		t.Fatalf("expected KindRule for compaction toast, got ok=%v node=%+v", ok, node)
	}
	if _, ok := atelierToastMapper("t.2", fe.Toast{Level: fe.ToastError, Text: "Compaction failed"}); ok {
		t.Fatalf("error toast should not be mapped to KindRule")
	}

	// DockLinesMapper hides raw state lines.
	if els, ok := atelierDockLinesMapper(ternfe.DockLinesContext{
		Lines: fe.Lines{Lines: []string{atelierStatePrefix + "{}"}},
	}); !ok || len(els) != 0 {
		t.Fatalf("expected raw state dock lines to be hidden, got ok=%v len=%d", ok, len(els))
	}
}

func mustMarshalAtelier(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func mustQuoteAtelier(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
