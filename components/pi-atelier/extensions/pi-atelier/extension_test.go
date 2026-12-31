package piatelier

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func TestDefaultConfigMatchesUpstream6ebcd02(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Preset != PresetEditorial {
		t.Fatalf("expected editorial preset, got %q", cfg.Preset)
	}
	if !cfg.SegmentVisible(SegmentPerformance) {
		t.Fatal("expected performance segment (TTFT/TPS) enabled by default per commit 6ebcd0279c")
	}
	if cfg.SidebarWidth != DefaultSidebarWidth {
		t.Fatalf("expected sidebarWidth=%d, got %d", DefaultSidebarWidth, cfg.SidebarWidth)
	}
	if cfg.SidebarStyle != SidebarStyleFramed || cfg.SidebarAnchor != SidebarAnchorTop {
		t.Fatalf("unexpected sidebar defaults: style=%q anchor=%q", cfg.SidebarStyle, cfg.SidebarAnchor)
	}
	if cfg.PanelVisible("session") {
		t.Fatal("expected session panel hidden by default")
	}
	if !cfg.PanelVisible("activity") || !cfg.PanelVisible("todos") || !cfg.PanelVisible("context") || !cfg.PanelVisible("workspace") {
		t.Fatal("expected activity, todos, context, workspace panels visible by default")
	}
}

