package frontend

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	ternfe "github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend"
	"github.com/stencil-hq/tern-sdk/go/tern"
	"github.com/stencil-hq/tern-sdk/go/tern/ui"
)

const (
	atelierBrandName    = "pig-atelier"
	atelierBrandVersion = "0.1.0"
)

// atelierNativeUIState holds live decoded atelierState and sidebar refresh
// callback shared across native Tern hooks.
type atelierNativeUIState struct {
	mu       sync.Mutex
	refresh  func()
	state    atelierState
	hasState bool
}

func newAtelierNativeUIState() *atelierNativeUIState {
	return &atelierNativeUIState{
		state: defaultAtelierState(),
	}
}

func (u *atelierNativeUIState) setRefresh(fn func()) {
	u.mu.Lock()
	u.refresh = fn
	u.mu.Unlock()
}

func (u *atelierNativeUIState) updateState(st atelierState) {
	u.mu.Lock()
	u.state = st
	u.hasState = true
	u.mu.Unlock()
}

func (u *atelierNativeUIState) cachedState() (atelierState, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state, u.hasState
}

// handleKey forwards Atelier's configured control-center and sidebar-toggle
// shortcuts (frontend.go:265-280) to PiG via Env.Send.
func (u *atelierNativeUIState) handleKey(ev ternfe.KeyEvent) bool {
	st, _ := u.cachedState()
	cfg := st.Config

	// Configured open shortcut + default F6 (\x1b[17~) opens Atelier control center.
	if ev.Raw == "\x1b[17~" || ev.Key.Is("f6") || (cfg.Shortcut != "" && (ev.Key.Is(strings.ToLower(cfg.Shortcut)) || matchesShortcut(ev.Raw, cfg.Shortcut))) {
		if ev.Send != nil {
			ev.Send("/atelier")
		}
		return true
	}

	// Configured toggle shortcut toggles sidebar visibility.
	if cfg.ToggleShortcut != "" && (ev.Key.Is(strings.ToLower(cfg.ToggleShortcut)) || matchesShortcut(ev.Raw, cfg.ToggleShortcut)) {
		if ev.Send != nil {
			ev.Send("/atelier sidebar toggle")
		}
		return true
	}

	return false
}

// atelierNativeFrontend wraps ternfe.FrontendWith so that:
//   - PIG_ATELIER_STOCK_TUI=1 declines both native and ANSI (falling back to PiG's stock TUI).
//   - A nil Getenv on fe.Env (used by unit tests) declines cleanly.
type atelierNativeFrontend struct {
	inner fe.Frontend
}

func newAtelierNativeFrontend() fe.Frontend {
	uiState := newAtelierNativeUIState()
	return atelierNativeFrontend{
		inner: ternfe.FrontendWith(ternfe.Options{
			Brand: &ternfe.Brand{
				Name:    atelierBrandName,
				Version: atelierBrandVersion,
				Welcome: func(ctx ternfe.WelcomeContext) (tern.WireNode, bool) {
					return atelierWelcomeNode(ctx, uiState)
				},
			},
			ToolMapper: atelierToolMapper,
			SideRegion: &ternfe.SideRegion{
				Side:       ui.SideRight,
				Variant:    ui.OverlayEdge,
				Size:       ui.SizeSM,
				Role:       "atelier.sidebar",
				Head:       ui.T("✦ " + atelierBrandName),
				SetRefresh: uiState.setRefresh,
				Nodes: func(ctx ternfe.SideRegionContext) []tern.Element {
					return atelierSideRegionNodes(ctx, uiState)
				},
			},
			WorkingRenderer: func(ctx ternfe.WorkingContext) (tern.Element, bool) {
				return atelierWorkingRenderer(ctx, uiState)
			},
			TurnReceipt: func(ctx ternfe.TurnReceiptContext) (tern.Element, bool) {
				return atelierTurnReceipt(ctx, uiState)
			},
			FormCardRenderer: &ternfe.FormCardRenderer{
				Build:    atelierFormCardBuild,
				OnAction: atelierFormCardAction,
			},
			ToastMapper: atelierToastMapper,
			AssistantTurnFooter: func(ctx ternfe.AssistantTurnContext) (tern.WireNode, bool) {
				return atelierAssistantTurnFooter(ctx, uiState)
			},
			FooterFilter: func(f fe.Footer) fe.Footer {
				return atelierFooterFilter(f, uiState)
			},
			OverlayMapper:   atelierOverlayMapper,
			DockLinesMapper: atelierDockLinesMapper,
			OnKey:           uiState.handleKey,
			StructuredTranscript: fe.StructuredTranscriptOptions{
				Toasts:         true,
				AssistantTurns: true,
				FormCards:      true,
			},
		}),
	}
}

func (f atelierNativeFrontend) Open(env fe.Env) (fe.Session, error) {
	if env.Getenv == nil {
		return nil, nil
	}
	if env.Getenv("PIG_ATELIER_STOCK_TUI") == "1" {
		return nil, nil
	}
	return f.inner.Open(env)
}

