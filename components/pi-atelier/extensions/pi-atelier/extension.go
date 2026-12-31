package piatelier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

const (
	StateStatusKey = "pi-atelier"
	StatePrefix    = "atelier-state:"
)

// PrefillSnapshot carries live prompt-prefill progress parsed from provider
// stream `prompt_progress` chunks (e.g. llama.cpp).
type PrefillSnapshot struct {
	Active     bool    `json:"active"`
	Processed  int     `json:"processed"`
	Total      int     `json:"total"`
	Percent    float64 `json:"percent"`
	RatePerSec float64 `json:"ratePerSec"`
	EtaSec     float64 `json:"etaSec"`
}

type prefillTracker struct {
	snapshot          *PrefillSnapshot
	previousProcessed int
	previousTimeMs    float64
	firstSeenAt       time.Time
	assessed          bool
	tracking          bool
}

const (
	prefillSignificantTokens = 1024
	prefillSignificantMs     = 300 * time.Millisecond
	prefillPublishInterval   = 100 * time.Millisecond
	streamPublishInterval    = 250 * time.Millisecond
)

func (p *prefillTracker) reset() {
	p.snapshot = nil
	p.previousProcessed = 0
	p.previousTimeMs = 0
	p.firstSeenAt = time.Time{}
	p.assessed = false
	p.tracking = false
}

// ShortcutPlan holds the resolved shortcut bindings and any collision warnings.
type ShortcutPlan struct {
	Open     string
	Resize   string
	Toggle   string
	Warnings []string
}

// keyIdentity normalizes modifier ordering so "shift+ctrl+r" == "ctrl+shift+r".
func keyIdentity(key string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(key)), "+")
	if len(parts) <= 1 {
		return strings.Join(parts, "+")
	}
	last := parts[len(parts)-1]
	mods := append([]string(nil), parts[:len(parts)-1]...)
	slices.Sort(mods)
	return strings.Join(append(mods, last), "+")
}

func isReservedShortcut(shortcut string, reserved []string) bool {
	id := keyIdentity(shortcut)
	if id == "" {
		return false
	}
	for _, r := range reserved {
		if keyIdentity(r) == id {
			return true
		}
	}
	return false
}

// planShortcuts normalizes modifier order and detects collisions between the
// default open key ("f6"), cfg.Shortcut, cfg.ResizeShortcut, and cfg.ToggleShortcut.
func planShortcuts(cfg Config) ShortcutPlan {
	def := DefaultConfig()
	defaultOpen := def.Shortcut
	defaultResize := def.ResizeShortcut

	var warnings []string
	open := ""
	if cfg.Shortcut != "" && !isReservedShortcut(cfg.Shortcut, []string{defaultOpen}) {
		open = cfg.Shortcut
	}
	openKeys := []string{defaultOpen}
	if cfg.Shortcut != "" {
		openKeys = append(openKeys, cfg.Shortcut)
	}

	resize := cfg.ResizeShortcut
	if resize != "" && isReservedShortcut(resize, openKeys) {
		fallback := defaultResize
		if isReservedShortcut(defaultResize, openKeys) {
			fallback = ""
		}
		msg := fmt.Sprintf("resizeShortcut %q is already an Atelier shortcut", resize)
		if fallback != "" {
			msg += "; using " + fallback
		} else {
			msg += "; Sidebar resize has no key"
		}
		warnings = append(warnings, msg)
		resize = fallback
	}

	toggle := strings.TrimSpace(cfg.ToggleShortcut)
	reservedForToggle := append([]string(nil), openKeys...)
	if resize != "" {
		reservedForToggle = append(reservedForToggle, resize)
	}
	if toggle != "" && isReservedShortcut(toggle, reservedForToggle) {
		warnings = append(warnings, fmt.Sprintf("toggleShortcut %q is already an Atelier shortcut", toggle))
		toggle = ""
	}

	return ShortcutPlan{
		Open:     open,
		Resize:   resize,
		Toggle:   toggle,
		Warnings: warnings,
	}
}

// PublishedState is the JSON snapshot published via ctx.SetStatus(StateStatusKey, ...)
// so the D91 Atelier frontend renders the live sidebar, status rail, and overlays
// without tight coupling.
type PublishedState struct {
	Enabled         bool                   `json:"enabled"`
	SidebarVisible  bool                   `json:"sidebarVisible"`
	SidebarMode     SidebarMode            `json:"sidebarMode"`
	Activity        string                 `json:"activity"`
	WorkingLabel    string                 `json:"workingLabel,omitempty"`
	Prefill         *PrefillSnapshot       `json:"prefill,omitempty"`
	Config          Config                 `json:"config"`
	RunActivity     RunActivitySnapshot    `json:"runActivity"`
	WorkspacePulse  WorkspacePulse         `json:"workspacePulse"`
	Todos           []NormalizedTodo       `json:"todos,omitempty"`
	SessionRecap    SessionRecap           `json:"sessionRecap"`
	SubagentUsage   *SubagentUsageSnapshot `json:"subagentUsage,omitempty"`
	ActiveToolNames []string               `json:"activeToolNames,omitempty"`
	AvailableTools  int                    `json:"availableTools,omitempty"`
}

// Runtime owns the extension's mutable session state.
type Runtime struct {
	mu                 sync.Mutex
	publishMu          sync.Mutex
	lastPublishedJSON  []byte
	lastPrefillPublish time.Time
	lastStreamPublish  time.Time
	pulseInFlight      bool
	pulsePending       bool
	workspaceRoot      string
	enabled            bool
	projectTrusted     bool
	sidebarVisible     bool
	sidebarMode        SidebarMode
	activity           string
	workingLabel       string
	prefill            prefillTracker
	providerFailed     bool
	askUserBlocked     bool
	inputRequestSeq    int
	shortcutPlan       ShortcutPlan
	shortcutPlanSet    bool
	shortcutWarnings   []string
	shortcutWarned     bool
	cwd                string
	userConfigPath     string
	config             Config
	runActivity        *RunActivityTracker
	workspacePulse     WorkspacePulse
	todos              []NormalizedTodo
	sessionRecap       SessionRecap
	recapRunner        *RecapRunner
	recapGen           int64
	subagentUsage      SubagentUsageSnapshot
	subagentLiveRefs   []MetadataReferences
	subagentInFlight   bool
	subagentPending    bool
	activeTools        []string
	availableTools     int
	notifier           *CompletionNotifier
	gitRunner          GitRunner
	now                func() time.Time
}