func TestConfigPersistenceAndUserOnlyIsolation(t *testing.T) {
	dir := t.TempDir()
	userPath := filepath.Join(dir, "user", ConfigFileName)
	projectPath := filepath.Join(dir, "proj", ".pi", ConfigFileName)

	cfg := DefaultConfig()
	cfg.SidebarWidth = 52
	cfg.SidebarAnchor = SidebarAnchorBottom
	cfg.SidebarStyle = SidebarStyleMinimal
	cfg.ReserveSidebarToolRows = true
	cfg.NerdFont = true
	cfg.HiddenFooterFields = []FooterFieldID{FieldCost}

	if err := SaveConfig(userPath, cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatal(err)
	}
	projectJSON := `{
		"preset": "minimal",
		"sidebarWidth": 30,
		"sidebarAnchor": "top",
		"nerdFont": false,
		"showFooter": false,
		"contextWarning": 65
	}`
	if err := os.WriteFile(projectPath, []byte(projectJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, warnings := LoadConfigFromPaths(userPath, projectPath, true)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	// Project layer may override non-user-only settings:
	if loaded.Preset != PresetMinimal {
		t.Fatalf("expected project preset override minimal, got %q", loaded.Preset)
	}
	if loaded.ContextWarning != 65 {
		t.Fatalf("expected project contextWarning=65, got %d", loaded.ContextWarning)
	}
	// User-only keys must remain from user layer:
	if loaded.SidebarWidth != 52 {
		t.Fatalf("expected user-only sidebarWidth=52 preserved, got %d", loaded.SidebarWidth)
	}
	if loaded.SidebarAnchor != SidebarAnchorBottom {
		t.Fatalf("expected user-only sidebarAnchor=bottom preserved, got %q", loaded.SidebarAnchor)
	}
	if !loaded.NerdFont || !loaded.ShowFooter {
		t.Fatal("expected user-only nerdFont and showFooter preserved")
	}
}

func TestRunActivityTrackerTimingAndTools(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	tracker := NewRunActivityTracker("/repo", func() time.Time { return now })

	tracker.StartRun()
	tracker.StartTurn(0)
	tracker.StartResponse()
	now = now.Add(250 * time.Millisecond)
	tracker.UpdateResponseEstimate(10)
	now = now.Add(1000 * time.Millisecond)
	tracker.FinishResponse(100)

	tracker.StartTool("call-1", "read", map[string]any{"path": "/repo/src/main.go"})
	now = now.Add(120 * time.Millisecond)
	tracker.FinishTool("call-1", "read", false)

	tracker.StartTool("call-2", "bash", map[string]any{"command": "go test ./..."})
	now = now.Add(80 * time.Millisecond)
	tracker.FinishTool("call-2", "bash", true)

	tracker.Settle()
	snap := tracker.Snapshot()

	if snap.Phase != PhaseSettled {
		t.Fatalf("expected settled phase, got %q", snap.Phase)
	}
	if snap.Performance == nil || snap.Performance.TTFTMs != 250 || !snap.Performance.HasTPS {
		t.Fatalf("unexpected performance: %+v", snap.Performance)
	}
	if snap.CompletedCount != 1 || snap.FailedCount != 1 {
		t.Fatalf("expected 1 completed, 1 failed; got %d / %d", snap.CompletedCount, snap.FailedCount)
	}
	if len(snap.RecentTools) != 2 || snap.RecentTools[0].Name != "bash" || snap.RecentTools[1].Summary != "src/main.go" {
		t.Fatalf("unexpected recent tools: %+v", snap.RecentTools)
	}
	if !snap.IsCompletionGlowing(now.Add(1 * time.Second)) {
		t.Fatal("expected completion glow within 3s")
	}
	if snap.IsCompletionGlowing(now.Add(4 * time.Second)) {
		t.Fatal("expected completion glow expired after 3s")
	}
}

func TestParseWorkspacePulse(t *testing.T) {
	porcelain := strings.Join([]string{
		" M src/main.go",
		"?? notes.txt",
		"UU conflict.go",
	}, "\n")
	numstat := "12\t3\tsrc/main.go\n"
	pulse := ParseWorkspacePulse("main", porcelain, numstat)
	if pulse.Status != PulseConflict || !pulse.Dirty {
		t.Fatalf("expected conflict + dirty, got %+v", pulse)
	}
	if pulse.Conflicts != 1 || pulse.LinesAdded != 12 || pulse.LinesRemoved != 3 || pulse.UntrackedFiles != 1 {
		t.Fatalf("unexpected pulse counts: %+v", pulse)
	}
	if len(pulse.Files) != 3 || pulse.Files[0].Status != FileStatusConflict {
		t.Fatalf("expected conflict file sorted first, got %+v", pulse.Files)
	}
}

func TestTodosFromDetails(t *testing.T) {
	classic, ok := TodosFromDetails(map[string]any{
		"todos": []any{
			map[string]any{"id": 1.0, "text": "Write tests\x1b[31m", "done": false},
			map[string]any{"id": 2.0, "text": "Ship", "done": true},
		},
	})
	if !ok || len(classic) != 2 || classic[0].Text != "Write tests" || classic[1].Status != TodoCompleted {
		t.Fatalf("unexpected classic todos: %+v", classic)
	}

	tasks, ok := TodosFromDetails(map[string]any{
		"tasks": []any{
			map[string]any{"id": 1.0, "subject": "Port config", "status": "in_progress"},
		},
	})
	if !ok || len(tasks) != 1 || tasks[0].Status != TodoInProgress {
		t.Fatalf("unexpected task todos: %+v", tasks)
	}
}

func TestSanitizeInlineStripsControlAndANSI(t *testing.T) {
	got := SanitizeInline("\x1b[31mhello\x1b[0m\t\r\nworld\x07\x1b]0;title\x07!")
	if got != "hello world !" {
		t.Fatalf("unexpected sanitized string: %q", got)
	}
}

func TestCompletionNotifierDeduplicatesAndRespectsPlatform(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	done := make(chan struct{}, 2)
	notifier := NewCompletionNotifier(
		func() bool { return true },
		"darwin",
		func(_ context.Context, name string, args []string, _ []string) error {
			mu.Lock()
			calls = append(calls, name+" "+strings.Join(args, " "))
			mu.Unlock()
			done <- struct{}{}
			return nil
		},
	)

	notifier.RunStarted()
	notifier.TurnSettled(CompletionNotification{ProjectName: "pig-atelier", CompletedToolCount: 2})
	notifier.TurnSettled(CompletionNotification{ProjectName: "pig-atelier", CompletedToolCount: 2})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for notification")
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "osascript ") {
		t.Fatalf("expected 1 osascript call, got %v", calls)
	}
}

func TestInspectWorkspacePulseNotRepo(t *testing.T) {
	pulse := InspectWorkspacePulse(context.Background(), "/tmp/not-a-repo", func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", errors.New("not a git repository")
	})
	if pulse.Status != PulseNotRepo {
		t.Fatalf("expected PulseNotRepo, got %q", pulse.Status)
	}
}

