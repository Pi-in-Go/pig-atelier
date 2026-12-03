package piatelier

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func msgEntry(role string, content any, extra ...map[string]any) map[string]any {
	msg := map[string]any{
		"role":    role,
		"content": content,
	}
	for _, m := range extra {
		for k, v := range m {
			msg[k] = v
		}
	}
	return map[string]any{
		"type":    "message",
		"message": msg,
	}
}

func customEntry(customType string, data map[string]any) map[string]any {
	return map[string]any{
		"type":       "custom",
		"customType": customType,
		"data":       data,
	}
}

func TestParseRecapReply(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantGoal   string
		wantStatus string
		wantOK     bool
	}{
		{
			name:       "standard about and stopped",
			raw:        "About: Sidebar subagent cost panel.\nStopped: Wired state snapshot; tests pending",
			wantGoal:   "Sidebar subagent cost panel",
			wantStatus: "Wired state snapshot; tests pending",
			wantOK:     true,
		},
		{
			name:       "goal and status markdown formatted",
			raw:        "- **Goal**: \"Fix recap runner cancellation!\"\n- **Status**: `Waiting for review`",
			wantGoal:   "Fix recap runner cancellation",
			wantStatus: "Waiting for review",
			wantOK:     true,
		},
		{
			name:       "unknown goal suppressed",
			raw:        "About: unknown\nStopped: Asked user which file to edit",
			wantGoal:   "",
			wantStatus: "Asked user which file to edit",
			wantOK:     true,
		},
		{
			name:       "status only for GoalRequestNone",
			raw:        "Stopped: All unit tests passing",
			wantGoal:   "",
			wantStatus: "All unit tests passing",
			wantOK:     true,
		},
		{
			name:       "json reply",
			raw:        `{"goal":"Session recap runner","status":"Ready for integration"}`,
			wantGoal:   "Session recap runner",
			wantStatus: "Ready for integration",
			wantOK:     true,
		},
		{
			name:       "fenced json reply with unknown goal",
			raw:        "```json\n{\"about\":\"N/A\",\"stopped\":\"Clarifying requirements\"}\n```",
			wantGoal:   "",
			wantStatus: "Clarifying requirements",
			wantOK:     true,
		},
		{
			name:   "missing status rejected",
			raw:    "About: Some goal without status",
			wantOK: false,
		},
		{
			name:   "empty rejected",
			raw:    "   \n  ",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			goal, status, ok := ParseRecapReply(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("ParseRecapReply(%q) ok=%v, want %v", tc.raw, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if goal != tc.wantGoal || status != tc.wantStatus {
				t.Fatalf("ParseRecapReply(%q) = (%q, %q), want (%q, %q)", tc.raw, goal, status, tc.wantGoal, tc.wantStatus)
			}
		})
	}
}

func TestBuildRecapTranscript(t *testing.T) {
	branch := []map[string]any{
		msgEntry("user", "Implement the session recap runner"),
		msgEntry("assistant", []any{
			map[string]any{"type": "text", "text": "Reading upstream files."},
			map[string]any{"type": "toolCall", "name": "read"},
			map[string]any{"type": "toolCall", "name": "read"},
			map[string]any{"type": "toolCall", "name": "edit"},
		}),
		msgEntry("toolResult", "huge tool output that must be omitted", map[string]any{"toolName": "read"}),
		msgEntry("assistant", []any{
			map[string]any{"type": "text", "text": "Finished writing the runner."},
		}),
	}

	got := BuildRecapTranscript(branch, 12_000)
	if !strings.Contains(got, "User: Implement the session recap runner") {
		t.Fatalf("missing opening user line: %q", got)
	}
	if !strings.Contains(got, "Assistant used: read, edit") {
		t.Fatalf("expected deduplicated tool names, got: %q", got)
	}
	if strings.Contains(got, "huge tool output") {
		t.Fatalf("toolResult output must not appear in transcript: %q", got)
	}
	if !strings.Contains(got, "Assistant: Finished writing the runner.") {
		t.Fatalf("missing final assistant line: %q", got)
	}

	// Verify middle truncation inserts gap marker when budget is tight.
	longBranch := []map[string]any{
		msgEntry("user", "Opening request"),
		msgEntry("assistant", strings.Repeat("a", 80)),
		msgEntry("assistant", strings.Repeat("b", 80)),
		msgEntry("assistant", "Final status line"),
	}
	tight := BuildRecapTranscript(longBranch, 80)
	if !strings.HasPrefix(tight, "User: Opening request") {
		t.Fatalf("tight transcript should keep opening request, got %q", tight)
	}
	if !strings.Contains(tight, "[…]") {
		t.Fatalf("tight transcript should include gap marker, got %q", tight)
	}
	if !strings.HasSuffix(tight, "Assistant: Final status line") {
		t.Fatalf("tight transcript should keep tail, got %q", tight)
	}
}

