package frontend

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

const (
	atelierStatePrefix = "atelier-state:"
	defaultSidebarCols = 44
	minSidebarCols     = 28
	maxSidebarCols     = 72
	minMainCols        = 64
	autoMainCols       = 80
	autoReopenMargin   = 8
	reservedToolRows   = 3
)

// atelierState mirrors the JSON published by components/pi-atelier via ExtensionStatuses.
type atelierState struct {
	Enabled         bool            `json:"enabled"`
	SidebarVisible  bool            `json:"sidebarVisible"`
	SidebarMode     string          `json:"sidebarMode"`
	Activity        string          `json:"activity"`
	Config          atelierConfig   `json:"config"`
	RunActivity     runActivitySnap `json:"runActivity"`
	WorkspacePulse  workspacePulse  `json:"workspacePulse"`
	Todos           []todoItem      `json:"todos"`
	SessionRecap    sessionRecap    `json:"sessionRecap"`
	ActiveToolNames []string        `json:"activeToolNames"`
	AvailableTools  int             `json:"availableTools"`
}

type atelierConfig struct {
	Preset                  string        `json:"preset"`
	Density                 string        `json:"density"`
	SegmentLayout           []layoutEntry `json:"segmentLayout"`
	HiddenFooterFields      []string      `json:"hiddenFooterFields"`
	NerdFont                bool          `json:"nerdFont"`
	ContextWarning          int           `json:"contextWarning"`
	ContextDanger           int           `json:"contextDanger"`
	CurrencyDecimals        int           `json:"currencyDecimals"`
	ShowSidebarToolNames    bool          `json:"showSidebarToolNames"`
	ShowSidebarOnStartup    bool          `json:"showSidebarOnStartup"`
	SidebarWidth            int           `json:"sidebarWidth"`
	SidebarStyle            string        `json:"sidebarStyle"`
	SidebarAnchor           string        `json:"sidebarAnchor"`
	ReserveSidebarToolRows  bool          `json:"reserveSidebarToolRows"`
	SidebarPanelLayout      []layoutEntry `json:"sidebarPanelLayout"`
	CompletionNotifications bool          `json:"completionNotifications"`
	ShowFooter              bool          `json:"showFooter"`
}

type layoutEntry struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
}

type runActivitySnap struct {
	Phase          string        `json:"phase"`
	TurnNumber     int           `json:"turnNumber"`
	StartedAtMs    int64         `json:"startedAtMs"`
	DurationMs     int64         `json:"durationMs"`
	SettledAtMs    int64         `json:"settledAtMs"`
	Performance    *responsePerf `json:"performance"`
	ActiveTools    []toolAct     `json:"activeTools"`
	RecentTools    []toolAct     `json:"recentTools"`
	CompletedCount int           `json:"completedCount"`
	FailedCount    int           `json:"failedCount"`
}

type responsePerf struct {
	TTFTMs          float64 `json:"ttftMs"`
	TokensPerSecond float64 `json:"tokensPerSecond"`
	HasTPS          bool    `json:"hasTps"`
	Estimated       bool    `json:"estimated"`
}

type toolAct struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Summary    string `json:"summary"`
	Status     string `json:"status"`
	DurationMs int64  `json:"durationMs"`
}

type workspacePulse struct {
	Status         string        `json:"status"`
	Branch         string        `json:"branch"`
	Dirty          bool          `json:"dirty"`
	TrackedFiles   int           `json:"trackedFiles"`
	UntrackedFiles int           `json:"untrackedFiles"`
	LinesAdded     int           `json:"linesAdded"`
	LinesRemoved   int           `json:"linesRemoved"`
	Conflicts      int           `json:"conflicts"`
	Files          []changedFile `json:"files"`
}

type changedFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

type todoItem struct {
	ID     int    `json:"id"`
	Text   string `json:"text"`
	Status string `json:"status"`
}

type sessionRecap struct {
	Goal         string  `json:"goal"`
	GoalSource   string  `json:"goalSource"`
	Status       string  `json:"status"`
	StatusSource string  `json:"statusSource"`
	Model        string  `json:"model"`
	Cost         float64 `json:"cost"`
	Subscription bool    `json:"subscription"`
	LastRunAtMs  int64   `json:"lastRunAtMs"`
}

