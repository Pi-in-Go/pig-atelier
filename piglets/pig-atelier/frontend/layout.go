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
			SidebarStyle:         "framed",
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
			leftParts = append(leftParts, paintBold(roleWorking, "WORKING"))
		case "error":
			leftParts = append(leftParts, paintBold(roleError, "× ERROR"))
		default:
			leftParts = append(leftParts, paintBold(roleReady, "READY"))
		}
	}

	if cfg.segmentVisible("model") && footer != nil {
		if cfg.fieldVisible("model") && footer.Model != "" {
			leftParts = append(leftParts, paintBold(roleAccent, truncatePlain(footer.Model, 28)))
		}
		if cfg.fieldVisible("thinking") && footer.ThinkingLevel != "" {
			r := roleAccent
			if footer.ThinkingLevel == "off" {
				r = roleDim
			}
			leftParts = append(leftParts, paint(roleMuted, "think")+" "+paint(r, SanitizeTerminalText(footer.ThinkingLevel)))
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
			leftParts = append(leftParts, paint(roleMuted, "git")+" "+paint(rolePrimary, truncatePlain(branch, 22)+dirtyMark))
		}
	}

	if cfg.segmentVisible("metrics") && footer != nil {
		if cfg.fieldVisible("input") {
			rightParts = append(rightParts, paint(roleMuted, "in")+" "+paint(roleInput, fmtTokens(footer.UsageTotals.Input)))
		}
		if cfg.fieldVisible("output") {
			rightParts = append(rightParts, paint(roleMuted, "out")+" "+paint(roleOutput, fmtTokens(footer.UsageTotals.Output)))
		}
		if cfg.fieldVisible("cost") {
			dec := cfg.CurrencyDecimals
			if dec < 0 || dec > 6 {
				dec = 3
			}
			costStr := fmt.Sprintf("$%.*f", dec, footer.UsageTotals.Cost)
			if footer.UsingSubscription {
				costStr += " (sub)"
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
			ctxPct = fmt.Sprintf("%.0f%%", pct)
			if pct >= float64(cfg.ContextDanger) {
				ctxRole = roleError
			} else if pct >= float64(cfg.ContextWarning) {
				ctxRole = roleWarning
			}
		}
		rightParts = append(rightParts, paint(roleMuted, "ctx")+" "+paintBold(ctxRole, ctxPct))
	}

	if cfg.segmentVisible("menu") {
		rightParts = append(rightParts, paint(roleMuted, "F6"))
	}

	sep := " " + paint(roleDim, "|") + " "
	left := strings.Join(leftParts, sep)
	right := strings.Join(rightParts, sep)

	// Responsive drop when tight: drop middle right items first while preserving context + activity.
	if visibleWidth(left)+visibleWidth(right)+2 > width && len(rightParts) > 2 {
		right = rightParts[len(rightParts)-2] + sep + rightParts[len(rightParts)-1]
	}
	_ = now
	return splitRowANSI(left, right, width)
}