func TestPublishedStateJSONRoundTrip(t *testing.T) {
	rt := NewRuntime(filepath.Join(t.TempDir(), ConfigFileName), time.Now, nil, nil)
	snap := rt.Snapshot()
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var decoded PublishedState
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if decoded.Config.Preset != PresetEditorial || !decoded.SidebarVisible {
		t.Fatalf("unexpected decoded state: %+v", decoded)
	}
}

func TestSettingsWorkspaceOverlayNavigationToggleAndPersistence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), ConfigFileName)
	rt := NewRuntime(cfgPath, time.Now, nil, nil)
	ws := NewSettingsWorkspaceOverlay(rt, nil, "general")

	lines := ws.Render(72)
	if len(lines) < 12 {
		t.Fatalf("expected rendered workspace modal >= 12 rows, got %d", len(lines))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Pi Atelier") || !strings.Contains(joined, "1:General") || !strings.Contains(joined, "3:Sidebar") {
		t.Fatalf("missing expected workspace header/tabs:\n%s", joined)
	}

	// Switch to Sidebar tab via '3', move down to Style (index 2), toggle with Enter.
	res, err := ws.HandleInput("3")
	if err != nil || res.Done {
		t.Fatalf("tab switch failed: %+v %v", res, err)
	}
	_, _ = ws.HandleInput("\x1b[B") // -> Sidebar mode
	_, _ = ws.HandleInput("\x1b[B") // -> Style
	before := rt.Snapshot().Config.SidebarStyle
	_, _ = ws.HandleInput("\r") // toggle framed <-> minimal

	wantStyle := SidebarStyleMinimal
	if before == SidebarStyleMinimal {
		wantStyle = SidebarStyleFramed
	}
	snap := rt.Snapshot()
	if snap.Config.SidebarStyle != wantStyle {
		t.Fatalf("expected SidebarStyle=%q after Enter toggle (from %q), got %q", wantStyle, before, snap.Config.SidebarStyle)
	}
	loaded, warns := LoadConfigFromPaths(cfgPath, "", false)
	if len(warns) > 0 || loaded.SidebarStyle != wantStyle {
		t.Fatalf("expected persisted SidebarStyle=%q, got %+v warns=%v", wantStyle, loaded, warns)
	}

	// Esc closes cleanly.
	res, err = ws.HandleInput("\x1b")
	if err != nil || !res.Done {
		t.Fatalf("expected Esc to close workspace, got %+v %v", res, err)
	}
}

func TestSettingsWorkspaceDoesNotWipeMalformedConfigAndHandlesSidebarToggle(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), ConfigFileName)
	broken := "{ not valid json // keep me"
	if err := os.WriteFile(cfgPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(cfgPath, time.Now, nil, nil)
	ws := NewSettingsWorkspaceOverlay(rt, nil, "general")
	// Toggle NerdFont in General tab; malformed file must NOT be wiped.
	_, _ = ws.HandleInput("\r")
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != broken {
		t.Fatalf("malformed pi-atelier.json was overwritten! got=%q", string(got))
	}
	// SaveUserConfigPatch must return an error on malformed JSON instead of wiping.
	if err := SaveUserConfigPatch(cfgPath, map[string]any{"nerdFont": true}); err == nil {
		t.Fatal("expected SaveUserConfigPatch to fail on malformed JSON")
	}
}

