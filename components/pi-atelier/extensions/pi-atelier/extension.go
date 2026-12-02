package piatelier

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

const (
	StateStatusKey = "pi-atelier"
	StatePrefix    = "atelier-state:"
)

// PublishedState is the JSON snapshot published via ctx.SetStatus(StateStatusKey, ...)
// so the D91 Atelier frontend renders the live sidebar, status rail, and overlays
// without tight coupling.
type PublishedState struct {
	Enabled         bool                `json:"enabled"`
	SidebarVisible  bool                `json:"sidebarVisible"`
	SidebarMode     SidebarMode         `json:"sidebarMode"`
	Activity        string              `json:"activity"`
	Config          Config              `json:"config"`
	RunActivity     RunActivitySnapshot `json:"runActivity"`
	WorkspacePulse  WorkspacePulse      `json:"workspacePulse"`
	Todos           []NormalizedTodo    `json:"todos,omitempty"`
	SessionRecap    SessionRecap        `json:"sessionRecap"`
	ActiveToolNames []string            `json:"activeToolNames,omitempty"`
	AvailableTools  int                 `json:"availableTools,omitempty"`
}

// Runtime owns the extension's mutable session state.
type Runtime struct {
	mu             sync.Mutex
	enabled        bool
	sidebarVisible bool
	sidebarMode    SidebarMode
	activity       string
	providerFailed bool
	cwd            string
	userConfigPath string
	config         Config
	runActivity    *RunActivityTracker
	workspacePulse WorkspacePulse
	todos          []NormalizedTodo
	sessionRecap   SessionRecap
	activeTools    []string
	availableTools int
	notifier       *CompletionNotifier
	gitRunner      GitRunner
	now            func() time.Time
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

// Register wires all lifecycle events, /atelier command, and F6 shortcut onto ext.
func (r *Runtime) Register(ext *sdk.Extension) {
	ext.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.onSessionStart(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionTree, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.onSessionTree(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.mu.Lock()
		r.providerFailed = false
		r.activity = "working"
		r.runActivity.StartRun()
		r.mu.Unlock()
		r.notifier.RunStarted()
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventTurnStart, func(ctx sdk.Context, data map[string]any) (any, error) {
		turnIdx, _ := asInt(data["turnIndex"])
		r.mu.Lock()
		r.runActivity.StartTurn(turnIdx)
		r.mu.Unlock()
		r.notifier.RunStarted()
		r.refreshWorkspacePulse(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventBeforeProviderRequest, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.mu.Lock()
		if r.enabled {
			r.runActivity.StartResponse()
		}
		r.mu.Unlock()
		return nil, nil
	})
	ext.OnEvent(sdk.EventMessageUpdate, func(ctx sdk.Context, data map[string]any) (any, error) {
		r.mu.Lock()
		if r.enabled {
			if est := estimateMessageTokens(data["message"]); est > 0 {
				r.runActivity.UpdateResponseEstimate(est)
			}
		}
		r.mu.Unlock()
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
		r.mu.Unlock()
		r.refreshWorkspacePulse(ctx)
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
			r.mu.Lock()
			r.providerFailed = role == "assistant" && stopReason == "error"
			r.mu.Unlock()
		}
		r.refreshWorkspacePulse(ctx)
		r.publish(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventAgentSettled, func(ctx sdk.Context, _ map[string]any) (any, error) {
		r.onAgentSettled(ctx)
		return nil, nil
	})
	ext.OnEvent(sdk.EventSessionShutdown, func(_ sdk.Context, _ map[string]any) (any, error) {
		r.notifier.Reset()
		return nil, nil
	})

	ext.RegisterCommand("atelier", sdk.CommandOptions{
		Description: "Open or control the Pi Atelier status rail and activity sidebar",
		Handler: func(ctx sdk.Context, args string) error {
			return r.HandleCommand(ctx, args)
		},
	})
}

func (r *Runtime) onSessionStart(ctx sdk.Context) {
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
	cfg, warnings := LoadConfigFromPaths(userPath, projectPath, true)
	for _, w := range warnings {
		ctx.Notify(w, "warning")
	}

	activeTools, _ := ctx.GetActiveTools()
	allTools, _ := ctx.GetAllTools()

	r.mu.Lock()
	r.cwd = cwd
	r.userConfigPath = userPath
	r.config = cfg
	r.sidebarVisible = cfg.ShowSidebarOnStartup
	r.sidebarMode = SidebarModeManual
	r.runActivity = NewRunActivityTracker(cwd, r.now)
	r.activeTools = activeTools
	r.availableTools = len(allTools)
	r.mu.Unlock()

	r.reconstructFromBranch(ctx)
	r.refreshWorkspacePulse(ctx)
	r.publish(ctx)
}

func (r *Runtime) onSessionTree(ctx sdk.Context) {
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

func (r *Runtime) onAgentSettled(ctx sdk.Context) {
	r.mu.Lock()
	r.runActivity.Settle()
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
	r.mu.Unlock()

	r.publish(ctx)

	if enabled && notifyOn {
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

func (r *Runtime) reconstructFromBranch(ctx sdk.Context) {
	entries, err := ctx.GetEntries()
	if err != nil {
		return
	}
	var todos []NormalizedTodo
	var recap SessionRecap
	for _, raw := range entries {
		var entry struct {
			Type       string         `json:"type"`
			CustomType string         `json:"customType"`
			Data       map[string]any `json:"data"`
			Message    map[string]any `json:"message"`
		}
		if json.Unmarshal(raw, &entry) != nil {
			continue
		}
		if entry.Type == "custom" && entry.CustomType == SessionGoalEntry && entry.Data != nil {
			if text, ok := entry.Data["text"].(string); ok {
				recap.Goal = NormalizeGoal(text)
				recap.GoalSource = "goal"
				recap.AutoRegenerate = false
			} else if entry.Data["text"] == nil {
				recap.Goal = ""
				recap.GoalSource = ""
			}
			if regen, ok := entry.Data["regenerate"].(bool); ok && regen {
				recap.AutoRegenerate = true
			}
		}
		if entry.Type == "custom" && entry.CustomType == SessionRecapEntry && entry.Data != nil {
			if about, ok := entry.Data["about"].(string); ok && recap.Goal == "" {
				recap.Goal = NormalizeGoal(about)
				recap.GoalSource = "summary"
			}
			if st, ok := entry.Data["status"].(string); ok && st != "" {
				recap.Status = NormalizeGoal(st)
				recap.StatusSource = "summary"
			}
			if model, ok := entry.Data["model"].(string); ok {
				recap.Model = model
			}
		}
		if entry.Type == "message" && entry.Message != nil {
			role, _ := entry.Message["role"].(string)
			toolName, _ := entry.Message["toolName"].(string)
			isErr, _ := entry.Message["isError"].(bool)
			if role == "toolResult" && toolName == "todo" && !isErr {
				if parsed, ok := TodosFromDetails(entry.Message["details"]); ok {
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
	r.mu.Lock()
	cwd := r.cwd
	runner := r.gitRunner
	r.mu.Unlock()
	if cwd == "" {
		return
	}
	pulse := InspectWorkspacePulse(context.Background(), cwd, runner)
	r.mu.Lock()
	r.workspacePulse = pulse
	r.mu.Unlock()
}

// Snapshot builds a copy of the current PublishedState.
func (r *Runtime) Snapshot() PublishedState {
	r.mu.Lock()
	defer r.mu.Unlock()
	todos := make([]NormalizedTodo, len(r.todos))
	copy(todos, r.todos)
	tools := make([]string, len(r.activeTools))
	copy(tools, r.activeTools)
	return PublishedState{
		Enabled:         r.enabled,
		SidebarVisible:  r.sidebarVisible,
		SidebarMode:     r.sidebarMode,
		Activity:        r.activity,
		Config:          r.config,
		RunActivity:     r.runActivity.Snapshot(),
		WorkspacePulse:  r.workspacePulse,
		Todos:           todos,
		SessionRecap:    r.sessionRecap,
		ActiveToolNames: tools,
		AvailableTools:  r.availableTools,
	}
}

func (r *Runtime) publish(ctx sdk.Context) {
	snap := r.Snapshot()
	data, err := json.Marshal(snap)
	if err != nil {
		return
	}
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
		r.runActivity.ResetResponse()
		r.mu.Unlock()
		r.notifier.Reset()
		r.publish(ctx)
		ctx.Notify("Pi Atelier disabled", "info")
		return nil
	case "usage":
		snap := r.Snapshot()
		ctx.Notify(fmt.Sprintf("Atelier activity: %d completed tools, %d failed tools", snap.RunActivity.CompletedCount, snap.RunActivity.FailedCount), "info")
		return nil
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
		ctx.Notify(sidebarStatusText(vis, mode), "info")
		return nil
	}
	switch args[0] {
	case "on":
		r.mu.Lock()
		r.sidebarVisible = true
		mode := r.sidebarMode
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify(sidebarStatusText(true, mode), "info")
	case "off":
		r.mu.Lock()
		r.sidebarVisible = false
		mode := r.sidebarMode
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify(sidebarStatusText(false, mode), "info")
	case "auto":
		r.mu.Lock()
		r.sidebarMode = SidebarModeAuto
		vis := r.sidebarVisible
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify(sidebarStatusText(vis, SidebarModeAuto), "info")
	case "manual":
		r.mu.Lock()
		r.sidebarMode = SidebarModeManual
		vis := r.sidebarVisible
		r.mu.Unlock()
		r.publish(ctx)
		ctx.Notify(sidebarStatusText(vis, SidebarModeManual), "info")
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
		cfg := r.config
		path := r.userConfigPath
		r.mu.Unlock()
		if path != "" {
			_ = SaveConfig(path, cfg)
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
		cfg := r.config
		path := r.userConfigPath
		r.mu.Unlock()
		if path != "" {
			_ = SaveConfig(path, cfg)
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
		cfg := r.config
		path := r.userConfigPath
		r.mu.Unlock()
		if path != "" {
			_ = SaveConfig(path, cfg)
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
		cfg := r.config
		path := r.userConfigPath
		r.mu.Unlock()
		if path != "" {
			_ = SaveConfig(path, cfg)
		}
		r.publish(ctx)
		ctx.Notify("Sidebar style: "+args[1], "info")
	default:
		ctx.Notify("Usage: /atelier sidebar [auto|manual|on|off|tools|width|anchor|style]", "warning")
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
	cfg := r.config
	path := r.userConfigPath
	r.mu.Unlock()
	if path != "" {
		_ = SaveConfig(path, cfg)
	}
	r.publish(ctx)
	ctx.Notify("Status rail preset: "+string(preset), "info")
	return nil
}

func (r *Runtime) openControlCenter(ctx sdk.Context) error {
	r.mu.Lock()
	cfg := r.config
	vis := r.sidebarVisible
	mode := r.sidebarMode
	r.mu.Unlock()

	options := []string{
		fmt.Sprintf("Sidebar: %s (toggle)", sidebarStatusText(vis, mode)),
		fmt.Sprintf("Sidebar mode: %s (switch auto/manual)", mode),
		fmt.Sprintf("Status rail preset: %s", cfg.Preset),
		"Settings: General (font, footer, notifications)",
		"Settings: Status rail (presets & density)",
		"Settings: Sidebar (style, anchor, reserved rows, panels)",
		"Settings: Session recap",
	}
	choice, ok, err := ctx.Select("Pi Atelier Control Center", options)
	if err != nil || !ok {
		return nil
	}
	selected, _ := choice.(string)
	switch selected {
	case options[0]:
		return r.handleSidebarCommand(ctx, nil)
	case options[1]:
		if mode == SidebarModeManual {
			return r.handleSidebarCommand(ctx, []string{"auto"})
		}
		return r.handleSidebarCommand(ctx, []string{"manual"})
	case options[2]:
		next := PresetMinimal
		if cfg.Preset == PresetMinimal {
			next = PresetClassic
		} else if cfg.Preset == PresetClassic {
			next = PresetEditorial
		}
		return r.applyPreset(ctx, next)
	case options[3]:
		return r.openSettingsMenu(ctx, "general")
	case options[4]:
		return r.openSettingsMenu(ctx, "rail")
	case options[5]:
		return r.openSettingsMenu(ctx, "sidebar")
	case options[6]:
		return r.openSettingsMenu(ctx, "recap")
	}
	return nil
}

func (r *Runtime) openSettingsMenu(ctx sdk.Context, page string) error {
	r.mu.Lock()
	cfg := r.config
	r.mu.Unlock()

	var options []string
	switch page {
	case "rail":
		options = []string{
			fmt.Sprintf("Preset: editorial (%s)", markCurrent(cfg.Preset == PresetEditorial)),
			fmt.Sprintf("Preset: minimal (%s)", markCurrent(cfg.Preset == PresetMinimal)),
			fmt.Sprintf("Preset: classic (%s)", markCurrent(cfg.Preset == PresetClassic)),
			fmt.Sprintf("Density: %s (toggle)", cfg.Density),
			fmt.Sprintf("Performance (TTFT/TPS): %s (toggle)", onOff(cfg.SegmentVisible(SegmentPerformance))),
		}
	case "sidebar":
		options = []string{
			fmt.Sprintf("Show at startup: %s (toggle)", onOff(cfg.ShowSidebarOnStartup)),
			fmt.Sprintf("Style: %s (toggle framed/minimal)", cfg.SidebarStyle),
			fmt.Sprintf("Anchor: %s (toggle top/bottom)", cfg.SidebarAnchor),
			fmt.Sprintf("Reserve Activity tool rows: %s (toggle)", onOff(cfg.ReserveSidebarToolRows)),
			fmt.Sprintf("Show tool names: %s (toggle)", onOff(cfg.ShowSidebarToolNames)),
			fmt.Sprintf("Session panel: %s (toggle)", onOff(cfg.PanelVisible("session"))),
		}
	case "recap":
		options = []string{
			fmt.Sprintf("Session panel: %s (toggle)", onOff(cfg.PanelVisible("session"))),
			fmt.Sprintf("Session recap: %s (toggle)", onOff(cfg.SessionRecap)),
		}
	default: // general
		options = []string{
			fmt.Sprintf("Nerd Font icons: %s (toggle)", onOff(cfg.NerdFont)),
			fmt.Sprintf("Atelier footer: %s (toggle)", onOff(cfg.ShowFooter)),
			fmt.Sprintf("Completion notifications: %s (toggle)", onOff(cfg.CompletionNotifications)),
		}
	}

	choice, ok, err := ctx.Select("Pi Atelier Settings — "+page, options)
	if err != nil || !ok {
		return nil
	}
	selected, _ := choice.(string)

	r.mu.Lock()
	switch page {
	case "rail":
		switch selected {
		case options[0]:
			r.config.ApplyPreset(PresetEditorial)
		case options[1]:
			r.config.ApplyPreset(PresetMinimal)
		case options[2]:
			r.config.ApplyPreset(PresetClassic)
		case options[3]:
			if r.config.Density == DensityComfortable {
				r.config.Density = DensityCompact
			} else {
				r.config.Density = DensityComfortable
			}
		case options[4]:
			for i := range r.config.SegmentLayout {
				if r.config.SegmentLayout[i].ID == SegmentPerformance {
					r.config.SegmentLayout[i].Visible = !r.config.SegmentLayout[i].Visible
				}
			}
		}
	case "sidebar":
		switch selected {
		case options[0]:
			r.config.ShowSidebarOnStartup = !r.config.ShowSidebarOnStartup
		case options[1]:
			if r.config.SidebarStyle == SidebarStyleFramed {
				r.config.SidebarStyle = SidebarStyleMinimal
			} else {
				r.config.SidebarStyle = SidebarStyleFramed
			}
		case options[2]:
			if r.config.SidebarAnchor == SidebarAnchorTop {
				r.config.SidebarAnchor = SidebarAnchorBottom
			} else {
				r.config.SidebarAnchor = SidebarAnchorTop
			}
		case options[3]:
			r.config.ReserveSidebarToolRows = !r.config.ReserveSidebarToolRows
		case options[4]:
			r.config.ShowSidebarToolNames = !r.config.ShowSidebarToolNames
		case options[5]:
			r.config.SetPanelVisible("session", !r.config.PanelVisible("session"))
		}
	case "recap":
		switch selected {
		case options[0]:
			r.config.SetPanelVisible("session", !r.config.PanelVisible("session"))
		case options[1]:
			r.config.SessionRecap = !r.config.SessionRecap
		}
	default:
		switch selected {
		case options[0]:
			r.config.NerdFont = !r.config.NerdFont
		case options[1]:
			r.config.ShowFooter = !r.config.ShowFooter
		case options[2]:
			r.config.CompletionNotifications = !r.config.CompletionNotifications
		}
	}
	updated := r.config
	path := r.userConfigPath
	r.mu.Unlock()

	if path != "" {
		_ = SaveConfig(path, updated)
	}
	r.publish(ctx)
	ctx.Notify("Atelier settings saved", "info")
	return nil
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
	text := extractAssistantText(msg)
	if len(text) == 0 {
		return 0
	}
	// ~4 chars per token heuristic matching Pi's streaming token estimate.
	est := len(text) / 4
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