func TestNeedsRecap(t *testing.T) {
	if NeedsRecap(nil) {
		t.Fatal("empty branch should not need recap")
	}
	if NeedsRecap([]map[string]any{msgEntry("user", "hello")}) {
		t.Fatal("branch without assistant reply should not need recap")
	}

	// Aborted/error final assistant turn should not trigger recap.
	aborted := []map[string]any{
		msgEntry("user", "hi"),
		msgEntry("assistant", []any{map[string]any{"type": "text", "text": "partial"}}, map[string]any{"stopReason": "aborted"}),
	}
	if NeedsRecap(aborted) {
		t.Fatal("aborted assistant turn should not need recap")
	}

	// Normal assistant reply needs recap.
	normal := []map[string]any{
		msgEntry("user", "hi"),
		msgEntry("assistant", []any{map[string]any{"type": "text", "text": "Done implementing."}}, map[string]any{"stopReason": "stop"}),
	}
	if !NeedsRecap(normal) {
		t.Fatal("finished assistant reply without recap should need recap")
	}

	// Recap after latest reply means no recap needed.
	covered := append(append([]map[string]any{}, normal...), customEntry(SessionRecapEntry, map[string]any{
		"about":  "Implement feature",
		"status": "Done implementing",
	}))
	if NeedsRecap(covered) {
		t.Fatal("branch with recap after latest reply should not need recap")
	}

	// Another reply after recap needs a new recap.
	newerReply := append(covered, msgEntry("assistant", []any{map[string]any{"type": "text", "text": "Added tests."}}, map[string]any{"stopReason": "stop"}))
	if !NeedsRecap(newerReply) {
		t.Fatal("branch with new reply after recap should need recap")
	}
}

func TestGoalRequestFor(t *testing.T) {
	if got := GoalRequestFor(nil); got.Kind != GoalRequestInitial {
		t.Fatalf("empty branch: got %+v, want initial", got)
	}

	// Manual goal -> none.
	manual := []map[string]any{
		customEntry(SessionGoalEntry, map[string]any{"text": "User goal"}),
	}
	if got := GoalRequestFor(manual); got.Kind != GoalRequestNone {
		t.Fatalf("manual goal: got %+v, want none", got)
	}

	// Generated goal -> none.
	generated := []map[string]any{
		customEntry(SessionRecapEntry, map[string]any{"about": "Generated goal", "status": "In progress"}),
	}
	if got := GoalRequestFor(generated); got.Kind != GoalRequestNone {
		t.Fatalf("generated goal: got %+v, want none", got)
	}

	// Regenerate discards generated goal and asks to regenerate with previous.
	regen := append(generated, customEntry(SessionGoalEntry, map[string]any{"text": nil, "regenerate": true}))
	got := GoalRequestFor(regen)
	if got.Kind != GoalRequestRegenerate || got.Previous != "Generated goal" {
		t.Fatalf("regenerate: got %+v, want regenerate with previous 'Generated goal'", got)
	}

	// Once a new recap writes an about after regenerate, goal is none again.
	afterRegen := append(regen, customEntry(SessionRecapEntry, map[string]any{"about": "New goal", "status": "Ready"}))
	if got := GoalRequestFor(afterRegen); got.Kind != GoalRequestNone {
		t.Fatalf("after regenerate recap: got %+v, want none", got)
	}
}