func defaultAtelierState() atelierState {
	return atelierState{
		Enabled:        true,
		SidebarVisible: true,
		SidebarMode:    "manual",
		Activity:       "ready",
		Config: atelierConfig{
			Preset:               "editorial",
			Density:              "comfortable",
			ContextWarning:       70,
			ContextDanger:        90,
			CurrencyDecimals:     3,
			ShowSidebarOnStartup: true,
			SidebarWidth:         defaultSidebarCols,
			SidebarStyle:         "minimal",
			SidebarAnchor:        "top",
			ShowFooter:           true,
			SegmentLayout: []layoutEntry{
				{ID: "pi", Visible: false},
				{ID: "brand", Visible: false},
				{ID: "activity", Visible: true},
				{ID: "metrics", Visible: true},
				{ID: "performance", Visible: true},
				{ID: "context", Visible: true},
				{ID: "model", Visible: true},
				{ID: "git", Visible: true},
				{ID: "statuses", Visible: true},
				{ID: "menu", Visible: true},
			},
			SidebarPanelLayout: []layoutEntry{
				{ID: "session", Visible: false},
				{ID: "agent", Visible: false},
				{ID: "activity", Visible: true},
				{ID: "alerts", Visible: true},
				{ID: "todos", Visible: true},
				{ID: "context", Visible: true},
				{ID: "prefill", Visible: true},
				{ID: "workspace", Visible: true},
				{ID: "usage", Visible: false},
				{ID: "subagents", Visible: true},
				{ID: "tools", Visible: false},
			},
		},
		WorkspacePulse: workspacePulse{Status: "inspecting"},
	}
}

func (c atelierConfig) segmentVisible(id string) bool {
	if len(c.SegmentLayout) == 0 {
		return id != "pi" && id != "brand"
	}
	for _, e := range c.SegmentLayout {
		if e.ID == id {
			return e.Visible
		}
	}
	return false
}

func (c atelierConfig) fieldVisible(id string) bool {
	for _, h := range c.HiddenFooterFields {
		if h == id {
			return false
		}
	}
	return true
}

func (c atelierConfig) panelVisible(id string) bool {
	if len(c.SidebarPanelLayout) == 0 {
		return id == "activity" || id == "todos" || id == "context" || id == "workspace"
	}
	for _, e := range c.SidebarPanelLayout {
		if e.ID == id {
			return e.Visible
		}
	}
	return false
}

// extractAtelierState scans Footer.ExtensionStatuses for the JSON state payload
// published by components/pi-atelier and returns the remaining user-visible statuses.
func extractAtelierState(statuses []string, fallback atelierState) (atelierState, []string) {
	out := fallback
	var other []string
	for _, raw := range statuses {
		clean := SanitizeTerminalText(raw)
		if idx := strings.Index(clean, atelierStatePrefix); idx >= 0 {
			payload := strings.TrimSpace(clean[idx+len(atelierStatePrefix):])
			var parsed atelierState
			if json.Unmarshal([]byte(payload), &parsed) == nil {
				out = parsed
				continue
			}
		}
		if clean != "" {
			other = append(other, clean)
		}
	}
	return out, other
}

// effectiveSidebarWidth returns the actual sidebar column width for a terminal of
// totalCols columns, or 0 when the sidebar is hidden or the terminal is too narrow.
func effectiveSidebarWidth(totalCols int, st atelierState, autoCollapsed bool) (width int, nextAutoCollapsed bool) {
	if !st.Enabled || !st.SidebarVisible {
		return 0, autoCollapsed
	}
	pref := st.Config.SidebarWidth
	if pref < minSidebarCols {
		pref = defaultSidebarCols
	}
	if pref > maxSidebarCols {
		pref = maxSidebarCols
	}

	if st.SidebarMode == "auto" {
		collapseThreshold := autoMainCols + pref
		reopenThreshold := collapseThreshold + autoReopenMargin
		if autoCollapsed {
			if totalCols < reopenThreshold {
				return 0, true
			}
			autoCollapsed = false
		} else if totalCols < collapseThreshold {
			return 0, true
		}
	}

	if totalCols < minMainCols+minSidebarCols {
		return 0, autoCollapsed
	}
	avail := totalCols - minMainCols
	if avail < pref {
		return avail, autoCollapsed
	}
	return pref, autoCollapsed
}

