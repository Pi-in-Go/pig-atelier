package piatelier

import (
	"math"
	"path/filepath"
	"strings"
	"time"
)

const (
	MaxRecentTools       = 3
	MinGenerationWindow  = 500 * time.Millisecond
	CompletionGlowWindow = 3 * time.Second
	MaxSummaryRunes      = 26
)

// StreamEstimateInterval bounds how often a streamed token estimate pays for a TPS sample.
const StreamEstimateInterval = 200 * time.Millisecond

type ToolStatus string

const (
	ToolStatusRunning ToolStatus = "running"
	ToolStatusDone    ToolStatus = "done"
	ToolStatusFailed  ToolStatus = "failed"
)

type ToolActivity struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Summary    string     `json:"summary,omitempty"`
	Status     ToolStatus `json:"status"`
	StartedAt  int64      `json:"startedAt"`
	DurationMs int64      `json:"durationMs,omitempty"`
}

type ResponsePerformance struct {
	TTFTMs          float64 `json:"ttftMs"`
	TokensPerSecond float64 `json:"tokensPerSecond,omitempty"`
	HasTPS          bool    `json:"hasTps,omitempty"`
	Estimated       bool    `json:"estimated,omitempty"`
}

type RunPhase string

const (
	PhaseIdle    RunPhase = "idle"
	PhaseRunning RunPhase = "running"
	PhaseSettled RunPhase = "settled"
)

type RunActivitySnapshot struct {
	Phase          RunPhase             `json:"phase"`
	TurnNumber     int                  `json:"turnNumber,omitempty"`
	StartedAtMs    int64                `json:"startedAtMs,omitempty"`
	DurationMs     int64                `json:"durationMs,omitempty"`
	SettledAtMs    int64                `json:"settledAtMs,omitempty"`
	Performance    *ResponsePerformance `json:"performance,omitempty"`
	ActiveTools    []ToolActivity       `json:"activeTools"`
	RecentTools    []ToolActivity       `json:"recentTools"`
	CompletedCount int                  `json:"completedCount"`
	FailedCount    int                  `json:"failedCount"`
}

// IsCompletionGlowing reports whether the Activity panel frame should glow green.
func (s RunActivitySnapshot) IsCompletionGlowing(now time.Time) bool {
	if s.Phase != PhaseSettled || s.SettledAtMs <= 0 {
		return false
	}
	elapsed := now.UnixMilli() - s.SettledAtMs
	return elapsed >= 0 && elapsed < CompletionGlowWindow.Milliseconds()
}

type inFlightResponse struct {
	requestedAt   time.Time
	firstTokenAt  time.Time
	firstTokens   int
	latestTokens  int
	lastSampledAt time.Time
}

// RunActivityTracker tracks live agent turn timing, tool executions, TTFT, and TPS.
type RunActivityTracker struct {
	cwd            string
	now            func() time.Time
	phase          RunPhase
	turnNumber     int
	startedAt      time.Time
	durationMs     int64
	settledAt      time.Time
	response       *inFlightResponse
	performance    *ResponsePerformance
	activeOrder    []string
	activeTools    map[string]ToolActivity
	recentTools    []ToolActivity
	completedCount int
	failedCount    int
	revision       uint64
}

func NewRunActivityTracker(cwd string, nowFn func() time.Time) *RunActivityTracker {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &RunActivityTracker{
		cwd:         cwd,
		now:         nowFn,
		phase:       PhaseIdle,
		activeTools: make(map[string]ToolActivity),
	}
}

func (t *RunActivityTracker) StartRun() {
	t.phase = PhaseRunning
	t.startedAt = t.now()
	t.durationMs = 0
	t.settledAt = time.Time{}
	t.activeOrder = nil
	t.activeTools = make(map[string]ToolActivity)
	t.recentTools = nil
	t.completedCount = 0
	t.failedCount = 0
	t.response = nil
	t.revision++
}

func (t *RunActivityTracker) StartTurn(turnIndex int) {
	if t.phase != PhaseRunning {
		t.phase = PhaseRunning
		if t.startedAt.IsZero() {
			t.startedAt = t.now()
		}
	}
	t.turnNumber = turnIndex + 1
	t.revision++
}