func TestCompact60x18OverlaysKeepBordersAndResetFeedbackChecksDirty(t *testing.T) {
	rt := NewRuntime(filepath.Join(t.TempDir(), ConfigFileName), time.Now, nil, nil)

	// Settings workspace at 60x18 must stay <= 18 rows and preserve both ╭─ and ╰─ borders.
	ws := NewSettingsWorkspaceOverlay(rt, nil, "sidebar")
	ws.SetHeightProvider(func() int { return 18 })
	wsLines := ws.Render(60)
	if len(wsLines) > 18 {
		t.Fatalf("expected SettingsWorkspaceOverlay <= 18 rows at 60x18, got %d", len(wsLines))
	}
	if !strings.Contains(wsLines[0], "╭") || !strings.Contains(wsLines[len(wsLines)-1], "╰") {
		t.Fatalf("expected SettingsWorkspaceOverlay top and bottom borders preserved:\nfirst=%q\nlast=%q", wsLines[0], wsLines[len(wsLines)-1])
	}

	// Pressing 'd' when panels are already at defaults must NOT say "press s to save".
	_, _ = ws.HandleInput("d")
	if ws.feedback == nil || strings.Contains(ws.feedback.message, "press s to save") || !strings.Contains(ws.feedback.message, "already at defaults") {
		t.Fatalf("unexpected reset feedback when already at defaults: %+v", ws.feedback)
	}

	// Control Center clamped at 60x18 must stay <= 18 rows and preserve both ╭─ and ╰─ borders.
	cc := NewControlCenterOverlay(rt, sdk.Context{})
	cc.SetHeightProvider(func() int { return 18 })
	ccLines := cc.Render(60)
	if len(ccLines) == 0 || len(ccLines) > 18 {
		t.Fatalf("expected ControlCenterOverlay 1..18 rows at 60x18, got %d", len(ccLines))
	}
	if !strings.Contains(ccLines[0], "╭") || !strings.Contains(ccLines[len(ccLines)-1], "╰") {
		t.Fatalf("expected ControlCenterOverlay borders intact:\nfirst=%q\nlast=%q", ccLines[0], ccLines[len(ccLines)-1])
	}
}