// renderStatusRail renders Atelier's responsive single-line status rail.
func renderStatusRail(width int, footer *fe.Footer, st atelierState, working bool, now time.Time) string {
	if width <= 0 {
		return ""
	}
	cfg := st.Config
	var leftParts []string
	var rightParts []string

	if cfg.segmentVisible("pi") {
		leftParts = append(leftParts, paintBold(roleAccent, "π"))
	}
	if cfg.segmentVisible("brand") {
		leftParts = append(leftParts, paint(roleMuted, "ATELIER"))
	}
	if cfg.segmentVisible("activity") {
		act := st.Activity
		if working {
			act = "working"
		}
		switch act {
		case "working":
			leftParts = append(leftParts, paintBold(roleWorking, "◆ WORKING"))
		case "error":
			leftParts = append(leftParts, paintBold(roleError, "× ERROR"))
		default:
			leftParts = append(leftParts, paintBold(roleReady, "● READY"))
		}
	}

	if cfg.segmentVisible("model") && footer != nil {
		if cfg.fieldVisible("model") && footer.Model != "" {
			leftParts = append(leftParts, paint(rolePrimary, truncatePlain(footer.Model, 28)))
		}
		if cfg.fieldVisible("thinking") && footer.ThinkingLevel != "" {
			leftParts = append(leftParts, paint(roleMuted, SanitizeTerminalText(footer.ThinkingLevel)))
		}
	}

	if cfg.segmentVisible("git") {
		branch := st.WorkspacePulse.Branch
		if branch == "" && footer != nil {
			branch = footer.GitBranch
		}
		if cfg.fieldVisible("branch") && branch != "" {
			dirtyMark := ""
			if st.WorkspacePulse.Dirty {
				dirtyMark = "*"
			}
			leftParts = append(leftParts, paint(rolePrimary, truncatePlain(branch, 22)+dirtyMark))
		}
	}

	if cfg.segmentVisible("metrics") && footer != nil {
		if cfg.fieldVisible("input") {
			rightParts = append(rightParts, paint(roleMuted, "in")+" "+paint(roleInput, fmtTokens(footer.UsageTotals.Input)))
		}
		if cfg.fieldVisible("output") {
			rightParts = append(rightParts, paint(roleMuted, "out")+" "+paint(roleOutput, fmtTokens(footer.UsageTotals.Output)))
		}
		if cfg.fieldVisible("cache") && (footer.UsageTotals.CacheRead > 0 || footer.UsageTotals.Input > 0) {
			totalIn := footer.UsageTotals.Input + footer.UsageTotals.CacheRead
			hitPct := 0.0
			if totalIn > 0 {
				hitPct = (float64(footer.UsageTotals.CacheRead) / float64(totalIn)) * 100.0
			}
			rightParts = append(rightParts, paint(roleMuted, "cache")+" "+paint(roleCache, fmt.Sprintf("%.0f%%", hitPct)))
		}
		if cfg.fieldVisible("cost") {
			dec := cfg.CurrencyDecimals
			if dec < 0 || dec > 6 {
				dec = 3
			}
			costStr := fmt.Sprintf("$%.*f", dec, footer.UsageTotals.Cost)
			if footer.UsingSubscription {
				costStr += paint(roleMuted, " (sub)")
			}
			rightParts = append(rightParts, paint(roleCost, costStr))
		}
	}

	if cfg.segmentVisible("performance") && st.RunActivity.Performance != nil {
		perf := st.RunActivity.Performance
		if cfg.fieldVisible("ttft") {
			rightParts = append(rightParts, paint(roleMuted, "TTFT")+" "+paint(rolePrimary, fmtTTFT(perf.TTFTMs)))
		}
		if cfg.fieldVisible("tps") && perf.HasTPS {
			prefix := ""
			if perf.Estimated {
				prefix = "~"
			}
			rightParts = append(rightParts, paint(roleMuted, "TPS")+" "+paint(rolePrimary, fmt.Sprintf("%s%.1f", prefix, perf.TokensPerSecond)))
		}
	}

	if cfg.segmentVisible("context") && footer != nil {
		ctxPct := "--"
		ctxRole := roleContext
		if !footer.ContextUsage.Unknown && footer.ContextUsage.ContextWindow > 0 {
			pct := footer.ContextUsage.Percent
			ctxPct = fmt.Sprintf("%.1f%%", pct)
			if pct >= float64(cfg.ContextDanger) {
				ctxRole = roleError
			} else if pct >= float64(cfg.ContextWarning) {
				ctxRole = roleWarning
			}
		}
		rightParts = append(rightParts, paint(roleMuted, "ctx")+" "+paintBold(ctxRole, ctxPct))
	}

	if cfg.segmentVisible("menu") {
		rightParts = append(rightParts, paintBold(roleAccent, "\\A"))
	}

	leftSep := " " + paint(roleDim, "·") + " "
	rightSep := "  "
	left := " " + strings.Join(leftParts, leftSep)
	right := strings.Join(rightParts, rightSep) + " "

	if visibleWidth(left)+visibleWidth(right)+2 > width && len(rightParts) > 2 {
		right = rightParts[len(rightParts)-2] + rightSep + rightParts[len(rightParts)-1] + " "
	}
	_ = now
	return splitRowANSI(left, right, width)
}