func NewRuntime(userCfgPath string, nowFn func() time.Time, gitRunner GitRunner, notifyExec NotifyExecFunc) *Runtime {
	if nowFn == nil {
		nowFn = time.Now
	}
	cfg := DefaultConfig()
	rt := &Runtime{
		enabled:        true,
		sidebarVisible: cfg.ShowSidebarOnStartup,
		sidebarMode:    SidebarModeManual,
		activity:       "ready",
		userConfigPath: userCfgPath,
		config:         cfg,
		runActivity:    NewRunActivityTracker("", nowFn),
		workspacePulse: WorkspacePulse{Status: PulseInspecting},
		subagentUsage:  EmptySubagentUsage(),
		gitRunner:      gitRunner,
		now:            nowFn,
	}
	rt.notifier = NewCompletionNotifier(func() bool {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return rt.enabled && rt.config.CompletionNotifications
	}, "", notifyExec)
	return rt
}

// Extension is the factory symbol discovered by PiG's fused Piglet builder.
func Extension() *sdk.Extension {
	ext := sdk.New("pi-atelier")
	userPath, _ := UserConfigPath()
	rt := NewRuntime(userPath, time.Now, DefaultGitRunner, nil)
	rt.Register(ext)
	return ext
}

// Register wires all lifecycle events, /atelier command, event bus subscriptions,
// and planned shortcuts onto ext.
func (r *Runtime) Register(ext *sdk.Extension) {
	// Load initial user config so shortcut planning reflects user preferences.
	if r.userConfigPath != "" {
		initCfg, _ := LoadConfigFromPaths(r.userConfigPath, "", false)
		r.mu.Lock()
		r.config = initCfg
		r.sidebarVisible = initCfg.ShowSidebarOnStartup
		r.mu.Unlock()
	}

	ext.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.onSessionStart(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionTree, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.onSessionTree(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventModelSelect, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.refreshTools(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionCompact, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.refreshTools(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionInfoChanged, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.mu.Lock()
		r.sessionRecap.AutoRegenerate = true
		r.mu.Unlock()
		r.refreshTools(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.mu.Lock()
		r.providerFailed = false
		r.activity = "working"
		r.workingLabel = "Thinking..."
		r.prefill.reset()
		r.lastPrefillPublish = time.Time{}
		r.lastStreamPublish = time.Time{}
		r.runActivity.StartRun()
		r.mu.Unlock()
		r.refreshTools(ctx)
		r.notifier.RunStarted()
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventTurnStart, func(ctx sdk.Context, data map[string]any) (any, error) {
		turnIdx, _ := asInt(data["turnIndex"])
		r.mu.Lock()
		r.runActivity.StartTurn(turnIdx)
		r.workingLabel = "Working..."
		r.mu.Unlock()
		r.notifier.RunStarted()
		r.refreshWorkspacePulse(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventBeforeProviderRequest, func(ctx sdk.Context, data map[string]any) (any, error) {
		r.mu.Lock()
		enabled := r.enabled
		prefillOn := r.config.PrefillEnabled
		providers := r.config.PrefillProviders
		if enabled {
			r.runActivity.StartResponse()
			r.prefill.reset()
			r.lastPrefillPublish = time.Time{}
			r.lastStreamPublish = time.Time{}
		}
		r.mu.Unlock()
		if !enabled || !prefillOn || len(providers) == 0 || !isTUIMode(ctx) {
			return nil, nil
		}
		provider := strings.ToLower(strings.TrimSpace(ctx.ModelProvider()))
		if provider != "" && providerAllowed(provider, providers) {
			if payload, ok := data["payload"].(map[string]any); ok {
				if stream, ok := payload["stream"].(bool); !ok || stream {
					payload["return_progress"] = true
					return payload, nil
				}
			}
		}
		return nil, nil
	})
	ext.OnProviderStreamEvent(func(ctx sdk.Context, data map[string]any) (any, error) {
		r.onProviderStreamEvent(ctx, data)
		return nil, nil
	})
	ext.OnEvent(sdk.EventMessageUpdate, func(ctx sdk.Context, data map[string]any) (any, error) {
		shouldPublish := false
		r.mu.Lock()
		if r.enabled && r.runActivity.ShouldSampleResponseEstimate() {
			if est := estimateMessageTokens(data["message"]); est > 0 {
				firstToken := r.lastStreamPublish.IsZero()
				r.runActivity.UpdateResponseEstimate(est)
				if r.workingLabel == "" || r.workingLabel == "Thinking..." || r.workingLabel == "Working..." || strings.HasPrefix(r.workingLabel, "Prefilling ") {
					r.workingLabel = "Responding..."
				}
				now := r.now()
				if firstToken || now.Sub(r.lastStreamPublish) >= streamPublishInterval {
					r.lastStreamPublish = now
					shouldPublish = true
				}
			}
		}
		r.mu.Unlock()
		if shouldPublish {
			r.publish(ctx)
		}
		return nil, nil
	})
	ext.OnEvent(sdk.EventMessageEnd, func(ctx sdk.Context, data map[string]any) (any, error) {
		r.onMessageEnd(ctx, data)
		return nil, nil
	})
	ext.OnEvent(sdk.EventToolExecutionStart, func(ctx sdk.Context, data map[string]any) (any, error) {
		id, _ := data["toolCallId"].(string)
		name, _ := data["toolName"].(string)
		args, _ := data["args"].(map[string]any)
		r.mu.Lock()
		if !r.enabled {
			args = nil
		}
		r.runActivity.StartTool(id, name, args)
		if name != "" {
			r.workingLabel = "Running " + name + "..."
		}
		r.mu.Unlock()
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventToolExecutionEnd, func(ctx sdk.Context, data map[string]any) (any, error) {
		id, _ := data["toolCallId"].(string)
		name, _ := data["toolName"].(string)
		isErr, _ := data["isError"].(bool)
		r.mu.Lock()
		r.runActivity.FinishTool(id, name, isErr)
		if len(r.runActivity.Snapshot().ActiveTools) == 0 {
			r.workingLabel = "Working..."
		}
		r.mu.Unlock()
		if !isReadOnlyPulseTool(name) {
			r.refreshWorkspacePulse(ctx)
		}
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventToolResult, func(ctx sdk.Context, data map[string]any) (any, error) {
		toolName, _ := data["toolName"].(string)
		isErr, _ := data["isError"].(bool)
		if toolName != "todo" || isErr {
			return nil, nil
		}
		todos, ok := TodosFromDetails(data["details"])
		if !ok {
			return nil, nil
		}
		r.mu.Lock()
		if r.enabled {
			r.todos = todos
		}
		r.mu.Unlock()
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventTurnEnd, func(ctx sdk.Context, data map[string]any) (any, error) {
		if msg, ok := data["message"].(map[string]any); ok {
			role, _ := msg["role"].(string)
			stopReason, _ := msg["stopReason"].(string)
			aborted := isAbortedEvent(ctx, data, msg)
			r.mu.Lock()
			r.providerFailed = role == "assistant" && stopReason == "error" && !aborted
			r.mu.Unlock()
		}
		r.refreshWorkspacePulse(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentEnd, func(ctx sdk.Context, data map[string]any) (any, error) {
		if isAbortedEvent(ctx, data, nil) {
			r.mu.Lock()
			r.providerFailed = false
			r.prefill.reset()
			r.workingLabel = ""
			r.mu.Unlock()
		}
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentSettled, func(ctx sdk.Context, data map[string]any) (any, error) {
		r.onAgentSettled(ctx, data)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionShutdown, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.cancelRecap()
		r.notifier.Reset()
		r.clearStatus(ctx)
		return nil, nil
	})

	_, _ = ext.Events().On("rpiv:ask-user:blocked", func(ctx sdk.Context, raw any) error {
		r.onAskUserBlocked(ctx, raw)
		return nil
	})
	for _, evName := range []string{"subagent:async-started", "subagent:async-complete", "subagent:child-status"} {
		_, _ = ext.Events().On(evName, func(ctx sdk.Context, raw any) error {
			r.onSubagentEvent(ctx, raw)
			return nil
		})
	}
	ext.RegisterCommand("atelier", sdk.CommandOptions{
		Description: "Open or control the Pi Atelier status rail and activity sidebar",
		Handler: func(ctx sdk.Context, args string) error {
			return r.HandleCommand(ctx, args)
		},
	})

	// Register default F6 + planned custom shortcuts.
	r.mu.Lock()
	cfg := r.config
	r.mu.Unlock()
	plan := planShortcuts(cfg)
	r.mu.Lock()
	r.shortcutPlan = plan
	r.shortcutPlanSet = true
	r.shortcutWarnings = plan.Warnings
	r.mu.Unlock()
	defaultOpen := DefaultConfig().Shortcut
	ext.Shortcut(defaultOpen, "Open Pi Atelier", func(ctx sdk.Context) error {
		return r.openControlCenter(ctx)
	})
	if plan.Open != "" {
		ext.Shortcut(plan.Open, "Open Pi Atelier", func(ctx sdk.Context) error {
			return r.openControlCenter(ctx)
		})
	}
	if plan.Toggle != "" {
		ext.Shortcut(plan.Toggle, "Toggle Pi Atelier sidebar", func(ctx sdk.Context) error {
			r.toggleSidebar(ctx)
			return nil
		})
	}
	if plan.Resize != "" {
		ext.Shortcut(plan.Resize, "Resize Pi Atelier sidebar", func(ctx sdk.Context) error {
			return r.handleResizeShortcut(ctx)
		})
	}
}

func (r *Runtime) onSessionStart(ctx sdk.Context) {
	if !isTUIMode(ctx) {
		return
	}
	cwd := ctx.Cwd()
	projectPath := ""
	if cwd != "" {
		projectPath = filepath.Join(cwd, ".pi", ConfigFileName)
	}
	userPath := r.userConfigPath
	if userPath == "" {
		if p, err := UserConfigPath(); err == nil {
			userPath = p
		}
	}
	projectTrusted := isProjectExplicitlyTrusted(ctx)
	if !projectTrusted {
		projectPath = ""
	}
	cfg, warnings := LoadConfigFromPaths(userPath, projectPath, projectTrusted)
	for _, w := range warnings {
		ctx.Notify(w, "warning")
	}

	r.mu.Lock()
	if r.cwd != cwd {
		r.workspaceRoot = ""
	}
	r.cwd = cwd
	r.userConfigPath = userPath
	r.projectTrusted = projectTrusted
	r.config = cfg
	r.activity = "ready"
	r.providerFailed = false
	r.sidebarVisible = cfg.ShowSidebarOnStartup
	r.sidebarMode = SidebarModeManual
	r.workingLabel = ""
	r.prefill.reset()
	r.askUserBlocked = false
	r.runActivity = NewRunActivityTracker(cwd, r.now)
	var shortcutWarnings []string
	if !r.shortcutWarned && len(r.shortcutWarnings) > 0 {
		r.shortcutWarned = true
		shortcutWarnings = append([]string(nil), r.shortcutWarnings...)
	}
	r.mu.Unlock()

	for _, w := range shortcutWarnings {
		ctx.Notify(w, "warning")
	}

	r.refreshTools(ctx)
	r.reconstructFromBranch(ctx)
	r.refreshWorkspacePulse(ctx)
	r.publish(ctx)
}

func (r *Runtime) onSessionTree(ctx sdk.Context) {
	if !isTUIMode(ctx) {
		return
	}
	r.refreshTools(ctx)
	r.reconstructFromBranch(ctx)
	r.publish(ctx)
}
func (r *Runtime) onMessageEnd(ctx sdk.Context, data map[string]any) {
	msg, ok := data["message"].(map[string]any)
	if !ok {
		return
	}
	role, _ := msg["role"].(string)
	if role != "assistant" {
		return
	}
	outTokens := 0
	if usage, ok := msg["usage"].(map[string]any); ok {
		outTokens, _ = asInt(usage["output"])
	}
	replyText := extractAssistantText(msg)

	r.mu.Lock()
	if r.enabled {
		r.runActivity.FinishResponse(outTokens)
		if status := ExtractReplyStatus(replyText); status != "" && r.sessionRecap.StatusSource != "summary" {
			r.sessionRecap.Status = status
			r.sessionRecap.StatusSource = "reply"
		}
	}
	r.mu.Unlock()
	r.publish(ctx)
}

func (r *Runtime) onAgentSettled(ctx sdk.Context, data map[string]any) {
	aborted := isAbortedEvent(ctx, data, nil)
	r.mu.Lock()
	r.runActivity.Settle()
	r.prefill.reset()
	r.workingLabel = ""
	if r.providerFailed {
		r.activity = "error"
	} else {
		r.activity = "ready"
	}
	r.sessionRecap.LastRunAtMs = r.now().UnixMilli()
	snap := r.runActivity.Snapshot()
	cwd := r.cwd
	enabled := r.enabled
	notifyOn := r.config.CompletionNotifications
	recapOn := r.config.SessionRecap
	recapModel := r.config.SessionRecapModel
	r.mu.Unlock()

	r.publish(ctx)
	r.refreshSubagentUsage(ctx)

	if enabled && recapOn && !aborted {
		r.requestSessionRecap(ctx, recapModel)
	}

	if enabled && notifyOn && !aborted {
		sessionName := ""
		if namePtr, err := ctx.GetSessionName(); err == nil && namePtr != nil {
			sessionName = *namePtr
		}
		r.notifier.TurnSettled(CompletionNotification{
			ProjectName:        filepath.Base(cwd),
			SessionName:        sessionName,
			CompletedToolCount: snap.CompletedCount,
			FailedToolCount:    snap.FailedCount,
		})
	}
}

func (r *Runtime) onAskUserBlocked(ctx sdk.Context, raw any) {
	data, ok := raw.(map[string]any)
	if !ok {
		return
	}
	active, hasActive := data["active"].(bool)
	if !hasActive {
		return
	}
	r.mu.Lock()
	if !active {
		r.askUserBlocked = false
		r.mu.Unlock()
		return
	}
	if r.askUserBlocked {
		r.mu.Unlock()
		return
	}
	r.askUserBlocked = true
	r.inputRequestSeq++
	seq := r.inputRequestSeq
	enabled := r.enabled
	notifyOn := r.config.CompletionNotifications
	cwd := r.cwd
	snap := r.runActivity.Snapshot()
	r.mu.Unlock()

	if !enabled || !notifyOn {
		return
	}
	sessionName := ""
	if namePtr, err := ctx.GetSessionName(); err == nil && namePtr != nil {
		sessionName = *namePtr
	}
	r.notifier.InputRequested(fmt.Sprintf("blocked-%d", seq), CompletionNotification{
		ProjectName:        filepath.Base(cwd),
		SessionName:        sessionName,
		CompletedToolCount: snap.CompletedCount,
		FailedToolCount:    snap.FailedCount,
	})
}

func (r *Runtime) onProviderStreamEvent(ctx sdk.Context, event map[string]any) {
	r.mu.Lock()
	if !r.enabled || !r.config.PrefillEnabled {
		r.mu.Unlock()
		return
	}
	chunk, _ := event["data"].(map[string]any)
	if chunk == nil {
		chunk = event
	}
	wasShowing := r.prefill.snapshot != nil
	if isGenerationStartChunk(chunk) {
		r.prefill.reset()
		r.lastPrefillPublish = time.Time{}
		if wasShowing {
			r.workingLabel = "Responding..."
		}
		r.mu.Unlock()
		if wasShowing {
			r.publish(ctx)
		}
		return
	}
	prog, ok := chunk["prompt_progress"].(map[string]any)
	if !ok {
		r.mu.Unlock()
		return
	}
	total, hasTotal := asInt(prog["total"])
	if !hasTotal || total <= 0 {
		r.mu.Unlock()
		return
	}
	cache, _ := asInt(prog["cache"])
	processed, _ := asInt(prog["processed"])
	timeMs, _ := asFloat(prog["time_ms"])

	uncachedTotal := max(0, total-cache)
	uncachedProcessed := min(uncachedTotal, max(0, processed-cache))
	now := r.now()
	if !r.prefill.assessed {
		r.prefill.assessed = true
		r.prefill.firstSeenAt = now
		if uncachedTotal > prefillSignificantTokens {
			r.prefill.tracking = true
		}
		r.prefill.previousProcessed = cache
	} else if !r.prefill.tracking && now.Sub(r.prefill.firstSeenAt) > prefillSignificantMs {
		r.prefill.tracking = true
	}
	if !r.prefill.tracking {
		r.mu.Unlock()
		return
	}
	deltaProcessed := processed - r.prefill.previousProcessed
	deltaMs := timeMs - r.prefill.previousTimeMs
	ratePerSec := 0.0
	if deltaProcessed > 0 && deltaMs > 0 {
		ratePerSec = float64(deltaProcessed) / (deltaMs / 1000.0)
	}
	remaining := max(0, total-processed)
	etaSec := 0.0
	if ratePerSec > 0 && remaining > 0 {
		etaSec = float64(remaining) / ratePerSec
	}
	pct := 1.0
	if uncachedTotal > 0 {
		pct = float64(uncachedProcessed) / float64(uncachedTotal)
	}
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		pct = 0
	}
	r.prefill.snapshot = &PrefillSnapshot{
		Active:     true,
		Processed:  uncachedProcessed,
		Total:      uncachedTotal,
		Percent:    pct,
		RatePerSec: ratePerSec,
		EtaSec:     etaSec,
	}
	r.prefill.previousProcessed = processed
	r.prefill.previousTimeMs = timeMs
	r.workingLabel = fmt.Sprintf("Prefilling %d%%...", int(math.Round(pct*100)))
	isTransition := !wasShowing || pct >= 1.0
	shouldPublish := isTransition || r.lastPrefillPublish.IsZero() || now.Sub(r.lastPrefillPublish) >= prefillPublishInterval
	if shouldPublish {
		r.lastPrefillPublish = now
	}
	r.mu.Unlock()
	if shouldPublish {
		r.publish(ctx)
	}
}

func (r *Runtime) reconstructFromBranch(ctx sdk.Context) {
	entries, err := ctx.SessionManager().GetBranch(nil)
	if err != nil {
		return
	}
	var todos []NormalizedTodo
	var recap SessionRecap
	for _, entry := range entries {
		entryType, _ := entry["type"].(string)
		customType, _ := entry["customType"].(string)
		data, _ := entry["data"].(map[string]any)
		msg, _ := entry["message"].(map[string]any)
		if entryType == "custom" && customType == SessionGoalEntry && data != nil {
			if text, ok := data["text"].(string); ok {
				recap.Goal = NormalizeGoal(text)
				recap.GoalSource = "goal"
				recap.AutoRegenerate = false
			} else if data["text"] == nil {
				recap.Goal = ""
				recap.GoalSource = ""
			}
			if regen, ok := data["regenerate"].(bool); ok && regen {
				recap.AutoRegenerate = true
			}
		}
		if entryType == "custom" && customType == SessionRecapEntry && data != nil {
			if about, ok := data["about"].(string); ok && recap.Goal == "" {
				recap.Goal = NormalizeGoal(about)
				recap.GoalSource = "summary"
			}
			if st, ok := data["status"].(string); ok && st != "" {
				recap.Status = NormalizeGoal(st)
				recap.StatusSource = "summary"
			}
			if model, ok := data["model"].(string); ok {
				recap.Model = model
			}
		}
		if entryType == "message" && msg != nil {
			role, _ := msg["role"].(string)
			toolName, _ := msg["toolName"].(string)
			isErr, _ := msg["isError"].(bool)
			if role == "toolResult" && toolName == "todo" && !isErr {
				if parsed, ok := TodosFromDetails(msg["details"]); ok {
					todos = parsed
				}
			}
		}
	}
	r.mu.Lock()
	r.todos = todos
	r.sessionRecap = recap
	r.mu.Unlock()
}

func (r *Runtime) refreshWorkspacePulse(ctx sdk.Context) {
	if !isTUIMode(ctx) {
		return
	}
	r.mu.Lock()
	if !r.enabled || !r.projectTrusted || r.cwd == "" {
		r.mu.Unlock()
		return
	}
	if r.pulseInFlight {
		r.pulsePending = true
		r.mu.Unlock()
		return
	}
	r.pulseInFlight = true
	r.mu.Unlock()

	go func() {
		for {
			r.mu.Lock()
			cwd := r.cwd
			knownRoot := r.workspaceRoot
			runner := r.gitRunner
			enabled := r.enabled
			trusted := r.projectTrusted
			r.pulsePending = false
			r.mu.Unlock()

			if !enabled || !trusted || cwd == "" {
				r.mu.Lock()
				r.pulseInFlight = false
				r.mu.Unlock()
				return
			}

			inspection := InspectWorkspacePulseWithRoot(context.Background(), cwd, knownRoot, runner)

			r.mu.Lock()
			r.workspacePulse = inspection.Pulse
			if inspection.Root != "" {
				r.workspaceRoot = inspection.Root
			} else if inspection.Pulse.Status == PulseNotRepo {
				r.workspaceRoot = ""
			}
			again := r.pulsePending && r.enabled && r.projectTrusted && r.cwd != ""
			if !again {
				r.pulseInFlight = false
			}
			r.mu.Unlock()

			r.publish(ctx)

			if !again {
				return
			}
		}
	}()
}

// UserConfigPath returns the runtime's configured user config file path.
func (r *Runtime) UserConfigPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.userConfigPath
}

// ApplyConfig updates the runtime's config, normalizes it, and publishes state.
func (r *Runtime) ApplyConfig(cfg Config, ctx sdk.Context) {
	normalizeConfig(&cfg)
	r.mu.Lock()
	r.config = cfg
	r.mu.Unlock()
	r.publish(ctx)
}

// SaveUserConfigPatch persists a partial patch to the runtime's user config file.
func (r *Runtime) SaveUserConfigPatch(patch map[string]any) error {
	r.mu.Lock()
	path := r.userConfigPath
	r.mu.Unlock()
	return SaveUserConfigPatch(path, patch)
}

// Snapshot builds a copy of the current PublishedState.
func (r *Runtime) Snapshot() PublishedState {
	r.mu.Lock()
	defer r.mu.Unlock()
	todos := make([]NormalizedTodo, len(r.todos))
	copy(todos, r.todos)
	tools := make([]string, len(r.activeTools))
	copy(tools, r.activeTools)
	var prefillCopy *PrefillSnapshot
	if r.prefill.snapshot != nil {
		cp := *r.prefill.snapshot
		prefillCopy = &cp
	}
	cfg := r.config
	if r.shortcutPlanSet {
		if r.shortcutPlan.Open != "" {
			cfg.Shortcut = r.shortcutPlan.Open
		} else {
			cfg.Shortcut = DefaultConfig().Shortcut
		}
		cfg.ResizeShortcut = r.shortcutPlan.Resize
		cfg.ToggleShortcut = r.shortcutPlan.Toggle
	}
	var subCopy *SubagentUsageSnapshot
	if len(r.subagentUsage.Runs) > 0 || r.subagentUsage.Pending > 0 || r.subagentUsage.Unavailable > 0 || len(r.subagentUsage.CostHistory) > 0 {
		cp := r.subagentUsage
		subCopy = &cp
	}
	recap := r.sessionRecap
	if r.recapRunner != nil && r.recapRunner.IsRunning() {
		recap.Summarizing = true
	}
	return PublishedState{
		Enabled:         r.enabled,
		SidebarVisible:  r.sidebarVisible,
		SidebarMode:     r.sidebarMode,
		Activity:        r.activity,
		WorkingLabel:    r.workingLabel,
		Prefill:         prefillCopy,
		Config:          cfg,
		RunActivity:     r.runActivity.Snapshot(),
		WorkspacePulse:  r.workspacePulse,
		Todos:           todos,
		SessionRecap:    recap,
		SubagentUsage:   subCopy,
		ActiveToolNames: tools,
		AvailableTools:  r.availableTools,
	}
}

func (r *Runtime) refreshTools(ctx sdk.Context) {
	if active, err := ctx.GetActiveTools(); err == nil {
		r.mu.Lock()
		r.activeTools = active
		r.mu.Unlock()
	}
	if all, err := ctx.GetAllTools(); err == nil {
		r.mu.Lock()
		r.availableTools = len(all)
		r.mu.Unlock()
	}
}

func (r *Runtime) clearStatus(ctx sdk.Context) {
	if !isTUIMode(ctx) || os.Getenv("PIG_ATELIER_STOCK_TUI") == "1" {
		return
	}
	r.publishMu.Lock()
	defer r.publishMu.Unlock()
	r.lastPublishedJSON = nil
	ctx.ClearStatus(StateStatusKey)
}

var disabledStatePayload = []byte(`{"enabled":false,"sidebarVisible":false,"activity":"ready"}`)

func (r *Runtime) publish(ctx sdk.Context) {
	if !isTUIMode(ctx) || os.Getenv("PIG_ATELIER_STOCK_TUI") == "1" {
		return
	}
	r.publishMu.Lock()
	defer r.publishMu.Unlock()

	r.mu.Lock()
	enabled := r.enabled
	r.mu.Unlock()

	var data []byte
	if !enabled {
		data = disabledStatePayload
	} else {
		snap := r.Snapshot()
		var err error
		data, err = json.Marshal(snap)
		if err != nil {
			return
		}
	}
	if bytes.Equal(data, r.lastPublishedJSON) {
		return
	}
	r.lastPublishedJSON = append(r.lastPublishedJSON[:0], data...)
	ctx.SetStatus(StateStatusKey, StatePrefix+string(data))
}

// HandleCommand processes `/atelier ...` subcommands.
func (r *Runtime) HandleCommand(ctx sdk.Context, rawArgs string) error {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" {
		return r.openControlCenter(ctx)
	}

	// Preserve goal casing/spacing.
	lower := strings.ToLower(trimmed)
	if lower == "goal" || strings.HasPrefix(lower, "goal ") || strings.HasPrefix(lower, "goal\t") {
		goalText := strings.TrimSpace(trimmed[4:])
		return r.handleGoalCommand(ctx, goalText)
	}

	fields := strings.Fields(lower)
	action := fields[0]
	rest := fields[1:]

	switch action {
	case "sidebar":
		return r.handleSidebarCommand(ctx, rest)
	case "settings":
		page := "general"
		if len(rest) == 1 {
			page = rest[0]
		} else if len(rest) > 1 {
			ctx.Notify("Usage: /atelier settings [general|rail|sidebar|recap]", "warning")
			return nil
		}
		if page != "general" && page != "rail" && page != "sidebar" && page != "recap" {
			ctx.Notify("Usage: /atelier settings [general|rail|sidebar|recap]", "warning")
			return nil
		}
		return r.openSettingsMenu(ctx, page)
	case "display":
		if len(rest) > 0 {
			ctx.Notify("Usage: /atelier display", "warning")
			return nil
		}
		return r.openSettingsMenu(ctx, "rail")
	case "preset":
		if len(rest) != 1 {
			ctx.Notify("Usage: /atelier preset <editorial|minimal|classic>", "warning")
			return nil
		}
		return r.applyPreset(ctx, PresetName(rest[0]))
	case "enable":
		r.mu.Lock()
		r.enabled = true
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Pi Atelier enabled", "info")
		return nil
	case "disable":
		r.mu.Lock()
		r.enabled = false
		r.sidebarVisible = false
		r.workingLabel = ""
		r.prefill.reset()
		r.runActivity.ResetResponse()
		r.mu.Unlock()
		r.notifier.Reset()
		r.publish(ctx)
		ctx.Notify("Pi Atelier disabled", "info")
		return nil
	case "usage":
		return r.openSubagentUsageView(ctx)
	default:
		return r.openControlCenter(ctx)
	}
}

func (r *Runtime) handleGoalCommand(ctx sdk.Context, rawText string) error {
	if strings.EqualFold(strings.TrimSpace(rawText), "auto") {
		_ = ctx.AppendEntry(SessionGoalEntry, map[string]any{"text": nil, "regenerate": true})
		r.mu.Lock()
		r.sessionRecap.Goal = ""
		r.sessionRecap.GoalSource = ""
		r.sessionRecap.AutoRegenerate = true
		recapOn := r.config.SessionRecap
		r.mu.Unlock()
		r.publish(ctx)
		if recapOn {
			ctx.Notify("Goal will be written again after the next run", "info")
		} else {
			ctx.Notify("Goal cleared (turn on Session recap in /atelier settings recap)", "info")
		}
		return nil
	}
	goal := NormalizeGoal(rawText)
	if goal == "" {
		_ = ctx.AppendEntry(SessionGoalEntry, map[string]any{"text": nil})
		r.mu.Lock()
		r.sessionRecap.Goal = ""
		r.sessionRecap.GoalSource = ""
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Goal cleared", "info")
		return nil
	}
	_ = ctx.AppendEntry(SessionGoalEntry, map[string]any{"text": goal})
	r.mu.Lock()
	r.sessionRecap.Goal = goal
	r.sessionRecap.GoalSource = "goal"
	r.sessionRecap.AutoRegenerate = false
	r.mu.Unlock()
	r.publish(ctx)
	ctx.Notify("Goal: "+goal, "info")
	return nil
}

func (r *Runtime) handleSidebarCommand(ctx sdk.Context, args []string) error {
	r.mu.Lock()
	enabled := r.enabled
	r.mu.Unlock()
	if !enabled && (len(args) == 0 || args[0] != "off") {
		ctx.Notify("Enable Pi Atelier with /atelier enable before showing its sidebar", "info")
		return nil
	}
	if len(args) == 0 {
		r.mu.Lock()
		r.sidebarVisible = !r.sidebarVisible
		vis := r.sidebarVisible
		mode := r.sidebarMode
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Sidebar: "+sidebarStatusText(vis, mode), "info")
		return nil
	}
	switch args[0] {
	case "toggle":
		r.toggleSidebar(ctx)
	case "on":
		r.mu.Lock()
		r.sidebarVisible = true
		mode := r.sidebarMode
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Sidebar: "+sidebarStatusText(true, mode), "info")
	case "off":
		r.mu.Lock()
		r.sidebarVisible = false
		mode := r.sidebarMode
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Sidebar: "+sidebarStatusText(false, mode), "info")
	case "auto":
		r.mu.Lock()
		r.sidebarMode = SidebarModeAuto
		vis := r.sidebarVisible
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Sidebar: "+sidebarStatusText(vis, SidebarModeAuto), "info")
	case "manual":
		r.mu.Lock()
		r.sidebarMode = SidebarModeManual
		vis := r.sidebarVisible
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify("Sidebar: "+sidebarStatusText(vis, SidebarModeManual), "info")
	case "tools":
		r.mu.Lock()
		if len(args) == 1 {
			r.config.ShowSidebarToolNames = !r.config.ShowSidebarToolNames
		} else if args[1] == "on" {
			r.config.ShowSidebarToolNames = true
		} else if args[1] == "off" {
			r.config.ShowSidebarToolNames = false
		} else {
			r.mu.Unlock()
			ctx.Notify("Usage: /atelier sidebar tools [on|off]", "warning")
			return nil
		}
		show := r.config.ShowSidebarToolNames
		r.mu.Unlock()
		if err := r.SaveUserConfigPatch(map[string]any{"showSidebarToolNames": show}); err != nil {
			ctx.Notify(fmt.Sprintf("Could not save setting: %v", err), "warning")
		}
		r.publish(ctx)
		if show {
			ctx.Notify("Sidebar tool names: shown", "info")
		} else {
			ctx.Notify("Sidebar tool names: hidden", "info")
		}
	case "width":
		if len(args) != 2 {
			ctx.Notify("Usage: /atelier sidebar width <28-72>", "warning")
			return nil
		}
		var w int
		if _, err := fmt.Sscanf(args[1], "%d", &w); err != nil {
			ctx.Notify("Usage: /atelier sidebar width <28-72>", "warning")
			return nil
		}
		w = clampInt(w, MinSidebarWidth, MaxSidebarWidth)
		r.mu.Lock()
		r.config.SidebarWidth = w
		r.mu.Unlock()
		if err := r.SaveUserConfigPatch(map[string]any{"sidebarWidth": w}); err != nil {
			ctx.Notify(fmt.Sprintf("Could not save setting: %v", err), "warning")
		}
		r.publish(ctx)
		ctx.Notify(fmt.Sprintf("Sidebar width: %d columns", w), "info")
	case "anchor":
		if len(args) != 2 || (args[1] != "top" && args[1] != "bottom") {
			ctx.Notify("Usage: /atelier sidebar anchor <top|bottom>", "warning")
			return nil
		}
		r.mu.Lock()
		r.config.SidebarAnchor = SidebarAnchor(args[1])
		r.mu.Unlock()
		if err := r.SaveUserConfigPatch(map[string]any{"sidebarAnchor": args[1]}); err != nil {
			ctx.Notify(fmt.Sprintf("Could not save setting: %v", err), "warning")
		}
		r.publish(ctx)
		ctx.Notify("Sidebar anchor: "+args[1], "info")
	case "style":
		if len(args) != 2 || (args[1] != "framed" && args[1] != "minimal") {
			ctx.Notify("Usage: /atelier sidebar style <framed|minimal>", "warning")
			return nil
		}
		r.mu.Lock()
		r.config.SidebarStyle = SidebarStyle(args[1])
		r.mu.Unlock()
		if err := r.SaveUserConfigPatch(map[string]any{"sidebarStyle": args[1]}); err != nil {
			ctx.Notify(fmt.Sprintf("Could not save setting: %v", err), "warning")
		}
		r.publish(ctx)
		ctx.Notify("Sidebar style: "+args[1], "info")
	case "meters":
		if len(args) != 2 || (args[1] != "classic" && args[1] != "gradient") {
			ctx.Notify("Usage: /atelier sidebar meters <classic|gradient>", "warning")
			return nil
		}
		r.mu.Lock()
		r.config.SidebarMeters = SidebarMeters(args[1])
		r.mu.Unlock()
		if err := r.SaveUserConfigPatch(map[string]any{"sidebarMeters": args[1]}); err != nil {
			ctx.Notify(fmt.Sprintf("Could not save setting: %v", err), "warning")
		}
		r.publish(ctx)
		ctx.Notify("Sidebar meters: "+args[1], "info")
	default:
		ctx.Notify("Usage: /atelier sidebar [toggle|auto|manual|on|off|tools|width|anchor|style|meters]", "warning")
	}
	return nil
}

func (r *Runtime) applyPreset(ctx sdk.Context, preset PresetName) error {
	if preset != PresetEditorial && preset != PresetMinimal && preset != PresetClassic {
		ctx.Notify("Usage: /atelier preset <editorial|minimal|classic>", "warning")
		return nil
	}
	r.mu.Lock()
	r.config.ApplyPreset(preset)
	density := r.config.Density
	segLayout := r.config.SegmentLayout
	r.mu.Unlock()
	if err := r.SaveUserConfigPatch(map[string]any{
		"preset":        preset,
		"density":       density,
		"segmentLayout": segLayout,
	}); err != nil {
		ctx.Notify(fmt.Sprintf("Could not save preset: %v", err), "warning")
	}
	r.publish(ctx)
	ctx.Notify("Status rail preset: "+string(preset), "info")
	return nil
}

func (r *Runtime) toggleSidebar(ctx sdk.Context) {
	r.mu.Lock()
	if !r.enabled {
		r.mu.Unlock()
		ctx.Notify("Enable Pi Atelier with /atelier enable before showing its sidebar", "info")
		return
	}
	r.sidebarVisible = !r.sidebarVisible
	vis := r.sidebarVisible
	mode := r.sidebarMode
	r.mu.Unlock()
	r.publish(ctx)
	ctx.Notify("Sidebar: "+sidebarStatusText(vis, mode), "info")
}

func (r *Runtime) handleResizeShortcut(ctx sdk.Context) error {
	r.mu.Lock()
	enabled := r.enabled
	vis := r.sidebarVisible
	w := r.config.SidebarWidth
	r.mu.Unlock()
	if !enabled || !vis {
		ctx.Notify("Show the Atelier sidebar first (/atelier sidebar on)", "info")
		return nil
	}
	ctx.Notify(fmt.Sprintf("Sidebar width: %d cols — drag divider or use /atelier sidebar width <28-72>", w), "info")
	return nil
}

func (r *Runtime) openControlCenter(ctx sdk.Context) error {
	if !isTUIMode(ctx) {
		ctx.Notify("Pi Atelier Control Center requires TUI mode", "warning")
		return nil
	}
	r.refreshTools(ctx)
	for {
		cc := NewControlCenterOverlay(r, ctx)
		res, err := ctx.Custom(cc, sdk.RemoteOverlayOptions{
			Overlay: true,
			OverlayOptions: &sdk.OverlayOptions{
				Anchor: "center",
			},
		})
		if err != nil {
			ctx.Notify(fmt.Sprintf("Could not open Atelier Control Center: %v", err), "warning")
			return nil
		}
		act := decodeControlCenterAction(res)
		if act.Kind == "settings" {
			_ = r.openSettingsMenu(ctx, act.Page)
			continue
		}
		if act.Kind == "usage" {
			_ = r.openSubagentUsageView(ctx)
			continue
		}
		return nil
	}
}

func (r *Runtime) openSubagentUsageView(ctx sdk.Context) error {
	if !isTUIMode(ctx) {
		snap := r.Snapshot()
		ctx.Notify(fmt.Sprintf("Atelier activity: %d completed tools, %d failed tools", snap.RunActivity.CompletedCount, snap.RunActivity.FailedCount), "info")
		return nil
	}
	r.refreshSubagentUsage(ctx)
	ov := NewSubagentUsageOverlay(r, ctx)
	_, err := ctx.Custom(ov, sdk.RemoteOverlayOptions{
		Overlay: true,
		OverlayOptions: &sdk.OverlayOptions{
			Anchor: "center",
		},
	})
	if err != nil {
		ctx.Notify(fmt.Sprintf("Could not open Subagent Usage view: %v", err), "warning")
	}
	return nil
}

func (r *Runtime) cancelRecap() {
	r.mu.Lock()
	r.recapGen++
	runner := r.recapRunner
	r.mu.Unlock()
	if runner != nil {
		runner.Cancel()
	}
}

func (r *Runtime) requestSessionRecap(ctx sdk.Context, modelSetting string) {
	if !isTUIMode(ctx) {
		return
	}
	r.mu.Lock()
	gen := r.recapGen
	if r.recapRunner == nil {
		r.recapRunner = NewRecapRunner(RecapRunnerOptions{
			Save: func(entry StoredRecapEntry) {
				_ = ctx.AppendEntry("pi-atelier:recap", entry)
				r.mu.Lock()
				if entry.About != "" && r.sessionRecap.GoalSource != "manual" {
					r.sessionRecap.Goal = entry.About
					r.sessionRecap.GoalSource = "summary"
				}
				if entry.Status != "" {
					r.sessionRecap.Status = entry.Status
					r.sessionRecap.StatusSource = "summary"
				}
				r.sessionRecap.Model = entry.Model
				if entry.Usage != nil {
					r.sessionRecap.Cost = entry.Usage.Cost
				}
				r.sessionRecap.Subscription = entry.Subscription
				r.sessionRecap.Summarizing = false
				r.mu.Unlock()
				r.publish(ctx)
			},
			IsCurrent: func() bool {
				r.mu.Lock()
				defer r.mu.Unlock()
				return r.enabled && r.recapGen == gen
			},
			OnStateChange: func() {
				r.publish(ctx)
			},
			OnWarning: func(msg string) {
				ctx.Notify(msg, "warning")
			},
		})
	}
	runner := r.recapRunner
	r.mu.Unlock()

	runner.Request(RecapRunRequest{
		Ctx:          ctx,
		ModelSetting: modelSetting,
	})
}

func (r *Runtime) onSubagentEvent(ctx sdk.Context, raw any) {
	refs := SubagentMetadataReferences(raw)
	if len(refs.RunIDs) == 0 && len(refs.Paths) == 0 && len(refs.AsyncDirs) == 0 {
		return
	}
	r.mu.Lock()
	r.subagentLiveRefs = append(r.subagentLiveRefs, refs)
	if len(r.subagentLiveRefs) > 64 {
		r.subagentLiveRefs = r.subagentLiveRefs[len(r.subagentLiveRefs)-64:]
	}
	r.mu.Unlock()
	r.refreshSubagentUsage(ctx)
}

func (r *Runtime) refreshSubagentUsage(ctx sdk.Context) {
	if !isTUIMode(ctx) {
		return
	}
	r.mu.Lock()
	if !r.enabled || !r.projectTrusted {
		r.mu.Unlock()
		return
	}
	if r.subagentInFlight {
		r.subagentPending = true
		r.mu.Unlock()
		return
	}
	r.subagentInFlight = true
	liveRefs := append([]MetadataReferences(nil), r.subagentLiveRefs...)
	r.mu.Unlock()

	go func() {
		for {
			var entries []map[string]any
			if raw, err := ctx.SessionManager().GetBranch(nil); err == nil {
				entries = raw
			}
			bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			snap := CollectSubagentUsage(bgCtx, entries, liveRefs)
			cancel()

			r.mu.Lock()
			r.subagentUsage = snap
			again := r.subagentPending && r.enabled && r.projectTrusted
			r.subagentPending = false
			if again {
				liveRefs = append([]MetadataReferences(nil), r.subagentLiveRefs...)
			} else {
				r.subagentInFlight = false
			}
			r.mu.Unlock()

			r.publish(ctx)
			if !again {
				return
			}
		}
	}()
}

func (r *Runtime) openSettingsMenu(ctx sdk.Context, page string) error {
	if !isTUIMode(ctx) {
		ctx.Notify("Pi Atelier Settings require TUI mode", "warning")
		return nil
	}
	ws := NewSettingsWorkspaceOverlay(r, func() { r.publish(ctx) }, page)
	if h := ctx.Height(); h > 0 {
		ws.SetViewportHeight(h)
	}
	ws.SetHeightProvider(ctx.Height)
	_, err := ctx.Custom(ws, sdk.RemoteOverlayOptions{
		Overlay: true,
		OverlayOptions: &sdk.OverlayOptions{
			Anchor: "center",
		},
	})
	if err != nil {
		ctx.Notify(fmt.Sprintf("Could not open Atelier Settings: %v", err), "warning")
	}
	return nil
}

func decodeControlCenterAction(v any) controlCenterAction {
	if act, ok := v.(controlCenterAction); ok {
		return act
	}
	if m, ok := v.(map[string]any); ok {
		kind, _ := m["Kind"].(string)
		if kind == "" {
			kind, _ = m["kind"].(string)
		}
		page, _ := m["Page"].(string)
		if page == "" {
			page, _ = m["page"].(string)
		}
		return controlCenterAction{Kind: kind, Page: page}
	}
	return controlCenterAction{Kind: "close"}
}

func isTUIMode(ctx sdk.Context) bool {
	mode := ctx.Mode()
	return mode == "" || mode == "tui"
}

func isAbortedEvent(ctx sdk.Context, data map[string]any, msg map[string]any) bool {
	if aborted, ok := data["aborted"].(bool); ok && aborted {
		return true
	}
	if msg != nil {
		if aborted, ok := msg["aborted"].(bool); ok && aborted {
			return true
		}
		if stopReason, _ := msg["stopReason"].(string); stopReason == "aborted" {
			return true
		}
	}
	if sig := ctx.Signal(); sig != nil && sig.Err() != nil {
		return true
	}
	return false
}

func providerAllowed(provider string, allowed []string) bool {
	for _, p := range allowed {
		if strings.EqualFold(strings.TrimSpace(p), provider) {
			return true
		}
	}
	return false
}

func isGenerationStartChunk(chunk map[string]any) bool {
	choices, ok := chunk["choices"].([]any)
	if !ok || len(choices) == 0 {
		return false
	}
	choice, ok := choices[0].(map[string]any)
	if !ok {
		return false
	}
	if choice["finish_reason"] != nil {
		return true
	}
	delta, ok := choice["delta"].(map[string]any)
	if !ok || delta == nil {
		return false
	}
	if s, ok := delta["content"].(string); ok && len(s) > 0 {
		return true
	}
	if _, ok := delta["content"].([]any); ok {
		return true
	}
	if _, ok := delta["tool_calls"].([]any); ok {
		return true
	}
	if s, ok := delta["reasoning_content"].(string); ok && len(s) > 0 {
		return true
	}
	if s, ok := delta["reasoning"].(string); ok && len(s) > 0 {
		return true
	}
	return false
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func sidebarStatusText(visible bool, mode SidebarMode) string {
	state := "off"
	if visible {
		state = "shown"
	}
	return fmt.Sprintf("%s (%s)", state, mode)
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func markCurrent(v bool) string {
	if v {
		return "active"
	}
	return "select"
}

func estimateMessageTokens(raw any) int {
	msg, ok := raw.(map[string]any)
	if !ok {
		return 0
	}
	chars := 0
	switch content := msg["content"].(type) {
	case string:
		chars = len(content)
	case []any:
		for _, part := range content {
			m, ok := part.(map[string]any)
			if !ok {
				continue
			}
			switch t, _ := m["type"].(string); t {
			case "text":
				if txt, ok := m["text"].(string); ok {
					chars += len(txt)
				}
			case "thinking":
				if txt, ok := m["thinking"].(string); ok {
					chars += len(txt)
				}
			case "toolCall":
				if args, ok := m["arguments"].(string); ok {
					chars += len(args)
				} else if argsMap, ok := m["arguments"].(map[string]any); ok {
					if b, err := json.Marshal(argsMap); err == nil {
						chars += len(b)
					}
				}
			}
		}
	}
	if chars == 0 {
		return 0
	}
	// ~4 chars per token heuristic matching Pi's streaming token estimate.
	est := chars / 4
	if est < 1 {
		est = 1
	}
	return est
}

func extractAssistantText(msg map[string]any) string {
	switch content := msg["content"].(type) {
	case string:
		return content
	case []any:
		var b strings.Builder
		for _, part := range content {
			m, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := m["type"].(string); t == "text" {
				if txt, ok := m["text"].(string); ok {
					if b.Len() > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(txt)
				}
			}
		}
		return b.String()
	default:
		return ""
	}
}
