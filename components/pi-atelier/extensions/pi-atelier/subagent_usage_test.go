package piatelier

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func TestReadSubagentCostHistoryDedupMonotonicCorruptAndSort(t *testing.T) {
	dir := t.TempDir()
	runADir := filepath.Join(dir, "run-a")
	runBDir := filepath.Join(dir, "run-b")
	missingDir := filepath.Join(dir, "missing")
	if err := os.MkdirAll(runADir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runBDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// run-a: two valid events, one mirrored duplicate, one non-monotonic regression,
	// one trailing incomplete line (ignored), and one unrelated event.
	eventsA := strings.Join([]string{
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run-a","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":1500,"message":{"role":"assistant","timestamp":1490,"usage":{"cost":{"total":0.02}}}}`,
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run-a","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":1500,"message":{"role":"assistant","timestamp":1490,"usage":{"cost":{"total":0.02}}}}`,
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run-a","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":2500,"message":{"role":"assistant","timestamp":2490,"usage":{"cost":{"total":0.03}}}}`,
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run-a","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":2000,"message":{"role":"assistant","timestamp":1990,"usage":{"cost":{"total":0.01}}}}`,
		`{"type":"message_end","subagentSource":"parent","subagentRunId":"run-a","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":3000,"message":{"role":"assistant","timestamp":2990,"usage":{"cost":{"total":0.99}}}}`,
		`{"incomplete_trailing_line":true`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(runADir, "events.jsonl"), []byte(eventsA), 0o600); err != nil {
		t.Fatal(err)
	}

	// run-b: earlier startedAt, includes a corrupt JSON line -> marks partial.
	eventsB := strings.Join([]string{
		`not-json`,
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run-b","subagentStepIndex":0,"subagentAgent":"coder","observedAt":900,"message":{"role":"assistant","timestamp":890,"usage":{"cost":{"total":0.05}}}}`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(runBDir, "events.jsonl"), []byte(eventsB), 0o600); err != nil {
		t.Fatal(err)
	}

	sources := []SubagentCostSource{
		{
			RunID:        "run-a",
			Directory:    runADir,
			StartedAt:    1000,
			HasStartedAt: true,
			Steps:        []SubagentCostStep{{Agent: "researcher"}},
		},
		{
			RunID:        "run-b",
			Directory:    runBDir,
			StartedAt:    500,
			HasStartedAt: true,
			Steps:        []SubagentCostStep{{Agent: "coder"}},
		},
		{
			RunID:        "run-missing",
			Directory:    missingDir,
			StartedAt:    2000,
			HasStartedAt: true,
			Steps:        []SubagentCostStep{{Agent: "ghost"}},
		},
	}

	series, unavailable := ReadSubagentCostHistory(context.Background(), sources)
	if unavailable != 1 {
		t.Fatalf("expected unavailable=1 for missing events.jsonl, got %d", unavailable)
	}
	if len(series) != 2 {
		t.Fatalf("expected 2 series, got %d", len(series))
	}

	// Sorted by (StartedAt, ID): run-b (500) before run-a (1000).
	if series[0].ID != "run-b:0" || series[1].ID != "run-a:0" {
		t.Fatalf("unexpected sort order: %q, %q", series[0].ID, series[1].ID)
	}
	if !series[0].Partial {
		t.Fatal("expected run-b marked partial due to corrupt JSON line")
	}
	if len(series[0].Points) != 2 || math.Abs(series[0].Points[1].Cost-0.05) > 1e-9 {
		t.Fatalf("unexpected run-b points: %+v", series[0].Points)
	}

	// run-a: baseline + 2 unique monotonic points (deduped mirrored event, rejected regression -> partial).
	if !series[1].Partial {
		t.Fatal("expected run-a marked partial due to non-monotonic timestamp")
	}
	if len(series[1].Points) != 3 {
		t.Fatalf("expected 3 points for run-a (baseline + 2), got %d: %+v", len(series[1].Points), series[1].Points)
	}
	if math.Abs(series[1].Points[2].Cost-0.05) > 1e-9 {
		t.Fatalf("expected cumulative cost 0.05 (0.02 + 0.03), got %v", series[1].Points[2].Cost)
	}
}

func TestSubagentMetadataReferencesAndCollectSubagentUsage(t *testing.T) {
	root := t.TempDir()
	artifactsDir := filepath.Join(root, "artifacts")
	asyncDir := filepath.Join(root, "async", "run_1")
	if err := os.MkdirAll(artifactsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(asyncDir, 0o755); err != nil {
		t.Fatal(err)
	}

	metaPath := filepath.Join(artifactsDir, "run_1_researcher_meta.json")
	metaJSON, err := json.Marshal(map[string]any{
		"runId":     "run_1",
		"agent":     "researcher",
		"timestamp": 2500,
		"usage": map[string]any{
			"input":      1200,
			"output":     400,
			"cacheRead":  100,
			"cacheWrite": 0,
			"cost":       0.045,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, metaJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	statusJSON, err := json.Marshal(map[string]any{
		"runId":     "run_1",
		"sessionId": "sess-123",
		"state":     "completed",
		"startedAt": 1000,
		"steps": []any{
			map[string]any{
				"agent":     "researcher",
				"startedAt": 1000,
				"artifactPaths": map[string]any{
					"metadataPath": metaPath,
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(asyncDir, "status.json"), statusJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	events := strings.Join([]string{
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run_1","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":1500,"message":{"role":"assistant","timestamp":1495,"usage":{"cost":{"total":0.02}}}}`,
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run_1","subagentStepIndex":0,"subagentAgent":"researcher","observedAt":2200,"message":{"role":"assistant","timestamp":2195,"usage":{"cost":{"total":0.025}}}}`,
		``,
	}, "\n")
	if err := os.WriteFile(filepath.Join(asyncDir, "events.jsonl"), []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}

	// Validate SubagentMetadataReferences filters invalid runIds and relative paths.
	refs := SubagentMetadataReferences(map[string]any{
		"runId":    "run_1",
		"asyncId":  "..",
		"asyncDir": asyncDir,
		"results": []any{
			map[string]any{
				"childRunId": "bad/slash",
				"artifactPaths": map[string]any{
					"metadataPath": "relative_meta.json",
				},
			},
			map[string]any{
				"artifactPaths": map[string]any{
					"metadataPath": metaPath,
				},
			},
		},
	})
	if len(refs.RunIDs) != 1 || refs.RunIDs[0] != "run_1" {
		t.Fatalf("unexpected runIDs: %+v", refs.RunIDs)
	}
	if len(refs.Paths) != 1 || refs.Paths[0] != metaPath {
		t.Fatalf("unexpected paths: %+v", refs.Paths)
	}
	if len(refs.AsyncDirs) != 1 || refs.AsyncDirs[0] != asyncDir {
		t.Fatalf("unexpected asyncDirs: %+v", refs.AsyncDirs)
	}

	entries := []map[string]any{
		{
			"type": "message",
			"message": map[string]any{
				"role":     "toolResult",
				"toolName": "subagent",
				"details": map[string]any{
					"runId":    "run_1",
					"asyncDir": asyncDir,
					"artifactPaths": map[string]any{
						"metadataPath": metaPath,
					},
				},
			},
		},
	}

	snap := CollectSubagentUsage(context.Background(), entries, nil)
	if len(snap.Runs) != 1 {
		t.Fatalf("expected 1 run, got %d: %+v", len(snap.Runs), snap)
	}
	if snap.Runs[0].RunID != "run_1" || snap.Runs[0].Agent != "researcher" || !snap.Runs[0].Priced {
		t.Fatalf("unexpected run metadata: %+v", snap.Runs[0])
	}
	if math.Abs(snap.Runs[0].Cost-0.045) > 1e-9 {
		t.Fatalf("expected cost 0.045, got %v", snap.Runs[0].Cost)
	}
	if len(snap.CostHistory) != 1 {
		t.Fatalf("expected 1 cost history series, got %d (historyUnavailable=%d)", len(snap.CostHistory), snap.HistoryUnavailable)
	}
	if len(snap.CostHistory[0].Points) != 3 {
		t.Fatalf("expected 3 cost history points, got %+v", snap.CostHistory[0].Points)
	}
	if snap.Unavailable != 0 || snap.Pending != 0 || snap.HistoryUnavailable != 0 {
		t.Fatalf("expected zero errors/pending, got unavailable=%d pending=%d histUnavail=%d",
			snap.Unavailable, snap.Pending, snap.HistoryUnavailable)
	}
}

func TestSubagentUsageOverlayRenderNavigationAndEscape(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	rt := NewRuntime("", nil, nil, nil)
	ov := NewSubagentUsageOverlay(rt, sdk.Context{})
	ov.SetSnapshot(SubagentUsageSnapshot{
		Runs: []SubagentUsageRun{
			{ID: "r1/r1_researcher_meta.json", RunID: "r1", Agent: "researcher", Cost: 0.05, Priced: true},
			{ID: "r2/r2_coder_meta.json", RunID: "r2", Agent: "coder", Cost: 0.12, Priced: true},
		},
		Pending:     1,
		Unavailable: 1,
		CostHistory: []SubagentCostSeries{
			{
				ID:        "r1:0",
				RunID:     "r1",
				StepIndex: 0,
				Agent:     "researcher",
				StartedAt: 1000,
				Points: []SubagentCostPoint{
					{At: 1000, Cost: 0},
					{At: 2000, Cost: 0.02},
					{At: 3500, Cost: 0.05},
				},
			},
			{
				ID:        "r2:0",
				RunID:     "r2",
				StepIndex: 0,
				Agent:     "coder",
				StartedAt: 1200,
				Points: []SubagentCostPoint{
					{At: 1200, Cost: 0},
					{At: 2800, Cost: 0.07},
					{At: 4200, Cost: 0.12},
				},
				Partial: true,
			},
		},
	})

	lines := ov.Render(76)
	if len(lines) < 10 {
		t.Fatalf("expected full overlay render, got %d lines", len(lines))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(lines[0], "╭─") || !strings.Contains(lines[0], "Subagent Usage") {
		t.Fatalf("expected rounded top border with title, got %q", lines[0])
	}
	if strings.Contains(joined, "\x1b[") {
		t.Fatal("expected NO_COLOR=1 to suppress ANSI escapes")
	}
	if !strings.Contains(joined, "Total $0.170") || !strings.Contains(joined, "2 runs") || !strings.Contains(joined, "1 pending") || !strings.Contains(joined, "1 unavailable") || !strings.Contains(joined, "1 partial") {
		t.Fatalf("missing summary metrics in render:\n%s", joined)
	}
	if !strings.Contains(joined, "researcher") || !strings.Contains(joined, "coder") {
		t.Fatalf("missing agent legend entries in render:\n%s", joined)
	}

	// Down selects first run (researcher), latest point (Point 2/2).
	res, err := ov.HandleInput("\x1b[B")
	if err != nil || res.Done {
		t.Fatalf("unexpected Down result: %+v err=%v", res, err)
	}
	afterDown := strings.Join(ov.Render(76), "\n")
	if !strings.Contains(afterDown, "#1 researcher · Point 2/2") {
		t.Fatalf("expected #1 researcher Point 2/2 after Down, got:\n%s", afterDown)
	}

	// Left steps back one point along the cost curve (Point 1/2).
	res, err = ov.HandleInput("\x1b[D")
	if err != nil || res.Done {
		t.Fatalf("unexpected Left result: %+v err=%v", res, err)
	}
	afterLeft := strings.Join(ov.Render(76), "\n")
	if !strings.Contains(afterLeft, "#1 researcher · Point 1/2") {
		t.Fatalf("expected #1 researcher Point 1/2 after Left, got:\n%s", afterLeft)
	}

	// Right steps forward again (Point 2/2).
	res, err = ov.HandleInput("\x1b[C")
	if err != nil || res.Done {
		t.Fatalf("unexpected Right result: %+v err=%v", res, err)
	}
	afterRight := strings.Join(ov.Render(76), "\n")
	if !strings.Contains(afterRight, "#1 researcher · Point 2/2") {
		t.Fatalf("expected #1 researcher Point 2/2 after Right, got:\n%s", afterRight)
	}

	// Down again selects second run (coder).
	res, err = ov.HandleInput("\x1b[B")
	if err != nil || res.Done {
		t.Fatalf("unexpected second Down result: %+v err=%v", res, err)
	}
	afterDown2 := strings.Join(ov.Render(76), "\n")
	if !strings.Contains(afterDown2, "#2 coder · Point 2/2") {
		t.Fatalf("expected #2 coder Point 2/2 after second Down, got:\n%s", afterDown2)
	}

	// Esc closes overlay.
	res, err = ov.HandleInput("\x1b")
	if err != nil || !res.Done {
		t.Fatalf("expected Escape to close overlay, got %+v err=%v", res, err)
	}
}

func TestSubagentCostHistoryEscapedEventTypeAndMalformedBracePartial(t *testing.T) {
	dir := t.TempDir()
	escaped := strings.Replace(
		`{"type":"message_end","subagentSource":"child","subagentRunId":"run-x","subagentStepIndex":0,"subagentAgent":"scout","observedAt":200,"message":{"role":"assistant","timestamp":190,"usage":{"cost":{"total":0.15}}}}`,
		`"message_end"`, `"message\u005fend"`, 1,
	)
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte("{broken}\n"+escaped+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sources := []SubagentCostSource{{
		RunID:        "run-x",
		Directory:    dir,
		StartedAt:    100,
		HasStartedAt: true,
		Steps:        []SubagentCostStep{{Agent: "scout"}},
	}}
	series, unavailable := ReadSubagentCostHistory(context.Background(), sources)
	if unavailable != 0 || len(series) != 1 {
		t.Fatalf("unexpected result: unavailable=%d series=%+v", unavailable, series)
	}
	if !series[0].Partial {
		t.Fatal("expected malformed brace-delimited line to mark series partial")
	}
	if len(series[0].Points) != 2 || math.Abs(series[0].Points[1].Cost-0.15) > 1e-9 {
		t.Fatalf("expected JSON-escaped event type accepted, got points %+v", series[0].Points)
	}
}

func TestSubagentCostHistoryStatCacheHitAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "events.jsonl")
	content := `{"type":"message_end","subagentSource":"child","subagentRunId":"run-c","subagentStepIndex":0,"subagentAgent":"scout","observedAt":200,"message":{"role":"assistant","timestamp":190,"usage":{"cost":{"total":0.15}}}}` + "\n"
	if err := os.WriteFile(eventsPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sources := []SubagentCostSource{{
		RunID:        "run-c",
		Directory:    dir,
		StartedAt:    100,
		HasStartedAt: true,
		Steps:        []SubagentCostStep{{Agent: "scout"}},
	}}
	first, unavailable := ReadSubagentCostHistory(context.Background(), sources)
	if unavailable != 0 || len(first) != 1 || len(first[0].Points) != 2 || math.Abs(first[0].Points[1].Cost-0.15) > 1e-9 {
		t.Fatalf("unexpected first read: unavailable=%d series=%+v", unavailable, first)
	}
	eventsFileCacheMu.Lock()
	_, cached := eventsFileCache[eventsPath]
	eventsFileCacheMu.Unlock()
	if !cached {
		t.Fatal("expected events.jsonl stat cache entry")
	}
	// Same-length rewrite with a bumped mtime must invalidate the cache.
	updated := strings.Replace(content, "0.15", "0.25", 1)
	if err := os.WriteFile(eventsPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	bump := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(eventsPath, bump, bump); err != nil {
		t.Fatal(err)
	}
	second, unavailable := ReadSubagentCostHistory(context.Background(), sources)
	if unavailable != 0 || len(second) != 1 || len(second[0].Points) != 2 || math.Abs(second[0].Points[1].Cost-0.25) > 1e-9 {
		t.Fatalf("expected cache invalidation after rewrite, got unavailable=%d series=%+v", unavailable, second)
	}
}

func TestRefreshSubagentUsageDefersChildRunIDUntilWorkflowParentIntroducesIt(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PI_SUBAGENTS_TEMP_ROOT", root)
	rootDir := filepath.Join(root, "async", "wf-root")
	childDir := filepath.Join(root, "async", "wf-child")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(childDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rootStatus, err := json.Marshal(map[string]any{
		"runId":            "wf-root",
		"mode":             "workflow",
		"state":            "running",
		"workflowChildren": []any{map[string]any{"runId": "wf-child"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "status.json"), rootStatus, 0o600); err != nil {
		t.Fatal(err)
	}
	childStatus, err := json.Marshal(map[string]any{
		"runId":     "wf-child",
		"mode":      "single",
		"state":     "running",
		"startedAt": 100,
		"steps":     []any{map[string]any{"agent": "scout", "status": "running"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "status.json"), childStatus, 0o600); err != nil {
		t.Fatal(err)
	}
	events := `{"type":"message_end","subagentSource":"child","subagentRunId":"wf-child","subagentStepIndex":0,"subagentAgent":"scout","observedAt":200,"message":{"role":"assistant","timestamp":200,"usage":{"cost":{"total":0.05}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(childDir, "events.jsonl"), []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}
	// The child directory appears before its workflow parent, while only the parent run ID is referenced initially.
	snap := CollectSubagentUsage(context.Background(), nil, []MetadataReferences{{
		RunIDs:    []string{"wf-root"},
		AsyncDirs: []string{childDir, rootDir},
	}})
	if snap.Pending != 2 {
		t.Fatalf("Pending = %d, want 2 (snapshot=%+v)", snap.Pending, snap)
	}
	if len(snap.CostHistory) != 1 {
		t.Fatalf("expected 1 cost history series, got %+v", snap.CostHistory)
	}
	points := snap.CostHistory[0].Points
	if len(points) != 2 || math.Abs(points[len(points)-1].Cost-0.05) > 1e-9 {
		t.Fatalf("unexpected cost history points: %+v", points)
	}
}