// renderSidebar renders the Atelier live activity sidebar at width x height.
func renderSidebar(width, height int, footer *fe.Footer, st atelierState, working bool, now time.Time) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	innerW := width - 3 // 1 divider + 1 left pad + 1 right pad
	if innerW < 10 {
		innerW = 10
	}
	cfg := st.Config
	framed := cfg.SidebarStyle == "framed"

	var rows []string
	appendSection := func(title string, rightHeader string, accent role, frameRole role, body []string) {
		if !framed {
			hdr := paint(roleMuted, strings.ToUpper(title))
			if rightHeader != "" {
				rows = append(rows, splitRowANSI(hdr, paint(roleDim, rightHeader), innerW))
			} else {
				rows = append(rows, hdr)
			}
			rows = append(rows, body...)
			rows = append(rows, "")
			return
		}
		titleChunk := "─ " + paintBold(accent, "✦ "+title) + " "
		rightChunk := ""
		if rightHeader != "" {
			rightChunk = " " + paint(roleDim, rightHeader) + " "
		}
		barBudget := innerW - 2 - visibleWidth(titleChunk) - visibleWidth(rightChunk)
		if barBudget < 1 {
			barBudget = 1
		}
		topLine := paintTint(frameRole, "╭", 0.45) + titleChunk + paintTint(frameRole, strings.Repeat("─", barBudget), 0.45) + rightChunk + paintTint(frameRole, "╮", 0.45)
		rows = append(rows, padRightANSI(topLine, innerW))
		contentW := innerW - 4
		if contentW < 4 {
			contentW = 4
		}
		borderV := paintTint(frameRole, "│", 0.45)
		for _, line := range body {
			rows = append(rows, borderV+" "+padRightANSI(line, contentW)+" "+borderV)
		}
		rows = append(rows, paintTint(frameRole, "╰"+strings.Repeat("─", innerW-2)+"╯", 0.45))
		rows = append(rows, "")
	}

	bodyW := innerW
	if framed {
		bodyW = innerW - 4
		if bodyW < 4 {
			bodyW = 4
		}
	}

	// 1. Project / Workspace section
	if cfg.panelVisible("workspace") {
		var body []string
		if footer != nil && footer.Cwd != "" {
			cwdClean := SanitizeTerminalText(footer.Cwd)
			parts := strings.Split(strings.TrimRight(cwdClean, "/"), "/")
			projName := parts[len(parts)-1]
			if projName != "" {
				body = append(body, paintBold(rolePrimary, truncatePlain(projName, bodyW)))
			}
			body = append(body, paint(roleMuted, truncatePlain(cwdClean, bodyW)))
		}
		branch := st.WorkspacePulse.Branch
		if branch == "" && footer != nil {
			branch = footer.GitBranch
		}
		if branch != "" {
			statusText := paint(roleReady, "clean")
			if st.WorkspacePulse.Status == "conflict" {
				statusText = paintBold(roleError, fmt.Sprintf("%d conflict(s)", st.WorkspacePulse.Conflicts))
			} else if st.WorkspacePulse.Dirty || st.WorkspacePulse.Status == "changed" {
				statusText = paint(roleWorking, fmt.Sprintf("%d changed", st.WorkspacePulse.TrackedFiles+st.WorkspacePulse.UntrackedFiles))
			}
			body = append(body, paint(roleAccent, truncatePlain(branch, bodyW-12))+" "+paint(roleDim, "·")+" "+statusText)
		}
		if st.WorkspacePulse.Status == "changed" {
			for i, f := range st.WorkspacePulse.Files {
				if i >= 4 {
					body = append(body, paint(roleDim, fmt.Sprintf("+%d more files", len(st.WorkspacePulse.Files)-4)))
					break
				}
				stat := paint(roleSuccess, fmt.Sprintf("+%d", f.Added)) + " " + paint(roleError, fmt.Sprintf("-%d", f.Removed))
				if f.Status == "new" {
					stat = paint(roleSuccess, "new")
				}
				body = append(body, splitRowANSI(paint(rolePrimary, truncatePlain(f.Path, bodyW-10)), stat, bodyW))
			}
		}
		if len(body) > 0 {
			appendSection("Project", "", roleAccent, roleDim, body)
		}
	}

	// 2. Agent section (model + thinking + status)
	if footer != nil && footer.Model != "" {
		var body []string
		body = append(body, paintBold(rolePrimary, truncatePlain(footer.Model, bodyW)))
		sub := ""
		if footer.Provider != "" {
			sub = SanitizeTerminalText(footer.Provider)
		}
		if footer.ThinkingLevel != "" {
			if sub != "" {
				sub += " · "
			}
			sub += SanitizeTerminalText(footer.ThinkingLevel)
		}
		if sub != "" {
			body = append(body, paint(roleMuted, truncatePlain(sub, bodyW)))
		}
		statusLine := paintBold(roleReady, "Ready")
		if working || st.Activity == "working" {
			statusLine = paintBold(roleWorking, "Working")
		} else if st.Activity == "error" {
			statusLine = paintBold(roleError, "Error")
		} else if st.RunActivity.SettledAtMs > 0 && now.UnixMilli()-st.RunActivity.SettledAtMs < 3000 {
			statusLine = paintBold(roleSuccess, "Done")
		}
		body = append(body, statusLine)
		appendSection("Agent", "", roleReady, roleDim, body)
	}

	// 3. Session section (opt-in or when goal set)
	if cfg.panelVisible("session") || st.SessionRecap.Goal != "" {
		var body []string
		goal := st.SessionRecap.Goal
		if goal == "" && footer != nil && footer.SessionName != "" {
			goal = footer.SessionName
		}
		if goal == "" {
			body = append(body, paint(roleDim, "Use /atelier goal <text>"))
		} else {
			body = append(body, paint(rolePrimary, truncatePlain(goal, bodyW)))
		}
		if st.SessionRecap.Status != "" {
			body = append(body, paint(roleAccent, "› ")+paint(roleMuted, truncatePlain(st.SessionRecap.Status, bodyW-2)))
		}
		appendSection("Session", "", roleAccent, roleDim, body)
	}

	// 4. Activity section
	if cfg.panelVisible("activity") {
		frameR := roleDim
		var body []string
		if working || st.Activity == "working" {
			frameR = roleWorking
			body = append(body, paint(roleWorking, "Running turn..."))
		} else if st.RunActivity.CompletedCount > 0 || st.RunActivity.FailedCount > 0 {
			dur := ""
			if st.RunActivity.DurationMs > 0 {
				dur = fmt.Sprintf(" · %s", fmtTTFT(float64(st.RunActivity.DurationMs)))
			}
			body = append(body, paint(roleReady, "Last run"+dur))
		} else {
			body = append(body, paint(roleDim, "Idle"))
		}

		toolRows := 0
		for i, tool := range st.RunActivity.ActiveTools {
			if i >= reservedToolRows {
				break
			}
			label := SanitizeTerminalText(tool.Name)
			if tool.Summary != "" {
				label += " " + SanitizeTerminalText(tool.Summary)
			}
			body = append(body, splitRowANSI(paint(rolePrimary, truncatePlain(label, max(8, bodyW-10))), paint(roleWorking, "running"), bodyW))
			toolRows++
		}
		for i, tool := range st.RunActivity.RecentTools {
			if toolRows >= reservedToolRows || i >= reservedToolRows {
				break
			}
			durStr := "done"
			if tool.DurationMs > 0 {
				if tool.DurationMs < 1000 {
					durStr = "done <1s"
				} else {
					durStr = "done " + fmtTTFT(float64(tool.DurationMs))
				}
			}
			stLabel := paint(roleReady, durStr)
			if tool.Status == "failed" {
				stLabel = paint(roleError, "failed")
			}
			label := SanitizeTerminalText(tool.Name)
			if tool.Summary != "" {
				label += " " + SanitizeTerminalText(tool.Summary)
			}
			body = append(body, splitRowANSI(paint(roleMuted, truncatePlain(label, max(8, bodyW-12))), stLabel, bodyW))
			toolRows++
		}
		if cfg.ReserveSidebarToolRows {
			for toolRows < reservedToolRows {
				body = append(body, paint(roleDim, "·"))
				toolRows++
			}
		}
		if st.RunActivity.CompletedCount > 0 || st.RunActivity.FailedCount > 0 {
			body = append(body, paint(roleReady, fmt.Sprintf("tools %d done · %d failed", st.RunActivity.CompletedCount, st.RunActivity.FailedCount)))
		}
		if st.RunActivity.Performance != nil {
			ttft := fmtTTFT(st.RunActivity.Performance.TTFTMs)
			tps := "--"
			if st.RunActivity.Performance.HasTPS {
				prefix := ""
				if st.RunActivity.Performance.Estimated {
					prefix = "~"
				}
				tps = fmt.Sprintf("%s%.1f tok/s", prefix, st.RunActivity.Performance.TokensPerSecond)
			}
			body = append(body, splitRowANSI(paint(roleMuted, "TTFT "+ttft), paint(rolePrimary, tps), bodyW))
		}
		appendSection("Activity", "", roleWorking, frameR, body)
	}

	// 5. TODOs section
	if cfg.panelVisible("todos") && len(st.Todos) > 0 {
		var body []string
		doneCount := 0
		for _, td := range st.Todos {
			if td.Status == "completed" {
				doneCount++
			}
		}
		shown := 0
		for _, td := range st.Todos {
			if shown >= 6 {
				break
			}
			mark := paint(roleMuted, "○ ")
			txtRole := rolePrimary
			switch td.Status {
			case "in_progress":
				mark = paint(roleWorking, "◐ ")
			case "completed":
				mark = paint(roleSuccess, "✓ ")
				txtRole = roleDim
			}
			body = append(body, mark+paint(txtRole, truncatePlain(td.Text, bodyW-2)))
			shown++
		}
		appendSection("TODOs", fmt.Sprintf("%d/%d", doneCount, len(st.Todos)), roleAccent, roleDim, body)
	}

	// 6. Context section (clean solid bar matching upstream preview)
	if cfg.panelVisible("context") && footer != nil {
		pct := 0.0
		ctxRole := roleContext
		frameR := roleDim
		pctLabel := "--"
		if !footer.ContextUsage.Unknown && footer.ContextUsage.ContextWindow > 0 {
			pct = footer.ContextUsage.Percent
			pctLabel = fmt.Sprintf("%.1f%%", pct)
			if pct >= float64(cfg.ContextDanger) {
				ctxRole = roleError
				frameR = roleError
			} else if pct >= float64(cfg.ContextWarning) {
				ctxRole = roleWarning
				frameR = roleWarning
			}
		}
		barW := bodyW
		if barW < 6 {
			barW = 6
		}
		filled := int(math.Round((pct / 100.0) * float64(barW)))
		if filled < 0 {
			filled = 0
		}
		if filled > barW {
			filled = barW
		}
		bar := paint(ctxRole, strings.Repeat("█", filled)) + paintTint(roleDim, strings.Repeat("█", barW-filled), 0.15)
		detail := fmt.Sprintf("%s / %s", fmtTokens(footer.ContextUsage.Tokens), fmtTokens(footer.ContextUsage.ContextWindow))
		appendSection("Context", "", ctxRole, frameR, []string{
			splitRowANSI(paint(ctxRole, detail), paint(ctxRole, pctLabel), bodyW),
			bar,
			paint(roleMuted, "auto compact"),
		})
	}

	// 7. Usage section (2-column grid matching upstream preview: INPUT/OUTPUT, CACHE/HIT, COST/ACCESS)
	if footer != nil {
		colW := bodyW / 2
		if colW < 8 {
			colW = 8
		}
		totalIn := footer.UsageTotals.Input + footer.UsageTotals.CacheRead
		hitPct := 0.0
		if totalIn > 0 {
			hitPct = (float64(footer.UsageTotals.CacheRead) / float64(totalIn)) * 100.0
		}
		dec := cfg.CurrencyDecimals
		if dec < 0 || dec > 6 {
			dec = 3
		}
		access := "api"
		if footer.UsingSubscription {
			access = "subscription"
		}
		pair := func(l, r string) string {
			return padRightANSI(l, colW) + r
		}
		appendSection("Usage", "", roleAccent, roleDim, []string{
			pair(paint(roleMuted, "INPUT"), paint(roleMuted, "OUTPUT")),
			pair(paint(roleInput, fmtTokens(footer.UsageTotals.Input)), paint(roleOutput, fmtTokens(footer.UsageTotals.Output))),
			pair(paint(roleMuted, "CACHE"), paint(roleMuted, "HIT")),
			pair(paint(roleCache, fmtTokens(footer.UsageTotals.CacheRead)), paint(roleCache, fmt.Sprintf("%.1f%%", hitPct))),
			pair(paint(roleMuted, "COST"), paint(roleMuted, "ACCESS")),
			pair(paint(roleCost, fmt.Sprintf("$%.*f", dec, footer.UsageTotals.Cost)), paint(roleReady, access)),
		})
	}

	// 8. Tools section
	if len(st.ActiveToolNames) > 0 || st.AvailableTools > 0 {
		var body []string
		avail := st.AvailableTools
		if avail < len(st.ActiveToolNames) {
			avail = len(st.ActiveToolNames)
		}
		body = append(body, paint(rolePrimary, fmt.Sprintf("%d / %d active", len(st.ActiveToolNames), avail)))
		colW := bodyW / 2
		for i := 0; i < len(st.ActiveToolNames); i += 2 {
			left := paint(rolePrimary, truncatePlain(st.ActiveToolNames[i], colW-1))
			right := ""
			if i+1 < len(st.ActiveToolNames) {
				right = paint(rolePrimary, truncatePlain(st.ActiveToolNames[i+1], colW-1))
			}
			body = append(body, padRightANSI(left, colW)+right)
		}
		appendSection("Tools", "", roleAccent, roleDim, body)
	}

	// Anchor top or bottom
	if cfg.SidebarAnchor == "bottom" {
		if len(rows) > 0 && rows[len(rows)-1] == "" {
			rows = rows[:len(rows)-1]
		}
		if len(rows) < height {
			pad := make([]string, height-len(rows))
			rows = append(pad, rows...)
		}
	}

	out := make([]string, height)
	divider := paintTint(roleDim, "│", 0.3) + " "
	for i := range height {
		content := ""
		if i < len(rows) {
			content = rows[i]
		}
		out[i] = divider + padRightANSI(content, innerW) + " "
	}
	return out
}

func fmtTokens(n int) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 1_000_000:
		v := float64(n) / 1000.0
		if v >= 100 {
			return fmt.Sprintf("%.0fk", v)
		}
		return fmt.Sprintf("%.1fk", v)
	default:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000.0)
	}
}

func fmtTTFT(ms float64) string {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 {
		return "--"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", int(math.Round(ms)))
	}
	return fmt.Sprintf("%.1fs", ms/1000.0)
}