func (t *RunActivityTracker) StartResponse() {
	t.response = &inFlightResponse{requestedAt: t.now()}
	t.revision++
}

func (t *RunActivityTracker) ResetResponse() {
	if t.response == nil {
		return
	}
	t.response = nil
	t.revision++
}

// ShouldSampleResponseEstimate reports whether a streamed message_update chunk should pay
// for token estimation right now.
func (t *RunActivityTracker) ShouldSampleResponseEstimate() bool {
	if t.response == nil {
		return false
	}
	if t.response.firstTokenAt.IsZero() {
		return true
	}
	now := t.now()
	if now.Sub(t.response.firstTokenAt) < MinGenerationWindow {
		return false
	}
	if !t.response.lastSampledAt.IsZero() && now.Sub(t.response.lastSampledAt) < StreamEstimateInterval {
		return false
	}
	return true
}

func (t *RunActivityTracker) UpdateResponseEstimate(estimatedTokens int) {
	if t.response == nil || estimatedTokens <= 0 {
		return
	}
	now := t.now()
	t.response.latestTokens = estimatedTokens
	t.response.lastSampledAt = now
	if t.response.firstTokenAt.IsZero() {
		t.response.firstTokenAt = now
		t.response.firstTokens = estimatedTokens
		ttft := float64(now.Sub(t.response.requestedAt).Milliseconds())
		if ttft < 0 {
			ttft = 0
		}
		t.performance = &ResponsePerformance{
			TTFTMs:    ttft,
			Estimated: true,
		}
		t.revision++
		return
	}
	genWindow := now.Sub(t.response.firstTokenAt)
	deltaTokens := estimatedTokens - t.response.firstTokens
	if genWindow < MinGenerationWindow || deltaTokens <= 0 {
		return
	}
	ttft := float64(t.response.firstTokenAt.Sub(t.response.requestedAt).Milliseconds())
	if ttft < 0 {
		ttft = 0
	}
	nextTPS := float64(deltaTokens) / genWindow.Seconds()
	prev := t.performance
	if prev != nil && prev.Estimated && math.Round(prev.TokensPerSecond*10) == math.Round(nextTPS*10) {
		t.revision++
		return
	}
	t.performance = &ResponsePerformance{
		TTFTMs:          ttft,
		TokensPerSecond: nextTPS,
		HasTPS:          true,
		Estimated:       true,
	}
	t.revision++
}

func (t *RunActivityTracker) FinishResponse(outputTokens int) {
	if t.response == nil {
		return
	}
	now := t.now()
	if t.response.firstTokenAt.IsZero() {
		t.response.firstTokenAt = now
	}
	ttft := float64(t.response.firstTokenAt.Sub(t.response.requestedAt).Milliseconds())
	if ttft < 0 {
		ttft = 0
	}
	perf := &ResponsePerformance{
		TTFTMs: ttft,
	}
	genWindow := now.Sub(t.response.firstTokenAt)
	if outputTokens > 0 && genWindow >= MinGenerationWindow {
		perf.TokensPerSecond = float64(outputTokens) / genWindow.Seconds()
		perf.HasTPS = true
	}
	t.performance = perf
	t.response = nil
	t.revision++
}

func (t *RunActivityTracker) StartTool(id, name string, args map[string]any) {
	id = SanitizeInline(id)
	name = SanitizeInline(name)
	if id == "" || name == "" {
		return
	}
	if _, exists := t.activeTools[id]; !exists {
		t.activeOrder = append(t.activeOrder, id)
	}
	t.activeTools[id] = ToolActivity{
		ID:        id,
		Name:      name,
		Summary:   SummarizeToolArgs(name, args, t.cwd),
		Status:    ToolStatusRunning,
		StartedAt: t.now().UnixMilli(),
	}
	t.revision++
}

func (t *RunActivityTracker) FinishTool(id, name string, isError bool) {
	id = SanitizeInline(id)
	name = SanitizeInline(name)
	nowMs := t.now().UnixMilli()
	entry, ok := t.activeTools[id]
	if ok {
		delete(t.activeTools, id)
		t.removeOrder(id)
	} else {
		entry = ToolActivity{
			ID:        id,
			Name:      name,
			StartedAt: nowMs,
		}
	}
	if entry.Name == "" {
		entry.Name = name
	}
	if nowMs >= entry.StartedAt {
		entry.DurationMs = nowMs - entry.StartedAt
	}
	if isError {
		entry.Status = ToolStatusFailed
		t.failedCount++
	} else {
		entry.Status = ToolStatusDone
		t.completedCount++
	}
	t.recentTools = append([]ToolActivity{entry}, t.recentTools...)
	if len(t.recentTools) > MaxRecentTools {
		t.recentTools = t.recentTools[:MaxRecentTools]
	}
	t.revision++
}