// renderSidebar renders the Atelier live activity sidebar at width x height.
func renderSidebar(width, height int, footer *fe.Footer, st atelierState, working bool, now time.Time) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	innerW := width - 2
	if innerW < 4 {
		innerW = 4
	}
	cfg := st.Config
	minimal := cfg.SidebarStyle == "minimal"

	var rows []string
	appendPanel := func(title string, rightHeader string, accent role, frameRole role, body []string) {
		if minimal {
			rows = append(rows, splitRowANSI(paintBold(frameRole, "✦ "+title), paint(roleDim, rightHeader), innerW))
			for _, line := range body {
				rows = append(rows, padRightANSI("  "+line, innerW))
			}
			rows = append(rows, "")
			return
		}
		// Framed rounded panel.
		titleChunk := "─ " + paintBold(accent, "✦ "+title) + " "
		rightChunk := ""
		if rightHeader != "" {
			rightChunk = " " + paint(roleDim, rightHeader) + " "
		}
		barBudget := innerW - 2 - visibleWidth(titleChunk) - visibleWidth(rightChunk)
		if barBudget < 1 {
			barBudget = 1
		}
		topLine := paintTint(frameRole, "╭", 0.5) + titleChunk + paintTint(frameRole, strings.Repeat("─", barBudget), 0.5) + rightChunk + paintTint(frameRole, "╮", 0.5)
		rows = append(rows, padRightANSI(topLine, innerW))

		contentW := innerW - 4
		if contentW < 1 {
			contentW = 1
		}
		borderV := paintTint(frameRole, "│", 0.5)
		for _, line := range body {
			rows = append(rows, borderV+" "+padRightANSI(line, contentW)+" "+borderV)
		}
		botLine := paintTint(frameRole, "╰"+strings.Repeat("─", innerW-2)+"╯", 0.5)
		rows = append(rows, botLine)
		rows = append(rows, "")
	}

	// 1. Session panel (opt-in)
	if cfg.panelVisible("session") {
		var body []string
		goal := st.SessionRecap.Goal
		if goal == "" && footer != nil && footer.SessionName != "" {
			goal = footer.SessionName
		}
		if goal == "" {
			body = append(body, paint(roleDim, "Use /atelier goal <text>"))
		} else {
			body = append(body, paintBold(rolePrimary, truncatePlain(goal, innerW-4)))
		}
		status := st.SessionRecap.Status
		for _, td := range st.Todos {
			if td.Status == "in_progress" && td.Text != "" {
				status = td.Text
				break
			}
		}
		if status != "" {
			body = append(body, paint(roleAccent, "› ")+paint(roleMuted, truncatePlain(status, innerW-6)))
		}
		appendPanel("Session", "", roleAccent, roleDim, body)
	}

	// 2. Activity panel
	if cfg.panelVisible("activity") {
		frameR := roleDim
		statusLine := paint(roleReady, "● Ready")
		if working || st.Activity == "working" {
			frameR = roleWorking
			statusLine = paintBold(roleWorking, "◆ Working")
		} else if st.Activity == "error" {
			frameR = roleError
			statusLine = paintBold(roleError, "× Error")
		} else if st.RunActivity.SettledAtMs > 0 && now.UnixMilli()-st.RunActivity.SettledAtMs < 3000 {
			frameR = roleSuccess
			statusLine = paint(roleSuccess, "● Done")
		}
		var body []string
		body = append(body, statusLine)

		// Active + recent tools
		toolRows := 0
		for i, tool := range st.RunActivity.ActiveTools {
			if i >= 3 {
				break
			}
			label := SanitizeTerminalText(tool.Name)
			if tool.Summary != "" {
				label += " " + SanitizeTerminalText(tool.Summary)
			}
			body = append(body, paint(roleWorking, "◐ ")+paint(rolePrimary, truncatePlain(label, innerW-6)))
			toolRows++
		}
		for i, tool := range st.RunActivity.RecentTools {
			if toolRows >= 3 || i >= 3 {
				break
			}
			mark := paint(roleSuccess, "✓ ")
			if tool.Status == "failed" {
				mark = paint(roleError, "✗ ")
			}
			label := SanitizeTerminalText(tool.Name)
			if tool.Summary != "" {
				label += " " + SanitizeTerminalText(tool.Summary)
			}
			body = append(body, mark+paint(roleMuted, truncatePlain(label, innerW-6)))
			toolRows++
		}
		if cfg.ReserveSidebarToolRows {
			if toolRows == 0 {
				body = append(body, paint(roleDim, "No tools yet"))
				toolRows = 1
			}
			for toolRows < reservedToolRows {
				body = append(body, "")
				toolRows++
			}
		}

		// Response speed rows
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
			body = append(body, splitRowANSI(paint(roleMuted, "TTFT"), paint(rolePrimary, ttft), innerW-4))
			body = append(body, splitRowANSI(paint(roleMuted, "Speed"), paint(rolePrimary, tps), innerW-4))
		} else if cfg.ReserveSidebarToolRows {
			body = append(body, splitRowANSI(paint(roleMuted, "TTFT"), paint(roleDim, "--"), innerW-4))
			body = append(body, splitRowANSI(paint(roleMuted, "Speed"), paint(roleDim, "--"), innerW-4))
		}

		rightHdr := ""
		if st.RunActivity.CompletedCount > 0 || st.RunActivity.FailedCount > 0 {
			rightHdr = fmt.Sprintf("%d/%d", st.RunActivity.CompletedCount, st.RunActivity.CompletedCount+st.RunActivity.FailedCount)
		}
		appendPanel("Activity", rightHdr, roleWorking, frameR, body)
	}

	// 3. TODOs panel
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
			body = append(body, mark+paint(txtRole, truncatePlain(td.Text, innerW-6)))
			shown++
		}
		appendPanel("TODOs", fmt.Sprintf("%d/%d", doneCount, len(st.Todos)), roleAccent, roleDim, body)
	}

	// 4. Context panel
	if cfg.panelVisible("context") && footer != nil {
		pct := 0.0
		ctxRole := roleContext
		frameR := roleDim
		pctLabel := "--"
		if !footer.ContextUsage.Unknown && footer.ContextUsage.ContextWindow > 0 {
			pct = footer.ContextUsage.Percent
			pctLabel = fmt.Sprintf("%.0f%%", pct)
			if pct >= float64(cfg.ContextDanger) {
				ctxRole = roleError
				frameR = roleError
			} else if pct >= float64(cfg.ContextWarning) {
				ctxRole = roleWarning
				frameR = roleWarning
			}
		}
		barW := innerW - 4
		if barW < 4 {
			barW = 4
		}
		filled := int(math.Round((pct / 100.0) * float64(barW)))
		if filled < 0 {
			filled = 0
		}
		if filled > barW {
			filled = barW
		}
		bar := paint(ctxRole, strings.Repeat("█", filled)) + paint(roleDim, strings.Repeat("░", barW-filled))
		detail := fmt.Sprintf("%s / %s", fmtTokens(footer.ContextUsage.Tokens), fmtTokens(footer.ContextUsage.ContextWindow))
		appendPanel("Context", pctLabel, ctxRole, frameR, []string{
			bar,
			splitRowANSI(paint(roleMuted, "Window"), paint(rolePrimary, detail), innerW-4),
		})
	}

	// 5. Workspace panel
	if cfg.panelVisible("workspace") && st.WorkspacePulse.Status != "not-repo" {
		frameR := roleDim
		var body []string
		if st.WorkspacePulse.Branch != "" {
			body = append(body, splitRowANSI(paint(roleMuted, "Branch"), paint(rolePrimary, truncatePlain(st.WorkspacePulse.Branch, innerW-14)), innerW-4))
		}
		switch st.WorkspacePulse.Status {
		case "conflict":
			frameR = roleError
			body = append(body, paintBold(roleError, fmt.Sprintf("%d merge conflict(s)", st.WorkspacePulse.Conflicts)))
		case "changed":
			for i, f := range st.WorkspacePulse.Files {
				if i >= 5 {
					body = append(body, paint(roleDim, fmt.Sprintf("+%d more files", len(st.WorkspacePulse.Files)-5)))
					break
				}
				stat := ""
				switch f.Status {
				case "conflict":
					stat = paint(roleError, "!")
				case "new":
					stat = paint(roleSuccess, "new")
				case "binary":
					stat = paint(roleMuted, "bin")
				default:
					stat = paint(roleSuccess, fmt.Sprintf("+%d", f.Added)) + " " + paint(roleError, fmt.Sprintf("-%d", f.Removed))
				}
				body = append(body, splitRowANSI(paint(rolePrimary, truncatePlain(f.Path, innerW-14)), stat, innerW-4))
			}
		case "clean":
			body = append(body, paint(roleDim, "Working tree clean"))
		default:
			body = append(body, paint(roleDim, "Inspecting workspace..."))
		}
		appendPanel("Workspace", "", roleAccent, frameR, body)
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
	divider := paint(roleDim, "│") + " "
	for i := range height {
		content := ""
		if i < len(rows) {
			content = rows[i]
		}
		out[i] = divider + padRightANSI(content, innerW)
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