// atelierWelcomeNode builds pig-atelier's native Tern welcome card replacing
// PiG's startup header lines, surfacing real atelierState fields when present.
func atelierWelcomeNode(ctx ternfe.WelcomeContext, uiState *atelierNativeUIState) (tern.WireNode, bool) {
	name := strings.TrimSpace(ctx.Name)
	if name == "" {
		name = atelierBrandName
	}
	ver := strings.TrimSpace(ctx.Version)
	head := "✦ " + name
	if ver != "" {
		head += " (v" + strings.TrimPrefix(ver, "v") + ")"
	}

	st, hasState := atelierState{}, false
	if uiState != nil {
		st, hasState = uiState.cachedState()
	}

	children := []tern.WireNode{}
	if hasState {
		var spans []any
		addSep := func() {
			if len(spans) > 0 {
				spans = append(spans, map[string]any{"t": " · ", "s": "dim"})
			}
		}
		if p := strings.TrimSpace(st.Config.Preset); p != "" {
			spans = append(spans, map[string]any{"t": "preset:", "s": "dim"}, map[string]any{"t": p, "s": "accent"})
		}
		if d := strings.TrimSpace(st.Config.Density); d != "" {
			addSep()
			spans = append(spans, map[string]any{"t": "density:", "s": "dim"}, map[string]any{"t": d, "s": "mono"})
		}
		if st.AvailableTools > 0 {
			addSep()
			spans = append(spans, map[string]any{"t": fmt.Sprintf("tools:%d", st.AvailableTools), "s": "muted"})
		}
		if len(spans) > 0 {
			children = append(children, tern.WireNode{
				ID: ctx.ID + ".meta",
				K:  tern.KindText,
				P:  map[string]any{"spans": spans},
			})
		}
	}

	shortcut := defaultControlShortcut
	if hasState && strings.TrimSpace(st.Config.Shortcut) != "" {
		shortcut = strings.TrimSpace(st.Config.Shortcut)
	}
	children = append(children, tern.WireNode{
		ID: ctx.ID + ".sub",
		K:  tern.KindText,
		P: map[string]any{
			"spans": []any{
				map[string]any{"t": "/atelier", "s": "mono"},
				map[string]any{"t": " control center · ", "s": "dim"},
				map[string]any{"t": shortcut, "s": "mono"},
				map[string]any{"t": " open · ", "s": "dim"},
				map[string]any{"t": "/atelier sidebar toggle", "s": "mono"},
				map[string]any{"t": " sidebar", "s": "dim"},
			},
		},
	})

	return tern.WireNode{
		ID: ctx.ID,
		K:  tern.KindCard,
		P: map[string]any{
			"role": "atelier.welcome",
			"head": head,
		},
		C: children,
	}, true
}