func (t *RunActivityTracker) Settle() {
	now := t.now()
	if !t.startedAt.IsZero() && now.After(t.startedAt) {
		t.durationMs = now.Sub(t.startedAt).Milliseconds()
	}
	t.phase = PhaseSettled
	t.settledAt = now
	t.activeOrder = nil
	t.activeTools = make(map[string]ToolActivity)
	t.response = nil
	t.revision++
}

func (t *RunActivityTracker) Reset() {
	t.phase = PhaseIdle
	t.turnNumber = 0
	t.startedAt = time.Time{}
	t.durationMs = 0
	t.settledAt = time.Time{}
	t.response = nil
	t.performance = nil
	t.activeOrder = nil
	t.activeTools = make(map[string]ToolActivity)
	t.recentTools = nil
	t.completedCount = 0
	t.failedCount = 0
	t.revision++
}

func (t *RunActivityTracker) IsRunning() bool {
	return t.phase == PhaseRunning
}

// Revision is a monotonic version incremented whenever tracker state changes.
func (t *RunActivityTracker) Revision() uint64 {
	return t.revision
}

// Performance returns the latest response performance reading without cloning tool lists.
func (t *RunActivityTracker) Performance() *ResponsePerformance {
	if t.performance == nil {
		return nil
	}
	cp := *t.performance
	return &cp
}

func (t *RunActivityTracker) Snapshot() RunActivitySnapshot {
	active := make([]ToolActivity, 0, len(t.activeOrder))
	for _, id := range t.activeOrder {
		if entry, ok := t.activeTools[id]; ok {
			active = append(active, entry)
		}
	}
	recent := make([]ToolActivity, len(t.recentTools))
	copy(recent, t.recentTools)

	perf := t.Performance()
	var startedMs, settledMs int64
	if !t.startedAt.IsZero() {
		startedMs = t.startedAt.UnixMilli()
	}
	if !t.settledAt.IsZero() {
		settledMs = t.settledAt.UnixMilli()
	}
	dur := t.durationMs
	if t.phase == PhaseRunning && !t.startedAt.IsZero() {
		dur = t.now().Sub(t.startedAt).Milliseconds()
		if dur < 0 {
			dur = 0
		}
	}
	return RunActivitySnapshot{
		Phase:          t.phase,
		TurnNumber:     t.turnNumber,
		StartedAtMs:    startedMs,
		DurationMs:     dur,
		SettledAtMs:    settledMs,
		Performance:    perf,
		ActiveTools:    active,
		RecentTools:    recent,
		CompletedCount: t.completedCount,
		FailedCount:    t.failedCount,
	}
}

func (t *RunActivityTracker) removeOrder(id string) {
	for i, existing := range t.activeOrder {
		if existing == id {
			t.activeOrder = append(t.activeOrder[:i], t.activeOrder[i+1:]...)
			return
		}
	}
}

// SummarizeToolArgs produces a concise single-line summary for common Pi tools.
func SummarizeToolArgs(toolName string, args map[string]any, cwd string) string {
	if len(args) == 0 {
		return ""
	}
	str := func(key string) string {
		v, _ := args[key].(string)
		return SanitizeInline(v)
	}
	switch toolName {
	case "bash":
		return TruncateRunes(str("command"), MaxSummaryRunes)
	case "read", "edit", "write", "ls":
		return TruncateRunes(shortenDisplayPath(str("path"), cwd), MaxSummaryRunes)
	case "grep", "find":
		pat := str("pattern")
		if pat == "" {
			pat = str("query")
		}
		return TruncateRunes(pat, MaxSummaryRunes)
	default:
		return ""
	}
}

func shortenDisplayPath(p, cwd string) string {
	if p == "" {
		return ""
	}
	if cwd != "" && filepath.IsAbs(p) {
		if rel, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(p)
}