func TestRecapRunnerRequestSavesEntry(t *testing.T) {
	branch := []map[string]any{
		msgEntry("user", "Port session recap runner"),
		msgEntry("assistant", []any{map[string]any{"type": "text", "text": "Ported runner and tests."}}, map[string]any{"stopReason": "stop"}),
	}

	savedCh := make(chan StoredRecapEntry, 1)
	var stateChanges atomic.Int32
	var gotReq RecapCompletionRequest

	runner := NewRecapRunner(RecapRunnerOptions{
		Save: func(entry StoredRecapEntry) {
			savedCh <- entry
		},
		IsCurrent:     func() bool { return true },
		OnStateChange: func() { stateChanges.Add(1) },
		Complete: func(ctx context.Context, req RecapCompletionRequest) (*RecapCompletionResult, error) {
			gotReq = req
			return &RecapCompletionResult{
				Text:       "About: Port session recap runner\nStopped: Runner and tests ready",
				StopReason: "stop",
				ModelLabel: "anthropic/claude-haiku-4-5",
				Usage:      &RecapUsage{Input: 200, Output: 24, Cost: 0.0005},
			}, nil
		},
	})

	runner.Request(RecapRunRequest{
		Branch:       branch,
		ModelSetting: "anthropic/claude-haiku-4-5",
	})

	select {
	case entry := <-savedCh:
		if entry.About != "Port session recap runner" {
			t.Fatalf("unexpected about: %q", entry.About)
		}
		if entry.Status != "Runner and tests ready" {
			t.Fatalf("unexpected status: %q", entry.Status)
		}
		if entry.Model != "anthropic/claude-haiku-4-5" || entry.Mode != "transcript" {
			t.Fatalf("unexpected model/mode: %+v", entry)
		}
		if entry.Usage == nil || entry.Usage.Input != 200 || entry.Usage.Cost != 0.0005 {
			t.Fatalf("unexpected usage: %+v", entry.Usage)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SavedRecapEntry")
	}

	if !strings.Contains(gotReq.UserMessage, "<transcript>") {
		t.Fatalf("expected fenced transcript in UserMessage, got %q", gotReq.UserMessage)
	}
	if !strings.Contains(gotReq.SystemPrompt, "About:") {
		t.Fatalf("expected initial goal prompt in SystemPrompt, got %q", gotReq.SystemPrompt)
	}

	deadline := time.Now().Add(time.Second)
	for runner.IsRunning() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if runner.IsRunning() {
		t.Fatal("runner should not be running after completion")
	}
	if stateChanges.Load() < 2 {
		t.Fatalf("expected at least 2 state changes (start + finish), got %d", stateChanges.Load())
	}
}

func TestRecapRunnerCancellationAndSingleFlight(t *testing.T) {
	branch := []map[string]any{
		msgEntry("user", "Build feature"),
		msgEntry("assistant", []any{map[string]any{"type": "text", "text": "Working on it."}}, map[string]any{"stopReason": "stop"}),
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var saved atomic.Int32

	runner := NewRecapRunner(RecapRunnerOptions{
		Save: func(entry StoredRecapEntry) {
			saved.Add(1)
		},
		IsCurrent: func() bool { return true },
		Complete: func(ctx context.Context, req RecapCompletionRequest) (*RecapCompletionResult, error) {
			if calls.Add(1) == 1 {
				close(started)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return &RecapCompletionResult{
					Text:       "About: Build feature\nStopped: Done",
					StopReason: "stop",
				}, nil
			}
		},
	})

	runner.Request(RecapRunRequest{Branch: branch})
	<-started

	if !runner.IsRunning() {
		t.Fatal("expected runner to be running")
	}
	// Second concurrent Request must be ignored (single-flight).
	runner.Request(RecapRunRequest{Branch: branch})
	if calls.Load() != 1 {
		t.Fatalf("expected single-flight 1 call, got %d", calls.Load())
	}

	// Cancel must immediately clear IsRunning and prevent Save.
	runner.Cancel()
	if runner.IsRunning() {
		t.Fatal("expected IsRunning=false immediately after Cancel")
	}
	close(release)
	time.Sleep(25 * time.Millisecond)

	if saved.Load() != 0 {
		t.Fatalf("cancelled run must not save entry, got %d saves", saved.Load())
	}
}

func TestRecapRunnerIsCurrentGuardAndWarningDedup(t *testing.T) {
	branch := []map[string]any{
		msgEntry("user", "Debug issue"),
		msgEntry("assistant", []any{map[string]any{"type": "text", "text": "Investigated."}}, map[string]any{"stopReason": "stop"}),
	}

	// 1) Stale IsCurrent() prevents Save.
	done := make(chan struct{})
	var saved atomic.Int32
	runner := NewRecapRunner(RecapRunnerOptions{
		Save:      func(entry StoredRecapEntry) { saved.Add(1) },
		IsCurrent: func() bool { return false },
		OnStateChange: func() {
			select {
			case done <- struct{}{}:
			default:
			}
		},
		Complete: func(ctx context.Context, req RecapCompletionRequest) (*RecapCompletionResult, error) {
			return &RecapCompletionResult{Text: "About: Debug\nStopped: Done", StopReason: "stop"}, nil
		},
	})
	runner.Request(RecapRunRequest{Branch: branch})
	deadline := time.Now().Add(time.Second)
	for runner.IsRunning() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if saved.Load() != 0 {
		t.Fatalf("stale run must not save, got %d", saved.Load())
	}

	// 2) Provider error warning is deduplicated and human-readable.
	var mu sync.Mutex
	var warnings []string
	errRunner := NewRecapRunner(RecapRunnerOptions{
		OnWarning: func(msg string) {
			mu.Lock()
			warnings = append(warnings, msg)
			mu.Unlock()
		},
		Complete: func(ctx context.Context, req RecapCompletionRequest) (*RecapCompletionResult, error) {
			return nil, errors.New(`{"error":{"message":"rate limit exceeded","code":429}}`)
		},
	})
	for range 2 {
		errRunner.Request(RecapRunRequest{Branch: branch})
		deadline := time.Now().Add(time.Second)
		for errRunner.IsRunning() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 1 {
		t.Fatalf("expected 1 deduplicated warning, got %d: %v", len(warnings), warnings)
	}
	if !strings.Contains(warnings[0], "rate limit exceeded") || !strings.Contains(warnings[0], "429") {
		t.Fatalf("expected readable error with code, got %q", warnings[0])
	}
}