// atelierToolMapper maps PiG tool calls to native TSP kinds matching
// renderToolCardLocked (frontend.go:1272-1310).
func atelierToolMapper(id string, tool fe.ToolCard) (ternfe.ToolPresentation, bool) {
	name := strings.ToLower(strings.TrimSpace(tool.Name))
	argStr := func(keys ...string) string {
		if tool.Arguments == nil {
			return ""
		}
		for _, k := range keys {
			if v, ok := tool.Arguments[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	badges := atelierToolStatusBadges(tool.Status)

	if tool.Diff != nil && strings.TrimSpace(tool.Diff.Text) != "" {
		return mapAtelierDiffTool(tool, argStr), true
	}

	switch name {
	case "bash", "shell", "exec", "run_command", "command":
		cmd := oneLineAtelier(argStr("command", "cmd"))
		if cmd == "" {
			cmd = oneLineAtelier(strings.TrimPrefix(strings.TrimSpace(tool.Header), "$ "))
		}
		running := tool.Status == fe.ToolRunning || tool.Status == fe.ToolPending
		props := map[string]any{
			"lang": "bash",
			"presentation": map[string]any{
				"kind":    "command",
				"command": cmd,
				"running": running,
				"output":  tool.Output,
			},
			"preview":    map[string]any{"lines": 6},
			"liveOrigin": running,
		}
		var meta []any
		if tool.Elapsed > 0 {
			meta = append(meta, formatAtelierDuration(tool.Elapsed))
		}
		var body []tern.WireNode
		outText := tool.Output
		if strings.TrimSpace(outText) == "" && len(tool.Result) > 0 {
			outText = strings.Join(tool.Result, "\n")
		}
		if strings.TrimSpace(outText) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindCode,
				P: map[string]any{
					"text": outText,
					"lang": "text",
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindShell,
			Role:       "atelier.tool.shell",
			Title:      "Run command",
			Target:     cmd,
			TargetKind: "command",
			Badges:     badges,
			Meta:       meta,
			Props:      props,
			Body:       body,
		}, true

	case "edit", "write", "apply_patch", "patch", "replace":
		path := argStr("path", "file_path", "filePath")
		title := "Edit file"
		if name == "write" {
			title = "Write file"
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "atelier.tool.edit",
			Title:      title,
			Target:     path,
			TargetKind: "path",
			Badges:     badges,
		}, true

	case "read", "read_file", "view_file":
		path := argStr("path", "file_path", "filePath")
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "atelier.tool.read",
			Title:      "Read file",
			Target:     path,
			TargetKind: "path",
			Badges:     badges,
		}, true

	case "grep", "search", "find", "glob":
		target := argStr("pattern", "query", "path")
		title := "Search"
		if name == "glob" || name == "find" {
			title = "Find files"
		}
		return ternfe.ToolPresentation{
			Kind:   tern.KindTool,
			Role:   "atelier.tool.search",
			Title:  title,
			Target: target,
			Badges: badges,
		}, true
	}

	return ternfe.ToolPresentation{}, false
}

func mapAtelierDiffTool(tool fe.ToolCard, argStr func(...string) string) ternfe.ToolPresentation {
	path := argStr("path", "file_path", "filePath")
	diffText := strings.TrimSpace(tool.Diff.Text)
	adds, dels := countAtelierDiffLines(diffText)
	badges := atelierToolStatusBadges(tool.Status)
	if adds > 0 {
		badges = append(badges, map[string]any{"t": fmt.Sprintf("+%d", adds), "s": "ok"})
	}
	if dels > 0 {
		badges = append(badges, map[string]any{"t": fmt.Sprintf("-%d", dels), "s": "bad"})
	}
	props := map[string]any{
		"patch": diffText,
	}
	if path != "" {
		props["path"] = path
		if lang := atelierLangFromPath(path); lang != "" {
			props["lang"] = lang
		}
	}
	if adds > 0 {
		props["added"] = adds
	}
	if dels > 0 {
		props["removed"] = dels
	}
	return ternfe.ToolPresentation{
		Kind:       tern.KindDiff,
		Role:       "atelier.tool.diff",
		Title:      "Edit file",
		Target:     path,
		TargetKind: "path",
		Badges:     badges,
		Props:      props,
	}
}

// atelierSideRegionNodes builds pig-atelier's right-hand Activity sidebar in
// Tern's layer when enabled, visible, and wide enough (>= minMainCols + minSidebarCols),
// mirroring renderSidebar (layout.go:3071-3182) strictly from real atelierState
// and fe.Footer data.
func atelierSideRegionNodes(ctx ternfe.SideRegionContext, uiState *atelierNativeUIState) []tern.Element {
	if !ctx.HasFooter || ctx.Cols < minMainCols+minSidebarCols {
		return nil
	}
	f := ctx.Footer
	prev := defaultAtelierState()
	if uiState != nil {
		if cached, ok := uiState.cachedState(); ok {
			prev = cached
		}
	}
	st, _, found := extractAtelierState(f.ExtensionStatuses, prev)
	if found && uiState != nil {
		uiState.updateState(st)
	}
	if !st.Enabled || !st.SidebarVisible {
		return nil
	}

	var els []tern.Element

	// Agent & Session KV block.
	var pairs []ui.Pair
	if model := strings.TrimSpace(f.Model); model != "" {
		pairs = append(pairs, ui.Pair{K: ui.T("Model"), V: ui.Spans(ui.Span{T: shortModelName(model), S: "accent"})})
	}
	if tl := strings.TrimSpace(f.ThinkingLevel); tl != "" && tl != "off" {
		pairs = append(pairs, ui.Pair{K: ui.T("Thinking"), V: ui.Spans(ui.Span{T: tl, S: "mono"})})
	}
	if f.Cwd != "" {
		pairs = append(pairs, ui.Pair{K: ui.T("Project"), V: ui.Spans(ui.Span{T: workspaceLabelFromCwd(f.Cwd), S: "mono"})})
	}
	branch := strings.TrimSpace(st.WorkspacePulse.Branch)
	if branch == "" {
		branch = strings.TrimSpace(f.GitBranch)
	}
	if branch != "" {
		br := branch
		if st.WorkspacePulse.Dirty {
			br += "*"
		}
		pairs = append(pairs, ui.Pair{K: ui.T("Branch"), V: ui.Spans(ui.Span{T: br, S: "mono"})})
	}
	if st.WorkspacePulse.LinesAdded > 0 || st.WorkspacePulse.LinesRemoved > 0 {
		pairs = append(pairs, ui.Pair{
			K: ui.T("Changes"),
			V: ui.Spans(
				ui.Span{T: fmt.Sprintf("+%d", st.WorkspacePulse.LinesAdded), S: "ok"},
				ui.Span{T: " ", S: "dim"},
				ui.Span{T: fmt.Sprintf("-%d", st.WorkspacePulse.LinesRemoved), S: "bad"},
			),
		})
	}
	actLabel := strings.TrimSpace(st.Activity)
	if ctx.Working {
		actLabel = "working"
	}
	if actLabel != "" {
		style := "muted"
		if actLabel == "working" {
			style = "warning"
		}
		pairs = append(pairs, ui.Pair{K: ui.T("Activity"), V: ui.Spans(ui.Span{T: actLabel, S: style})})
	}
	if perf := st.RunActivity.Performance; perf != nil {
		if perf.TTFTMs > 0 {
			pairs = append(pairs, ui.Pair{K: ui.T("TTFT"), V: ui.T(fmtTTFT(perf.TTFTMs))})
		}
		if perf.HasTPS && perf.TokensPerSecond > 0 {
			pairs = append(pairs, ui.Pair{K: ui.T("Speed"), V: ui.T(fmt.Sprintf("%.1f tok/s", perf.TokensPerSecond))})
		}
	}
	if st.RunActivity.CompletedCount > 0 || st.RunActivity.FailedCount > 0 {
		pairs = append(pairs, ui.Pair{
			K: ui.T("Tools"),
			V: ui.T(fmt.Sprintf("%d ok / %d err", st.RunActivity.CompletedCount, st.RunActivity.FailedCount)),
		})
	}
	if len(pairs) > 0 {
		els = append(els, ui.KV{
			Common: ui.Common{Key: "status", Role: "atelier.sidebar.status"},
			Items:  pairs,
		})
	}

	// Context meter from real Footer.ContextUsage + configured thresholds.
	if st.Config.panelVisible("context") && !f.ContextUsage.Unknown && f.ContextUsage.ContextWindow > 0 {
		usedPct := math.Max(0, math.Min(100, f.ContextUsage.Percent))
		leftPct := math.Max(0, 100-usedPct)
		val := usedPct / 100.0
		warnAt := float64(st.Config.ContextWarning) / 100.0
		if warnAt <= 0 || warnAt >= 1 {
			warnAt = 0.70
		}
		badAt := float64(st.Config.ContextDanger) / 100.0
		if badAt <= warnAt || badAt > 1 {
			badAt = 0.90
		}
		els = append(els, ui.Meter{
			Common:     ui.Common{Key: "context", Role: "atelier.sidebar.context"},
			Value:      &val,
			Style:      ui.MeterBlocks,
			Steps:      10,
			Thresholds: &ui.Thresholds{Warn: &warnAt, Bad: &badAt},
			Label:      ui.T(fmt.Sprintf("%.0f%% context left", leftPct)),
			Total:      ui.T(fmt.Sprintf("%.0f%% used", usedPct)),
		})
	}

	// Prefill progress meter when active.
	if st.Prefill != nil && st.Prefill.Active && st.Prefill.Total > 0 {
		pct := math.Max(0, math.Min(100, st.Prefill.Percent))
		val := pct / 100.0
		els = append(els, ui.Meter{
			Common: ui.Common{Key: "prefill", Role: "atelier.sidebar.prefill"},
			Value:  &val,
			Style:  ui.MeterBlocks,
			Steps:  10,
			Label:  ui.T(fmt.Sprintf("Prefill %.0f%%", pct)),
			Total:  ui.T(fmt.Sprintf("%d/%d", st.Prefill.Processed, st.Prefill.Total)),
		})
	}

	// Session Recap card when populated.
	if st.Config.SessionRecap && (strings.TrimSpace(st.SessionRecap.Goal) != "" || strings.TrimSpace(st.SessionRecap.Status) != "") {
		var recapPairs []ui.Pair
		if g := strings.TrimSpace(st.SessionRecap.Goal); g != "" {
			recapPairs = append(recapPairs, ui.Pair{K: ui.T("Goal"), V: ui.T(oneLineAtelier(g))})
		}
		if s := strings.TrimSpace(st.SessionRecap.Status); s != "" {
			recapPairs = append(recapPairs, ui.Pair{K: ui.T("Status"), V: ui.T(oneLineAtelier(s))})
		}
		els = append(els, ui.Card{
			Common: ui.Common{Key: "recap", Role: "atelier.sidebar.recap"},
			Head:   ui.T("Session Recap"),
			Children: []tern.Element{
				ui.KV{Common: ui.Common{Key: "kv"}, Items: recapPairs},
			},
		})
	}

	// Usage stats from real Footer.UsageTotals.
	if st.Config.panelVisible("usage") {
		m := deriveMetrics(&f)
		var uPairs []ui.Pair
		totalTokens := m.input + m.output + m.cacheRead + m.cacheWrite
		if totalTokens > 0 {
			uPairs = append(uPairs, ui.Pair{K: ui.T("Tokens"), V: ui.T(fmtUsageTokens(totalTokens))})
		}
		if m.input > 0 || m.output > 0 {
			uPairs = append(uPairs, ui.Pair{K: ui.T("In / Out"), V: ui.T(fmtUsageTokens(m.input) + " / " + fmtUsageTokens(m.output))})
		}
		if m.cost > 0 {
			uPairs = append(uPairs, ui.Pair{K: ui.T("Cost"), V: ui.T(fmtCost(m.cost, st.Config.currencyDecimals()))})
		}
		if len(uPairs) > 0 {
			els = append(els, ui.KV{
				Common: ui.Common{Key: "usage", Role: "atelier.sidebar.usage"},
				Items:  uPairs,
			})
		}
	}

	// Active / recent tool activity table.
	if st.Config.panelVisible("activity") && (len(st.RunActivity.ActiveTools) > 0 || len(st.RunActivity.RecentTools) > 0) {
		var rows []ui.TableRow
		for i, t := range st.RunActivity.ActiveTools {
			if i >= maxActiveTools {
				break
			}
			rows = append(rows, ui.TableRow{
				ID: fmt.Sprintf("act-%d", i),
				Cells: map[string]ui.Cell{
					"tool":   ui.T("◐ " + oneLineAtelier(t.Name)),
					"detail": ui.T(oneLineAtelier(t.Summary)),
				},
			})
		}
		for i, t := range st.RunActivity.RecentTools {
			if len(rows) >= 5 {
				break
			}
			glyph := "✓ "
			if t.Status == "error" || t.Status == "failed" {
				glyph = "✗ "
			}
			rows = append(rows, ui.TableRow{
				ID: fmt.Sprintf("rec-%d", i),
				Cells: map[string]ui.Cell{
					"tool":   ui.T(glyph + oneLineAtelier(t.Name)),
					"detail": ui.T(oneLineAtelier(t.Summary)),
				},
			})
		}
		if len(rows) > 0 {
			els = append(els, ui.Table{
				Common: ui.Common{Key: "activity", Role: "atelier.sidebar.activity"},
				Cols: []ui.Column{
					{ID: "tool", Head: ui.T("Tool"), Mono: true},
					{ID: "detail", Head: ui.T("Detail"), Grow: 1},
				},
				Rows: rows,
			})
		}
	}

	// Todos list when present.
	if st.Config.panelVisible("todos") && len(st.Todos) > 0 {
		limit := min(len(st.Todos), maxListedTodos)
		items := make([]ui.Pair, 0, limit)
		for i := range limit {
			td := st.Todos[i]
			mark := "○"
			style := "muted"
			switch strings.ToLower(td.Status) {
			case "completed", "done":
				mark = "✓"
				style = "ok"
			case "in_progress", "active":
				mark = "◐"
				style = "accent"
			}
			items = append(items, ui.Pair{
				K: ui.Spans(ui.Span{T: mark, S: style}),
				V: ui.T(oneLineAtelier(td.Text)),
			})
		}
		els = append(els, ui.KV{
			Common: ui.Common{Key: "todos", Role: "atelier.sidebar.todos"},
			Items:  items,
		})
	}

	// Subagent runs table when present.
	if st.SubagentUsage != nil && len(st.SubagentUsage.Runs) > 0 {
		limit := min(len(st.SubagentUsage.Runs), 5)
		rows := make([]ui.TableRow, 0, limit)
		for i := range limit {
			r := st.SubagentUsage.Runs[i]
			costStr := placeholderDash
			if r.Priced {
				costStr = fmtCost(r.Cost, st.Config.currencyDecimals())
			}
			rows = append(rows, ui.TableRow{
				ID: fmt.Sprintf("sub-%d", i),
				Cells: map[string]ui.Cell{
					"agent": ui.T(oneLineAtelier(r.Agent)),
					"cost":  ui.T(costStr),
				},
			})
		}
		els = append(els, ui.Table{
			Common: ui.Common{Key: "subagents", Role: "atelier.sidebar.subagents"},
			Cols: []ui.Column{
				{ID: "agent", Head: ui.T("Subagent"), Grow: 1},
				{ID: "cost", Head: ui.T("Cost"), Mono: true},
			},
			Rows: rows,
		})
	}

	if len(els) == 0 {
		return nil
	}
	return els
}

// atelierWorkingRenderer draws Atelier's working row with spinner, elapsed
// timer, and interruptible Stop button wired to Env.Interrupt.
func atelierWorkingRenderer(ctx ternfe.WorkingContext, uiState *atelierNativeUIState) (tern.Element, bool) {
	msg := strings.TrimSpace(ctx.Working.Message)
	if msg == "" && uiState != nil {
		if st, ok := uiState.cachedState(); ok {
			msg = strings.TrimSpace(st.WorkingLabel)
		}
	}
	if msg == "" {
		msg = "Working"
	}
	kids := []tern.Element{
		ui.Spinner{
			Common: ui.Common{Key: "spin", Role: "atelier.working.spinner"},
			Label:  ui.T(msg),
			Style:  ui.SpinnerBraille,
		},
	}
	if !ctx.StartedAt.IsZero() {
		kids = append(kids, ui.Elapsed{
			Common: ui.Common{Key: "elapsed", Role: "atelier.working.elapsed"},
			Format: ui.ElapsedShort,
		})
	}
	if ctx.Interrupt != nil {
		interrupt := ctx.Interrupt
		kids = append(kids, ui.Button{
			Common: ui.Common{
				Key:     "stop",
				Role:    "atelier.working.stop",
				Tone:    ui.ToneError,
				OnClick: func(*tern.Action) { interrupt() },
			},
			Text: "Stop",
			Keys: []string{"escape"},
		})
	}
	return ui.Row{
		Common:   ui.Common{Key: ctx.ID, Role: "atelier.working"},
		Gap:      ui.GapSM,
		Align:    ui.AlignCenter,
		Children: kids,
	}, true
}

// atelierTurnReceipt renders a concise post-turn receipt in the dock once idle
// (model · TTFT / TPS · duration · context left).
func atelierTurnReceipt(ctx ternfe.TurnReceiptContext, uiState *atelierNativeUIState) (tern.Element, bool) {
	st, hasState := atelierState{}, false
	if uiState != nil {
		st, hasState = uiState.cachedState()
	}
	var spans []ui.Span
	addSep := func() {
		if len(spans) > 0 {
			spans = append(spans, ui.Span{T: " · ", S: "dim"})
		}
	}
	if model := strings.TrimSpace(ctx.Footer.Model); model != "" {
		spans = append(spans, ui.Span{T: shortModelName(model), S: "accent"})
	}
	if hasState && st.RunActivity.Performance != nil {
		if st.RunActivity.Performance.TTFTMs > 0 {
			addSep()
			spans = append(spans, ui.Span{T: "TTFT " + fmtTTFT(st.RunActivity.Performance.TTFTMs), S: "muted"})
		}
		if st.RunActivity.Performance.HasTPS && st.RunActivity.Performance.TokensPerSecond > 0 {
			addSep()
			spans = append(spans, ui.Span{T: fmt.Sprintf("%.1f tok/s", st.RunActivity.Performance.TokensPerSecond), S: "muted"})
		}
	}
	if ctx.Duration > 0 {
		addSep()
		spans = append(spans, ui.Span{T: formatAtelierDuration(ctx.Duration), S: "dim"})
	}
	if ctx.HasFooter && !ctx.Footer.ContextUsage.Unknown && ctx.Footer.ContextUsage.ContextWindow > 0 {
		left := math.Max(0, 100-ctx.Footer.ContextUsage.Percent)
		addSep()
		spans = append(spans, ui.Span{T: fmt.Sprintf("%.0f%% context left", left), S: "dim"})
	}
	if len(spans) == 0 {
		return nil, false
	}
	return ui.Text{
		Common: ui.Common{Key: "receipt", Role: "atelier.turn.receipt"},
		Spans:  spans,
	}, true
}

// atelierFormCardBuild draws an approval / single-choice question card with
// numbered choices (1..N) and Esc cancel when the form has a single select or
// radio field. Multi-field or free-text forms fall back to pig-tern's built-in
// form card.
func atelierFormCardBuild(ctx ternfe.FormCardContext) (tern.WireNode, bool) {
	choiceField, desc, ok := findAtelierChoiceField(ctx.Card)
	if !ok {
		return tern.WireNode{}, false
	}
	title := strings.TrimSpace(ctx.Card.Title)
	if title == "" {
		title = "Approval"
	}
	children := make([]tern.WireNode, 0, len(choiceField.Options)+2)
	if desc != "" {
		children = append(children, tern.WireNode{
			ID: ctx.ID + ".desc",
			K:  tern.KindText,
			P:  map[string]any{"spans": []any{map[string]any{"t": desc, "s": "muted"}}},
		})
	}
	for i, opt := range choiceField.Options {
		num := i + 1
		label := fmt.Sprintf("%d. %s", num, opt.Label)
		tone := ""
		lower := strings.ToLower(opt.Label)
		switch {
		case strings.HasPrefix(lower, "no") || strings.Contains(lower, "deny") || strings.Contains(lower, "reject") || strings.Contains(lower, "cancel"):
			tone = string(ui.ToneError)
		case num == 1 || strings.Contains(lower, "allow") || strings.Contains(lower, "approve"):
			tone = string(ui.ToneAccent)
		}
		p := map[string]any{
			"role":    "atelier.approval.choice",
			"text":    label,
			"actions": map[string]any{"click": fmt.Sprintf("atelier.pick.%d", i)},
			"keys":    []any{strconv.Itoa(num)},
		}
		if tone != "" {
			p["tone"] = tone
		}
		if opt.Description != "" {
			p["title"] = opt.Description
		}
		children = append(children, tern.WireNode{
			ID: fmt.Sprintf("%s.choice.%d", ctx.ID, i),
			K:  tern.KindButton,
			P:  p,
		})
	}
	children = append(children, tern.WireNode{
		ID: ctx.ID + ".cancel",
		K:  tern.KindButton,
		P: map[string]any{
			"role":    "atelier.approval.cancel",
			"text":    "Esc · Cancel",
			"variant": string(ui.ButtonQuiet),
			"actions": map[string]any{"click": "form.cancel"},
			"keys":    []any{"escape"},
		},
	})
	return tern.WireNode{
		ID: ctx.ID,
		K:  tern.KindCard,
		P: map[string]any{
			"role": "atelier.approval",
			"head": title,
			"tone": string(ui.ToneWarning),
		},
		C: children,
	}, true
}

func atelierFormCardAction(ctx ternfe.FormCardContext, ev *tern.Action) {
	if ev == nil || !strings.HasPrefix(ev.Act, "atelier.pick.") {
		return
	}
	idx, err := strconv.Atoi(strings.TrimPrefix(ev.Act, "atelier.pick."))
	if err != nil || idx < 0 {
		return
	}
	choiceField, _, ok := findAtelierChoiceField(ctx.Card)
	if !ok || idx >= len(choiceField.Options) {
		return
	}
	values := make(map[string]any, len(ctx.Values)+1)
	for k, v := range ctx.Values {
		values[k] = v
	}
	values[choiceField.ID] = choiceField.Options[idx].Value
	ctx.Submit(true, values, ctx.Notes)
}

func findAtelierChoiceField(card fe.FormCard) (fe.FormField, string, bool) {
	var fields []fe.FormField
	var desc string
	for _, sec := range card.Sections {
		if desc == "" && strings.TrimSpace(sec.Description) != "" {
			desc = strings.TrimSpace(sec.Description)
		}
		fields = append(fields, sec.Fields...)
	}
	if len(fields) != 1 {
		return fe.FormField{}, "", false
	}
	f := fields[0]
	if (f.Kind != "select" && f.Kind != "radio") || len(f.Options) == 0 {
		return fe.FormField{}, "", false
	}
	if desc == "" {
		desc = strings.TrimSpace(f.Description)
	}
	return f, desc, true
}

// atelierToastMapper renders informational compaction notices as a native
// KindRule divider. Warnings and errors remain toasts.
func atelierToastMapper(id string, toast fe.Toast) (tern.WireNode, bool) {
	if toast.Level == fe.ToastWarning || toast.Level == fe.ToastError {
		return tern.WireNode{}, false
	}
	text := strings.TrimSpace(SanitizeTerminalText(toast.Text))
	if text == "" && len(toast.Lines) > 0 {
		text = strings.TrimSpace(SanitizeTerminalText(strings.Join(toast.Lines, " ")))
	}
	if strings.Contains(strings.ToLower(text), "compact") {
		return tern.WireNode{
			ID: id,
			K:  tern.KindRule,
			P: map[string]any{
				"role":  "atelier.compaction",
				"label": text,
			},
		}, true
	}
	return tern.WireNode{}, false
}

// atelierAssistantTurnFooter appends a concise per-turn footer (model · TTFT /
// TPS · duration) to settled assistant turns in RegionMain.
func atelierAssistantTurnFooter(ctx ternfe.AssistantTurnContext, uiState *atelierNativeUIState) (tern.WireNode, bool) {
	if ctx.Turn.Streaming {
		return tern.WireNode{}, false
	}
	st, hasState := atelierState{}, false
	if uiState != nil {
		st, hasState = uiState.cachedState()
	}
	var spans []any
	addSep := func() {
		if len(spans) > 0 {
			spans = append(spans, map[string]any{"t": " · ", "s": "dim"})
		}
	}
	if model := strings.TrimSpace(ctx.Footer.Model); model != "" {
		spans = append(spans, map[string]any{"t": shortModelName(model), "s": "accent"})
	}
	if hasState && st.RunActivity.Performance != nil {
		if st.RunActivity.Performance.HasTPS && st.RunActivity.Performance.TokensPerSecond > 0 {
			addSep()
			spans = append(spans, map[string]any{
				"t": fmt.Sprintf("%.1f tok/s", st.RunActivity.Performance.TokensPerSecond),
				"s": "muted",
			})
		}
	}
	if ctx.Turn.TurnUsage != nil && ctx.Turn.TurnUsage.Duration > 0 {
		addSep()
		spans = append(spans, map[string]any{"t": formatAtelierDuration(ctx.Turn.TurnUsage.Duration), "s": "dim"})
	}
	if len(spans) == 0 {
		return tern.WireNode{}, false
	}
	return tern.WireNode{
		ID: ctx.ID + ".atelier.footer",
		K:  tern.KindText,
		P: map[string]any{
			"role":  "atelier.turn.footer",
			"spans": spans,
		},
	}, true
}

// atelierFooterFilter strips the machine-readable "atelier-state:" JSON entry
// from Footer.ExtensionStatuses before pig-tern renders the bottom status strip,
// caching the decoded atelierState and substituting concise human-readable
// telemetry (activity, TTFT/TPS, git diff counts) when present.
func atelierFooterFilter(f fe.Footer, uiState *atelierNativeUIState) fe.Footer {
	if len(f.ExtensionStatuses) == 0 {
		return f
	}
	prev := defaultAtelierState()
	if uiState != nil {
		if cached, ok := uiState.cachedState(); ok {
			prev = cached
		}
	}
	st, other, found := extractAtelierState(f.ExtensionStatuses, prev)
	if found && uiState != nil {
		uiState.updateState(st)
	}
	cleaned := make([]string, 0, len(other)+1)
	if found && st.Enabled {
		var parts []string
		if act := strings.TrimSpace(st.Activity); act != "" {
			parts = append(parts, act)
		}
		if st.RunActivity.Performance != nil {
			if st.RunActivity.Performance.TTFTMs > 0 {
				parts = append(parts, "TTFT "+fmtTTFT(st.RunActivity.Performance.TTFTMs))
			}
			if st.RunActivity.Performance.HasTPS && st.RunActivity.Performance.TokensPerSecond > 0 {
				parts = append(parts, fmt.Sprintf("%.1f tok/s", st.RunActivity.Performance.TokensPerSecond))
			}
		}
		if st.WorkspacePulse.LinesAdded > 0 || st.WorkspacePulse.LinesRemoved > 0 {
			parts = append(parts, fmt.Sprintf("+%d -%d", st.WorkspacePulse.LinesAdded, st.WorkspacePulse.LinesRemoved))
		}
		if len(parts) > 0 {
			cleaned = append(cleaned, strings.Join(parts, " · "))
		}
	}
	cleaned = append(cleaned, other...)
	f.ExtensionStatuses = cleaned
	return f
}

// atelierOverlayMapper wraps capturing non-View overlays in a native Tern card
// with real Confirm (Enter) and Close (Escape) buttons backed by OverlayContext.
func atelierOverlayMapper(ctx ternfe.OverlayContext) (tern.Element, bool) {
	if ctx.Overlay.NonCapturing || len(ctx.Overlay.Lines) == 0 {
		return nil, false
	}
	var bodyLines []string
	title := atelierBrandName
	for _, raw := range ctx.Overlay.Lines {
		clean := strings.TrimSpace(SanitizeTerminalText(raw))
		if clean == "" {
			continue
		}
		if title == atelierBrandName && len(bodyLines) == 0 {
			title = clean
			continue
		}
		bodyLines = append(bodyLines, clean)
	}
	if len(bodyLines) == 0 && title == atelierBrandName {
		return nil, false
	}
	var actions []tern.Element
	if ctx.Confirm != nil {
		confirm := ctx.Confirm
		actions = append(actions, ui.Button{
			Common: ui.Common{
				Key:     "confirm",
				Role:    "atelier.overlay.confirm",
				Tone:    ui.ToneAccent,
				OnClick: func(*tern.Action) { confirm() },
			},
			Text: "Confirm",
		})
	}
	if ctx.Dismiss != nil {
		dismiss := ctx.Dismiss
		actions = append(actions, ui.Button{
			Common: ui.Common{
				Key:     "dismiss",
				Role:    "atelier.overlay.dismiss",
				OnClick: func(*tern.Action) { dismiss() },
			},
			Text: "Close",
		})
	}
	var kids []tern.Element
	if len(bodyLines) > 0 {
		kids = append(kids, ui.Text{
			Common: ui.Common{Key: "body"},
			Text:   strings.Join(bodyLines, "\n"),
		})
	}
	if len(actions) > 0 {
		kids = append(kids, ui.Row{
			Common:   ui.Common{Key: "actions"},
			Gap:      ui.GapSM,
			Children: actions,
		})
	}
	return ui.Card{
		Common:   ui.Common{Key: ctx.ID, Role: "atelier.overlay"},
		Head:     ui.T(title),
		Children: kids,
	}, true
}

// atelierDockLinesMapper omits any dock fe.Lines widget carrying raw
// "atelier-state:" machine markers so they never leak into a Tern surface.
func atelierDockLinesMapper(ctx ternfe.DockLinesContext) ([]tern.Element, bool) {
	for _, raw := range ctx.Lines.Lines {
		if strings.Contains(SanitizeTerminalText(raw), atelierStatePrefix) {
			return nil, true
		}
	}
	return nil, false
}

func atelierToolStatusBadges(status fe.ToolStatus) []any {
	switch status {
	case fe.ToolDone:
		return []any{map[string]any{"t": "done", "s": "ok"}}
	case fe.ToolError:
		return []any{map[string]any{"t": "error", "s": "bad"}}
	case fe.ToolCancelled:
		return []any{map[string]any{"t": "cancelled", "s": "warning"}}
	case fe.ToolRunning, fe.ToolPending:
		return []any{map[string]any{"t": "running", "s": "accent"}}
	default:
		return nil
	}
}

func countAtelierDiffLines(diffText string) (adds, dels int) {
	for _, line := range strings.Split(diffText, "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			adds++
		} else if strings.HasPrefix(line, "-") {
			dels++
		}
	}
	return adds, dels
}

func oneLineAtelier(s string) string {
	return strings.Join(strings.Fields(SanitizeTerminalText(s)), " ")
}

func formatAtelierDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d / time.Minute)
	s := int((d % time.Minute) / time.Second)
	return fmt.Sprintf("%dm%02ds", m, s)
}

func atelierLangFromPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs":
		return "javascript"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".md":
		return "markdown"
	case ".sh", ".bash", ".zsh":
		return "bash"
	default:
		return ""
	}
}