func TestSidebarMetersConfigUserOnlyAndWorkspaceToggle(t *testing.T) {
	dir := t.TempDir()
	userCfg := filepath.Join(dir, "user.json")
	projCfg := filepath.Join(dir, "project.json")

	// Default is classic.
	if got := DefaultConfig().SidebarMeters; got != SidebarMetersClassic {
		t.Fatalf("DefaultConfig().SidebarMeters = %q, want classic", got)
	}

	// Project config cannot override user-only sidebarMeters.
	if err := os.WriteFile(userCfg, []byte(`{"sidebarMeters":"classic"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projCfg, []byte(`{"sidebarMeters":"gradient"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, warns := LoadConfigFromPaths(userCfg, projCfg, true)
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	if loaded.SidebarMeters != SidebarMetersClassic {
		t.Fatalf("project layer overrode user-only sidebarMeters: got %q, want classic", loaded.SidebarMeters)
	}

	// Invalid value warns and falls back to classic.
	if err := os.WriteFile(userCfg, []byte(`{"sidebarMeters":"neon"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, warns = LoadConfigFromPaths(userCfg, "", false)
	if loaded.SidebarMeters != SidebarMetersClassic {
		t.Fatalf("invalid sidebarMeters = %q, want classic fallback", loaded.SidebarMeters)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "sidebarMeters") {
		t.Fatalf("expected warning for invalid sidebarMeters, got %v", warns)
	}

	// Settings Workspace Sidebar -> Meters toggles classic <-> gradient and persists.
	wsCfg := filepath.Join(dir, "ws.json")
	rt := NewRuntime(wsCfg, time.Now, nil, nil)
	ws := NewSettingsWorkspaceOverlay(rt, nil, "sidebar")
	_, _ = ws.HandleInput("\x1b[B") // -> Width
	_, _ = ws.HandleInput("\x1b[B") // -> Style
	_, _ = ws.HandleInput("\x1b[B") // -> Meters
	_, _ = ws.HandleInput("\r")     // toggle classic -> gradient

	if got := rt.Snapshot().Config.SidebarMeters; got != SidebarMetersGradient {
		t.Fatalf("SidebarMeters after Enter = %q, want gradient", got)
	}
	persisted, warns := LoadConfigFromPaths(wsCfg, "", false)
	if len(warns) > 0 || persisted.SidebarMeters != SidebarMetersGradient {
		t.Fatalf("persisted SidebarMeters = %q (warns=%v), want gradient", persisted.SidebarMeters, warns)
	}
}

func TestInspectWorkspacePulseKnownRootBranchOIDAndFallback(t *testing.T) {
	repo := t.TempDir()
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	type gitCall struct {
		cwd  string
		args []string
	}
	var calls []gitCall
	run := func(_ context.Context, cwd string, args ...string) (string, error) {
		calls = append(calls, gitCall{cwd: cwd, args: append([]string(nil), args...)})
		trimmed := args
		if len(trimmed) > 0 && trimmed[0] == "--no-optional-locks" {
			trimmed = trimmed[1:]
		}
		switch {
		case len(trimmed) >= 2 && trimmed[0] == "status":
			return "# branch.oid 0123456789abcdef\x00# branch.head feat/test\x00" +
				"1 M. N... 100644 100644 100644 1111111 2222222 src.go\x00? new.txt\x00", nil
		case len(trimmed) >= 2 && trimmed[0] == "diff":
			return "3\t1\tsrc.go\x00", nil
		default:
			return "", errors.New("unexpected git invocation: " + strings.Join(args, " "))
		}
	}
	inspection := InspectWorkspacePulseWithRoot(context.Background(), sub, repo, run)
	if inspection.Root != repo {
		t.Fatalf("Root = %q, want %q", inspection.Root, repo)
	}
	pulse := inspection.Pulse
	if pulse.Status != PulseChanged || pulse.Branch != "feat/test" {
		t.Fatalf("unexpected pulse: %+v", pulse)
	}
	if pulse.TrackedFiles != 1 || pulse.UntrackedFiles != 1 || pulse.LinesAdded != 3 || pulse.LinesRemoved != 1 {
		t.Fatalf("unexpected pulse counts: %+v", pulse)
	}
	if len(pulse.Files) != 2 || pulse.Files[0].Path != "src.go" || pulse.Files[0].Status != FileStatusModified || pulse.Files[1].Status != FileStatusNew {
		t.Fatalf("unexpected changed files: %+v", pulse.Files)
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 git calls (status + diff), got %d: %+v", len(calls), calls)
	}
	if calls[0].cwd != repo || !strings.HasPrefix(strings.Join(calls[0].args, " "), "--no-optional-locks status --porcelain=v2") {
		t.Fatalf("unexpected status call: %+v", calls[0])
	}
	if !strings.Contains(strings.Join(calls[1].args, " "), "diff --numstat -z --find-renames 0123456789abcdef --") {
		t.Fatalf("diff did not reuse # branch.oid baseline: %+v", calls[1])
	}

	// A nested .git marker invalidates knownRoot and forces rediscovery.
	if err := os.Mkdir(filepath.Join(sub, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var nestedCalls []gitCall
	nestedRun := func(_ context.Context, cwd string, args ...string) (string, error) {
		nestedCalls = append(nestedCalls, gitCall{cwd: cwd, args: append([]string(nil), args...)})
		trimmed := args
		if len(trimmed) > 0 && trimmed[0] == "--no-optional-locks" {
			trimmed = trimmed[1:]
		}
		switch {
		case len(trimmed) >= 2 && trimmed[0] == "rev-parse" && trimmed[1] == "--show-toplevel":
			return sub + "\n", nil
		case len(trimmed) >= 2 && trimmed[0] == "status":
			return "# branch.oid fedcba9876543210\x00# branch.head nested\x00", nil
		default:
			return "", errors.New("unexpected git invocation: " + strings.Join(args, " "))
		}
	}
	nestedInspection := InspectWorkspacePulseWithRoot(context.Background(), sub, repo, nestedRun)
	if nestedInspection.Root != sub || nestedInspection.Pulse.Branch != "nested" {
		t.Fatalf("nested inspection = %+v", nestedInspection)
	}
	if len(nestedCalls) != 2 || nestedCalls[0].args[0] != "rev-parse" {
		t.Fatalf("expected rediscovery via rev-parse, got %+v", nestedCalls)
	}

	// An unborn repository diffs against Git's empty tree instead of rev-parse HEAD^{tree}.
	unbornRepo := t.TempDir()
	if err := os.Mkdir(filepath.Join(unbornRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var unbornDiff string
	unbornRun := func(_ context.Context, _ string, args ...string) (string, error) {
		trimmed := args
		if len(trimmed) > 0 && trimmed[0] == "--no-optional-locks" {
			trimmed = trimmed[1:]
		}
		switch {
		case len(trimmed) >= 2 && trimmed[0] == "status":
			return "# branch.oid (initial)\x00# branch.head main\x00" +
				"1 A. N... 000000 100644 100644 0000000 1111111 added.txt\x00", nil
		case len(trimmed) >= 2 && trimmed[0] == "diff":
			unbornDiff = strings.Join(trimmed, " ")
			return "5\t0\tadded.txt\x00", nil
		default:
			return "", errors.New("unexpected git invocation: " + strings.Join(args, " "))
		}
	}
	unborn := InspectWorkspacePulseWithRoot(context.Background(), unbornRepo, unbornRepo, unbornRun)
	if unborn.Pulse.LinesAdded != 5 || !strings.Contains(unbornDiff, emptyTreeHash) {
		t.Fatalf("expected empty-tree baseline, got pulse=%+v diff=%q", unborn.Pulse, unbornDiff)
	}
}

func TestIsReadOnlyPulseTool(t *testing.T) {
	for _, name := range []string{"read", "grep", "find", "ls", "todo"} {
		if !isReadOnlyPulseTool(name) {
			t.Fatalf("%q should skip mid-turn pulse refresh", name)
		}
	}
	for _, name := range []string{"bash", "edit", "write", "subagent", ""} {
		if isReadOnlyPulseTool(name) {
			t.Fatalf("%q must refresh the workspace pulse", name)
		}
	}
}

func TestRunActivityResponseEstimateSamplingAndRevision(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	tracker := NewRunActivityTracker("/repo", func() time.Time { return now })
	tracker.StartRun()
	tracker.StartResponse()
	if !tracker.ShouldSampleResponseEstimate() {
		t.Fatal("expected the first streamed chunk to sample")
	}
	startRevision := tracker.Revision()
	now = now.Add(250 * time.Millisecond)
	tracker.UpdateResponseEstimate(10)
	if tracker.Revision() <= startRevision {
		t.Fatal("expected revision to advance on first token")
	}
	if perf := tracker.Performance(); perf == nil || perf.TTFTMs != 250 || !perf.Estimated {
		t.Fatalf("unexpected TTFT performance: %+v", perf)
	}
	now = now.Add(200 * time.Millisecond)
	if tracker.ShouldSampleResponseEstimate() {
		t.Fatal("expected no sampling inside the 500ms generation window")
	}
	now = now.Add(300 * time.Millisecond)
	if !tracker.ShouldSampleResponseEstimate() {
		t.Fatal("expected sampling once the 500ms window elapsed")
	}
	tracker.UpdateResponseEstimate(30)
	perf := tracker.Performance()
	if perf == nil || !perf.HasTPS || perf.TokensPerSecond != 40 {
		t.Fatalf("unexpected TPS performance: %+v", perf)
	}
	now = now.Add(199 * time.Millisecond)
	if tracker.ShouldSampleResponseEstimate() {
		t.Fatal("expected sampling to be throttled within 200ms")
	}
	now = now.Add(1 * time.Millisecond)
	if !tracker.ShouldSampleResponseEstimate() {
		t.Fatal("expected sampling to resume after 200ms")
	}
	beforeFinish := tracker.Revision()
	tracker.FinishResponse(100)
	if tracker.Revision() <= beforeFinish {
		t.Fatal("expected revision to advance on finish")
	}
	if tracker.ShouldSampleResponseEstimate() {
		t.Fatal("expected no sampling after response finished")
	}
	if perf := tracker.Performance(); perf == nil || !perf.HasTPS || perf.TokensPerSecond <= 0 {
		t.Fatalf("unexpected finished performance: %+v", perf)
	}
}

func TestSanitizeInlinePlainASCIIFastPathAndTruncateASCII(t *testing.T) {
	plain := "plain ascii message"
	if got := SanitizeInline(plain); got != plain {
		t.Fatalf("SanitizeInline(%q) = %q, want unchanged", plain, got)
	}
	if got := SanitizeInline("  spaced   text  "); got != "spaced text" {
		t.Fatalf("SanitizeInline collapse = %q", got)
	}
	if got := TruncateRunes("abcdef", 4); got != "abc…" {
		t.Fatalf("TruncateRunes ASCII = %q", got)
	}
	if got := TruncateRunes("abc", 4); got != "abc" {
		t.Fatalf("TruncateRunes short = %q", got)
	}
	if got := TruncateRunes("héllo", 3); got != "hé…" {
		t.Fatalf("TruncateRunes UTF-8 = %q", got)
	}
}
