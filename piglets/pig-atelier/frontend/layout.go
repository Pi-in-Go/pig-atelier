package frontend

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

const (
	atelierStatePrefix     = "atelier-state:"
	defaultSidebarCols     = 44
	minSidebarCols         = 28
	maxSidebarCols         = 72
	minMainCols            = 64
	autoMainCols           = 80
	autoReopenMargin       = 8
	compactSidebarMaxWidth = 39
	labelColumnWidth       = 12
	maxActiveTools         = 3
	reservedToolRows       = 3
	maxListedFiles         = 5
	maxListedTodos         = 8
	minToolSummaryCols     = 6
	sessionGoalMaxLines    = 2
	sessionStatusMaxLines  = 3
	recapRowGap            = 2
	crownPrefixWidth       = 5 // visibleWidth("╭─ ✦ ")
	completionGlowMs       = 3000
	workingAnimIntervalMs  = 400
	sidebarAnimIntervalMs  = 1000
	placeholderDash        = "—"
	defaultControlShortcut = "f6"
	defaultResizeShortcut  = "ctrl+shift+r"
)

var (
	chartPinkRGB     = rgb{244, 114, 182}
	workingDotFrames = [3]string{"...", "..", "."}
	errorStatusRe    = regexp.MustCompile(`(?i)\b(error|failed?|failure|offline|unavailable)\b`)
	warningStatusRe  = regexp.MustCompile(`(?i)\b(warn(?:ing)?|blocked|degraded)\b`)
	modelDateStampRe = regexp.MustCompile(`[-@]\d{8}$`)
)

// atelierState mirrors the JSON published by components/pi-atelier via ExtensionStatuses.
type atelierState struct {
	Enabled         bool               `json:"enabled"`
	SidebarVisible  bool               `json:"sidebarVisible"`
	SidebarMode     string             `json:"sidebarMode"`
	Activity        string             `json:"activity"`
	WorkingLabel    string             `json:"workingLabel,omitempty"`
	Prefill         *prefillSnap       `json:"prefill,omitempty"`
	Config          atelierConfig      `json:"config"`
	RunActivity     runActivitySnap    `json:"runActivity"`
	WorkspacePulse  workspacePulse     `json:"workspacePulse"`
	Todos           []todoItem         `json:"todos"`
	SessionRecap    sessionRecap       `json:"sessionRecap"`
	SubagentUsage   *subagentUsageSnap `json:"subagentUsage,omitempty"`
	ActiveToolNames []string           `json:"activeToolNames"`
	AvailableTools  int                `json:"availableTools"`
}

type prefillSnap struct {
	Active            bool    `json:"active"`
	Processed         int     `json:"processed"`
	Total             int     `json:"total"`
	UncachedProcessed int     `json:"uncachedProcessed,omitempty"`
	UncachedTotal     int     `json:"uncachedTotal,omitempty"`
	Percent           float64 `json:"percent"`
	RatePerSec        float64 `json:"ratePerSec"`
	ETASec            float64 `json:"etaSec"`
}

type atelierConfig struct {
	Preset                  string        `json:"preset"`
	Density                 string        `json:"density"`
	SegmentLayout           []layoutEntry `json:"segmentLayout"`
	HiddenFooterFields      []string      `json:"hiddenFooterFields"`
	NerdFont                bool          `json:"nerdFont"`
	Shortcut                string        `json:"shortcut"`
	ResizeShortcut          string        `json:"resizeShortcut"`
	ToggleShortcut          string        `json:"toggleShortcut"`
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
	PrefillEnabled          bool          `json:"prefillEnabled"`
	PrefillViews            []string      `json:"prefillViews"`
	SessionRecap            bool          `json:"sessionRecap"`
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
	StartedAt  int64  `json:"startedAt"`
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
	Summarizing  bool    `json:"summarizing,omitempty"`
}

type subagentUsageSnap struct {
	Runs               []subagentUsageRun   `json:"runs"`
	Unavailable        int                  `json:"unavailable"`
	Pending            int                  `json:"pending"`
	Limited            bool                 `json:"limited"`
	CostHistory        []subagentCostSeries `json:"costHistory"`
	HistoryUnavailable int                  `json:"historyUnavailable"`
}

type subagentUsageRun struct {
	ID           string  `json:"id"`
	RunID        string  `json:"runId"`
	Agent        string  `json:"agent"`
	MetadataPath string  `json:"metadataPath,omitempty"`
	Cost         float64 `json:"cost"`
	Priced       bool    `json:"priced"`
}

type subagentCostSeries struct {
	ID        string              `json:"id"`
	RunID     string              `json:"runId"`
	StepIndex int                 `json:"stepIndex"`
	Agent     string              `json:"agent"`
	StartedAt int64               `json:"startedAt"`
	Points    []subagentCostPoint `json:"points"`
	Partial   bool                `json:"partial"`
}

type subagentCostPoint struct {
	At   int64   `json:"at"`
	Cost float64 `json:"cost"`
}

func defaultSegmentLayout() []layoutEntry {
	return []layoutEntry{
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
	}
}

func defaultSidebarPanelLayout() []layoutEntry {
	return []layoutEntry{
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
	}
}

func defaultAtelierState() atelierState {
	return atelierState{
		Enabled:        true,
		SidebarVisible: true,
		SidebarMode:    "manual",
		Activity:       "ready",
		Config: atelierConfig{
			Preset:                  "editorial",
			Density:                 "comfortable",
			Shortcut:                defaultControlShortcut,
			ResizeShortcut:          defaultResizeShortcut,
			ToggleShortcut:          "",
			ContextWarning:          70,
			ContextDanger:           90,
			CurrencyDecimals:        3,
			ShowSidebarOnStartup:    true,
			SidebarWidth:            defaultSidebarCols,
			SidebarStyle:            "framed",
			SidebarAnchor:           "top",
			CompletionNotifications: true,
			ShowFooter:              true,
			PrefillEnabled:          true,
			PrefillViews:            []string{"percent", "tokens", "eta", "rate"},
			SessionRecap:            true,
			SegmentLayout:           defaultSegmentLayout(),
			SidebarPanelLayout:      defaultSidebarPanelLayout(),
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
		return id == "activity" || id == "alerts" || id == "todos" || id == "context" || id == "prefill" || id == "workspace" || id == "subagents"
	}
	for _, e := range c.SidebarPanelLayout {
		if e.ID == id {
			return e.Visible
		}
	}
	return false
}

func (c atelierConfig) currencyDecimals() int {
	if c.CurrencyDecimals < 0 || c.CurrencyDecimals > 6 {
		return 3
	}
	return c.CurrencyDecimals
}

func (c atelierConfig) sidebarStyleOrDefault() string {
	if c.SidebarStyle == "minimal" {
		return "minimal"
	}
	return "framed"
}

// Color helpers that extend sanitize_palette.go with chartPink while preserving
// full compatibility with paletteRGB.
func paintColor(r role, text string) string {
	if noColorEnabled() {
		return text
	}
	if r == roleChartPink {
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[39m", chartPinkRGB.r, chartPinkRGB.g, chartPinkRGB.b, text)
	}
	return paint(r, text)
}

func paintColorBold(r role, text string) string {
	if noColorEnabled() {
		return "\x1b[1m" + text + "\x1b[22m"
	}
	if r == roleChartPink {
		return fmt.Sprintf("\x1b[1;38;2;%d;%d;%dm%s\x1b[22;39m", chartPinkRGB.r, chartPinkRGB.g, chartPinkRGB.b, text)
	}
	return paintBold(r, text)
}

func paintColorTint(r role, text string, strength float64) string {
	if noColorEnabled() {
		return text
	}
	if r == roleChartPink {
		mix := func(a, b uint8) uint8 {
			v := float64(a) + (float64(b)-float64(a))*strength
			if v < 0 {
				return 0
			}
			if v > 255 {
				return 255
			}
			return uint8(v + 0.5)
		}
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[39m",
			mix(tintBase.r, chartPinkRGB.r),
			mix(tintBase.g, chartPinkRGB.g),
			mix(tintBase.b, chartPinkRGB.b),
			text,
		)
	}
	return paintTint(r, text, strength)
}

// extractAtelierState scans Footer.ExtensionStatuses for the JSON state payload
// published by components/pi-atelier and returns the remaining user-visible statuses.
func extractAtelierState(statuses []string, prev atelierState) (atelierState, []string, bool) {
	out := prev
	found := false
	var other []string
	for _, raw := range statuses {
		clean := SanitizeTerminalText(raw)
		if idx := strings.Index(clean, atelierStatePrefix); idx >= 0 {
			payload := strings.TrimSpace(clean[idx+len(atelierStatePrefix):])
			var parsed atelierState
			if json.Unmarshal([]byte(payload), &parsed) == nil {
				out = parsed
				found = true
			}
			// Never leak raw atelier-state payloads (even malformed ones) into
			// user-visible statuses or alert matching.
			continue
		}
		if clean != "" {
			other = append(other, clean)
		}
	}
	return out, other, found
}

// effectiveSidebarWidth returns the actual sidebar column width for a terminal of
// totalCols columns, or 0 when the sidebar is hidden or the terminal is too narrow.
func effectiveSidebarWidth(totalCols int, st atelierState, autoCollapsed bool) (width int, nextAutoCollapsed bool) {
	if !st.Enabled || !st.SidebarVisible {
		return 0, autoCollapsed
	}
	pref := st.Config.SidebarWidth
	if pref <= 0 {
		pref = defaultSidebarCols
	} else if pref < minSidebarCols {
		pref = minSidebarCols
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

// ---------------------------------------------------------------------------
// Dual-Surface Status Rail (src/footer.ts)
// ---------------------------------------------------------------------------

type footerSymbols struct {
	brand       string
	model       string
	thinking    string
	git         string
	workspace   string
	input       string
	output      string
	cache       string
	performance string
	speed       string
	context     string
	autoCompact string
	menu        string
	separator   string
}

var nerdFooterSymbols = footerSymbols{
	brand:       "\ue795",
	model:       "\ueb08",
	thinking:    "\uf0eb",
	git:         "\uf418",
	workspace:   "\uf07b",
	input:       "\uf019",
	output:      "\uf093",
	cache:       "\uf1c0",
	performance: "\uf017",
	speed:       "\uf0e7",
	context:     "\uf2db",
	autoCompact: "\uf021",
	menu:        "\uf013",
	separator:   "\ue0b1",
}

var plainFooterSymbols = footerSymbols{
	brand:       "",
	model:       "",
	thinking:    "think",
	git:         "git",
	workspace:   "",
	input:       "in",
	output:      "out",
	cache:       "cache",
	performance: "TTFT",
	speed:       "TPS",
	context:     "ctx",
	autoCompact: "auto",
	menu:        "",
	separator:   "|",
}

type footerItemMeta struct {
	zone     string // "left" or "right"
	group    string
	dropRank float64
	header   bool
}

var footerMeta = map[string]footerItemMeta{
	"pi":          {zone: "left", group: "pi", dropRank: 5, header: true},
	"brand":       {zone: "left", group: "brand", dropRank: 0, header: true},
	"status":      {zone: "left", group: "status", dropRank: 0, header: true},
	"activity":    {zone: "left", group: "activity", dropRank: math.Inf(1), header: true},
	"model":       {zone: "left", group: "model", dropRank: 60, header: true},
	"thinking":    {zone: "left", group: "model", dropRank: 10, header: true},
	"workspace":   {zone: "left", group: "workspace", dropRank: 50, header: true},
	"git":         {zone: "left", group: "workspace", dropRank: 55, header: true},
	"input":       {zone: "right", group: "usage", dropRank: 40, header: false},
	"output":      {zone: "right", group: "usage", dropRank: 40, header: false},
	"cache":       {zone: "right", group: "usage", dropRank: 50, header: false},
	"cost":        {zone: "right", group: "usage", dropRank: 20, header: false},
	"performance": {zone: "right", group: "performance", dropRank: 45, header: false},
	"context":     {zone: "right", group: "context", dropRank: math.Inf(1), header: true},
	"menu":        {zone: "right", group: "menu", dropRank: 0, header: false},
}

type footerItem struct {
	id      string
	full    string
	compact string
	zone    string
}

type displayValue struct {
	text      string
	available bool
}

func paintDisplayValue(v displayValue, r role) string {
	if v.available {
		return paintColor(r, v.text)
	}
	return paintColor(roleDim, v.text)
}

func footerIcon(symbol, text string, r role) string {
	if symbol == "" {
		return text
	}
	return paintColor(r, symbol) + " " + text
}

func footerMetric(label string, v displayValue, r role) string {
	return paintColor(roleMuted, label) + " " + paintDisplayValue(v, r)
}

func footerWorkingDots(now time.Time) string {
	idx := int((now.UnixMilli() / workingAnimIntervalMs) % int64(len(workingDotFrames)))
	if idx < 0 {
		idx = 0
	}
	return workingDotFrames[idx]
}

func footerActivityText(st atelierState, workingDots string, compact bool, nerdFont bool) string {
	act := st.Activity
	if act == "" {
		act = "ready"
	}
	actRole := roleReady
	switch act {
	case "working":
		actRole = roleWorking
	case "error":
		actRole = roleError
	}
	fallback := strings.ToUpper(act)
	label := fallback
	dots := ""
	if act == "working" && !compact {
		if wl := SanitizeTerminalText(strings.TrimSpace(st.WorkingLabel)); wl != "" {
			label = wl
		} else {
			label = "Working"
		}
		dots = workingDots
		if pad := len(workingDotFrames[0]) - len(dots); pad > 0 {
			dots += strings.Repeat(" ", pad)
		}
	}
	marker := ""
	if act == "error" {
		marker = "× "
	} else if nerdFont {
		marker = "● "
	}
	return paintColorBold(actRole, marker+label+dots)
}

func footerContextRole(pct float64, hasPct bool, cfg atelierConfig, fallback role) role {
	if !hasPct {
		return fallback
	}
	if pct >= float64(cfg.ContextDanger) {
		return roleError
	}
	if pct >= float64(cfg.ContextWarning) {
		return roleWarning
	}
	return roleContext
}

type derivedMetrics struct {
	usageAvailable  bool
	costAvailable   bool
	input           int
	output          int
	cacheRead       int
	cacheWrite      int
	hasCacheHit     bool
	cacheHitPercent float64
	cost            float64
	subscription    bool
	hasContext      bool
	contextTokens   int
	contextWindow   int
	contextPercent  float64
	autoCompact     bool
}

func deriveMetrics(footer *fe.Footer) derivedMetrics {
	if footer == nil {
		return derivedMetrics{}
	}
	u := footer.UsageTotals
	usageAvail := u.Input > 0 || u.Output > 0 || u.CacheRead > 0 || u.CacheWrite > 0 || u.Cost > 0
	costAvail := u.Cost > 0 || footer.UsingSubscription || usageAvail
	var hasHit bool
	var hitPct float64
	if footer.LatestCacheHitRate != nil && !math.IsNaN(*footer.LatestCacheHitRate) && !math.IsInf(*footer.LatestCacheHitRate, 0) {
		hasHit = true
		hitPct = *footer.LatestCacheHitRate
	} else if prompt := u.Input + u.CacheRead + u.CacheWrite; prompt > 0 {
		hasHit = true
		hitPct = (float64(u.CacheRead) / float64(prompt)) * 100.0
	}
	hasCtx := !footer.ContextUsage.Unknown && footer.ContextUsage.ContextWindow > 0
	return derivedMetrics{
		usageAvailable:  usageAvail,
		costAvailable:   costAvail,
		input:           u.Input,
		output:          u.Output,
		cacheRead:       u.CacheRead,
		cacheWrite:      u.CacheWrite,
		hasCacheHit:     hasHit,
		cacheHitPercent: hitPct,
		cost:            u.Cost,
		subscription:    footer.UsingSubscription,
		hasContext:      hasCtx,
		contextTokens:   footer.ContextUsage.Tokens,
		contextWindow:   footer.ContextUsage.ContextWindow,
		contextPercent:  footer.ContextUsage.Percent,
		autoCompact:     footer.AutoCompact,
	}
}

func responsePerfValues(perf *responsePerf) (ttft displayValue, tps displayValue) {
	ttft = displayValue{text: placeholderDash, available: false}
	tps = displayValue{text: placeholderDash, available: false}
	if perf == nil {
		return ttft, tps
	}
	if !math.IsNaN(perf.TTFTMs) && !math.IsInf(perf.TTFTMs, 0) && perf.TTFTMs >= 0 {
		ttft = displayValue{text: fmtTTFT(perf.TTFTMs), available: true}
	}
	if perf.HasTPS && !math.IsNaN(perf.TokensPerSecond) && !math.IsInf(perf.TokensPerSecond, 0) && perf.TokensPerSecond >= 0 {
		prefix := ""
		if perf.Estimated {
			prefix = "~"
		}
		tps = displayValue{text: fmt.Sprintf("%s%.1f", prefix, perf.TokensPerSecond), available: true}
	}
	return ttft, tps
}

func workspaceLabelFromCwd(cwd string) string {
	clean := SanitizeTerminalText(strings.TrimSpace(cwd))
	if clean == "" {
		return ""
	}
	if clean == "/" || clean == "~" {
		return clean
	}
	trimmed := strings.TrimRight(clean, "/")
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 {
		return trimmed[idx+1:]
	}
	return trimmed
}

func buildFooterItems(st atelierState, footer *fe.Footer, otherStatuses []string, now time.Time) []footerItem {
	cfg := st.Config
	sym := plainFooterSymbols
	if cfg.NerdFont {
		sym = nerdFooterSymbols
	}
	layout := cfg.SegmentLayout
	if len(layout) == 0 {
		layout = defaultSegmentLayout()
	}
	m := deriveMetrics(footer)
	dots := footerWorkingDots(now)
	compactDensity := cfg.Density == "compact"

	var items []footerItem
	add := func(id, full, compact string) {
		if compact == "" {
			compact = full
		}
		if compactDensity {
			full = compact
		}
		items = append(items, footerItem{
			id:      id,
			full:    full,
			compact: compact,
			zone:    footerMeta[id].zone,
		})
	}

	for _, entry := range layout {
		if !entry.Visible {
			continue
		}
		switch entry.ID {
		case "pi":
			add("pi", paintColorBold(roleAccent, "π"), "")
		case "brand":
			add("brand", footerIcon(sym.brand, paintColor(roleMuted, "ATELIER"), roleAccent), "")
		case "activity":
			add(
				"activity",
				footerActivityText(st, dots, false, cfg.NerdFont),
				footerActivityText(st, dots, true, cfg.NerdFont),
			)
		case "model":
			if footer != nil {
				model := SanitizeTerminalText(strings.TrimSpace(footer.Model))
				if model != "" && model != "unknown" && cfg.fieldVisible("model") {
					paintM := func(text string) string {
						return footerIcon(sym.model, paintColorBold(roleAccent, text), roleAccent)
					}
					add("model", paintM(model), paintM(truncatePlain(model, 24)))
				}
				thinking := SanitizeTerminalText(strings.TrimSpace(footer.ThinkingLevel))
				if thinking != "" && cfg.fieldVisible("thinking") {
					thRole := roleAccent
					if thinking == "off" {
						thRole = roleDim
					}
					add("thinking", footerIcon(sym.thinking, paintColor(thRole, thinking), thRole), "")
				}
			}
		case "git":
			if footer != nil && cfg.fieldVisible("workspace") {
				if ws := workspaceLabelFromCwd(footer.Cwd); ws != "" {
					paintWS := func(text string) string {
						return footerIcon(sym.workspace, paintColor(roleCache, text), roleCache)
					}
					add("workspace", paintWS(ws), paintWS(truncatePlain(ws, 18)))
				}
			}
			branch := SanitizeTerminalText(strings.TrimSpace(st.WorkspacePulse.Branch))
			if branch == "" && footer != nil {
				branch = SanitizeTerminalText(strings.TrimSpace(footer.GitBranch))
			}
			if branch != "" && cfg.fieldVisible("branch") {
				dirty := ""
				if st.WorkspacePulse.Dirty {
					dirty = paintColor(roleWarning, "*")
				}
				paintBr := func(text string) string {
					return footerIcon(sym.git, paintColor(roleInput, text)+dirty, roleInput)
				}
				add("git", paintBr(branch), paintBr(truncatePlain(branch, 18)))
			}
		case "statuses":
			var cleaned []string
			for _, raw := range otherStatuses {
				if s := SanitizeTerminalText(strings.TrimSpace(raw)); s != "" {
					cleaned = append(cleaned, s)
				}
			}
			if len(cleaned) > 0 {
				add("status", paintColor(roleMuted, strings.Join(cleaned, " ")), "")
			}
		case "metrics":
			inVal := displayValue{text: placeholderDash, available: false}
			outVal := displayValue{text: placeholderDash, available: false}
			if m.usageAvailable {
				inVal = displayValue{text: fmtTokens(m.input), available: true}
				outVal = displayValue{text: fmtTokens(m.output), available: true}
			}
			cacheVal0 := displayValue{text: placeholderDash, available: false}
			cacheVal1 := displayValue{text: placeholderDash, available: false}
			if m.hasCacheHit {
				cacheVal0 = displayValue{text: fmt.Sprintf("%.0f%%", m.cacheHitPercent), available: true}
				cacheVal1 = displayValue{text: fmt.Sprintf("%.1f%%", m.cacheHitPercent), available: true}
			}
			if cfg.fieldVisible("input") {
				inIconRole := roleDim
				if inVal.available {
					inIconRole = roleInput
				}
				add(
					"input",
					footerIcon(sym.input, paintDisplayValue(inVal, roleInput), inIconRole),
					footerIcon(sym.input, paintDisplayValue(inVal, roleInput), roleMuted),
				)
			}
			if cfg.fieldVisible("output") {
				outIconRole := roleDim
				if outVal.available {
					outIconRole = roleOutput
				}
				add(
					"output",
					footerIcon(sym.output, paintDisplayValue(outVal, roleOutput), outIconRole),
					footerIcon(sym.output, paintDisplayValue(outVal, roleOutput), roleMuted),
				)
			}
			if cfg.fieldVisible("cache") {
				cacheIconRole := roleDim
				if cacheVal0.available {
					cacheIconRole = roleCache
				}
				cacheFullText := paintDisplayValue(cacheVal0, roleCache)
				if cfg.Preset == "classic" {
					readVal := displayValue{text: placeholderDash, available: false}
					writeVal := displayValue{text: placeholderDash, available: false}
					if m.usageAvailable {
						readVal = displayValue{text: fmtTokens(m.cacheRead), available: true}
						writeVal = displayValue{text: fmtTokens(m.cacheWrite), available: true}
					}
					parts := []string{footerMetric("read", readVal, roleCache)}
					if m.cacheWrite > 0 {
						parts = append(parts, footerMetric("write", writeVal, roleCache))
					}
					parts = append(parts, footerMetric("hit", cacheVal1, roleCache))
					cacheFullText = strings.Join(parts, " ")
				}
				add(
					"cache",
					footerIcon(sym.cache, cacheFullText, cacheIconRole),
					footerIcon(sym.cache, paintDisplayValue(cacheVal0, roleCache), roleMuted),
				)
			}
			if cfg.fieldVisible("cost") {
				dec := cfg.currencyDecimals()
				costVal := displayValue{text: "$" + placeholderDash, available: false}
				if m.costAvailable {
					costVal = displayValue{text: fmt.Sprintf("$%.*f", dec, math.Max(0, m.cost)), available: true}
				}
				costStr := paintDisplayValue(costVal, roleCost)
				if m.subscription {
					costStr += paintColor(roleMuted, " (sub)")
				}
				add("cost", costStr, "")
			}
		case "performance":
			ttftVal, tpsVal := responsePerfValues(st.RunActivity.Performance)
			speedUnit := ""
			if tpsVal.available && cfg.NerdFont {
				speedUnit = paintColor(roleMuted, "/s")
			}
			var parts []string
			if cfg.fieldVisible("ttft") {
				parts = append(parts, footerIcon(sym.performance, paintDisplayValue(ttftVal, roleOutput), roleMuted))
			}
			if cfg.fieldVisible("tps") {
				parts = append(parts, footerIcon(sym.speed, paintDisplayValue(tpsVal, roleOutput)+speedUnit, roleMuted))
			}
			if len(parts) > 0 {
				add("performance", strings.Join(parts, "  "), "")
			}
		case "context":
			ctxRole := footerContextRole(m.contextPercent, m.hasContext, cfg, roleContext)
			ctxVal := displayValue{text: placeholderDash, available: false}
			if m.hasContext {
				ctxVal = displayValue{text: fmt.Sprintf("%.1f%%", m.contextPercent), available: true}
			}
			compact := footerIcon(sym.context, paintDisplayValue(ctxVal, ctxRole), ctxRole)
			win := ""
			if m.contextWindow > 0 && cfg.fieldVisible("contextWindow") {
				win = paintColor(roleMuted, " / "+fmtTokens(m.contextWindow))
			}
			autoComp := ""
			if m.autoCompact && cfg.fieldVisible("autoCompact") {
				autoComp = " " + paintColor(roleMuted, sym.autoCompact)
			}
			add("context", compact+win+autoComp, compact)
		case "menu":
			defLabel := strings.ToUpper(defaultControlShortcut)
			configured := strings.ToLower(SanitizeTerminalText(strings.TrimSpace(cfg.Shortcut)))
			shortcut := defLabel
			if configured != "" && configured != defaultControlShortcut {
				shortcut = defLabel + " / " + strings.ToUpper(configured)
			}
			rendered := paintColor(roleMenu, shortcut)
			add("menu", footerIcon(sym.menu, rendered, roleMenu), rendered)
		}
	}
	return items
}

func renderFooterZone(items []footerItem, compactIDs map[string]bool, separator string) string {
	var b strings.Builder
	for i, placed := range items {
		text := placed.full
		if compactIDs[placed.id] {
			text = placed.compact
		}
		if i > 0 {
			prev := items[i-1]
			prevGroup := footerMeta[prev.id].group
			curGroup := footerMeta[placed.id].group
			if prevGroup != curGroup {
				b.WriteString(paintColor(roleDim, " "+separator+" "))
			} else if curGroup == "model" || curGroup == "workspace" {
				b.WriteString(paintColor(roleDim, " · "))
			} else {
				b.WriteString("  ")
			}
		}
		b.WriteString(text)
	}
	return b.String()
}

func composeFooter(items []footerItem, width int, separator string, flow bool) string {
	if width <= 0 || len(items) == 0 {
		return ""
	}
	active := make([]footerItem, len(items))
	copy(active, items)
	compactIDs := make(map[string]bool)

	zoneText := func(side string) string {
		var subset []footerItem
		for _, it := range active {
			if it.zone == side {
				subset = append(subset, it)
			}
		}
		return renderFooterZone(subset, compactIDs, separator)
	}
	flowGap := visibleWidth(" " + separator + " ")
	measured := func() int {
		lt := zoneText("left")
		rt := zoneText("right")
		extra := 0
		if lt != "" && rt != "" {
			if flow {
				extra = flowGap
			} else {
				extra = 2
			}
		}
		return visibleWidth(lt) + visibleWidth(rt) + extra
	}

	var dropped []footerItem
	dropCandidates := func(cands []footerItem) {
		for _, cand := range cands {
			if measured() <= width {
				return
			}
			idx := -1
			for i, a := range active {
				if a.id == cand.id {
					idx = i
					break
				}
			}
			if idx < 0 {
				continue
			}
			active = append(active[:idx], active[idx+1:]...)
			dropped = append(dropped, cand)
		}
	}

	isReq := func(it footerItem) bool {
		return math.IsInf(footerMeta[it.id].dropRank, 1)
	}

	var droppable []footerItem
	for _, it := range active {
		if !isReq(it) {
			droppable = append(droppable, it)
		}
	}
	sort.SliceStable(droppable, func(i, j int) bool {
		return footerMeta[droppable[i].id].dropRank < footerMeta[droppable[j].id].dropRank
	})

	// Response performance yields before contributed statuses and the menu.
	var perfCands, rankZeroCands []footerItem
	for _, it := range droppable {
		if it.id == "performance" {
			perfCands = append(perfCands, it)
		}
		if footerMeta[it.id].dropRank == 0 {
			rankZeroCands = append(rankZeroCands, it)
		}
	}
	dropCandidates(perfCands)
	dropCandidates(rankZeroCands)

	// Give up secondary detail first; retain model and prompt icons.
	if measured() > width {
		compactIDs["context"] = true
	}
	if measured() > width {
		for _, it := range active {
			if it.id != "activity" && it.full != it.compact {
				compactIDs[it.id] = true
			}
		}
	}
	dropCandidates(droppable)
	for _, it := range active {
		if measured() <= width {
			break
		}
		if isReq(it) && it.full != it.compact {
			compactIDs[it.id] = true
		}
	}

	// Bring back dropped items, most important first, if a wide late drop freed room.
	for i := len(dropped) - 1; i >= 0; i-- {
		if measured() > width {
			break
		}
		cand := dropped[i]
		prev := make([]footerItem, len(active))
		copy(prev, active)
		prevIDs := make(map[string]bool, len(prev)+1)
		for _, p := range prev {
			prevIDs[p.id] = true
		}
		prevIDs[cand.id] = true
		var next []footerItem
		for _, orig := range items {
			if prevIDs[orig.id] {
				next = append(next, orig)
			}
		}
		active = next
		if measured() > width {
			active = prev
		}
	}

	if flow && measured() > width {
		return ""
	}

	leftText := zoneText("left")
	rightText := zoneText("right")
	if flow {
		var joined string
		switch {
		case leftText != "" && rightText != "":
			joined = leftText + paintColor(roleDim, " "+separator+" ") + rightText
		case leftText != "":
			joined = leftText
		default:
			joined = rightText
		}
		return truncateANSI(joined, width)
	}
	gap := width - visibleWidth(leftText) - visibleWidth(rightText)
	if leftText != "" && rightText != "" && gap >= 2 {
		return leftText + strings.Repeat(" ", gap) + rightText
	}
	var joined string
	switch {
	case leftText != "" && rightText != "":
		joined = leftText + "  " + rightText
	case leftText != "":
		joined = leftText
	default:
		joined = rightText
	}
	return truncateANSI(joined, width)
}

// renderHeaderRail renders the top-of-composer header surface in dual-surface mode
// (pi, brand, activity, model, thinking, workspace, git, context, statuses).
func renderHeaderRail(width int, st atelierState, footer *fe.Footer, otherStatuses []string, now time.Time) string {
	if width <= 0 {
		return ""
	}
	items := buildFooterItems(st, footer, otherStatuses, now)
	var placed []footerItem
	for _, it := range items {
		if footerMeta[it.id].header {
			placed = append(placed, it)
		}
	}
	sep := plainFooterSymbols.separator
	if st.Config.NerdFont {
		sep = nerdFooterSymbols.separator
	}
	return composeFooter(placed, width, sep, true)
}

// renderStatusRail renders Atelier's bottom telemetry rail (metrics, performance, menu)
// with dropRank-based responsive layout.
func renderStatusRail(width int, st atelierState, footer *fe.Footer, otherStatuses []string, now time.Time) string {
	if width <= 0 {
		return ""
	}
	items := buildFooterItems(st, footer, otherStatuses, now)
	m := deriveMetrics(footer)
	ttftVal, tpsVal := responsePerfValues(st.RunActivity.Performance)
	cfg := st.Config

	avail := map[string]bool{
		"input":       m.usageAvailable,
		"output":      m.usageAvailable,
		"cache":       m.hasCacheHit || (cfg.Preset == "classic" && m.usageAvailable),
		"cost":        m.costAvailable,
		"performance": (cfg.fieldVisible("ttft") && ttftVal.available) || (cfg.fieldVisible("tps") && tpsVal.available),
	}

	var placed []footerItem
	for _, it := range items {
		if footerMeta[it.id].header {
			continue
		}
		if ok, hasGate := avail[it.id]; hasGate && !ok {
			continue
		}
		zone := "left"
		if it.id == "performance" || it.id == "menu" {
			zone = "right"
		}
		it.zone = zone
		placed = append(placed, it)
	}

	sep := plainFooterSymbols.separator
	if cfg.NerdFont {
		sep = nerdFooterSymbols.separator
	}
	line := composeFooter(placed, width, sep, false)
	if len(placed) > 0 {
		allRight := true
		for _, p := range placed {
			if p.zone != "right" {
				allRight = false
				break
			}
		}
		if allRight {
			if pad := width - visibleWidth(line); pad > 0 {
				return strings.Repeat(" ", pad) + line
			}
		}
	}
	return truncateANSI(line, width)
}

// ---------------------------------------------------------------------------
// Sidebar (src/sidebar.ts)
// ---------------------------------------------------------------------------

var panelIcons = map[string]string{
	"session":   "\ueb4b",
	"agent":     "\ueb08",
	"activity":  "\ueb31",
	"alerts":    "\uea6c",
	"todos":     "\ueab3",
	"context":   "\uf2db",
	"prefill":   "\uf252",
	"workspace": "\ueae1",
	"usage":     "\ueb03",
	"subagents": "\uea7e",
	"tools":     "\ueb6d",
}

const emptySidebarIcon = "\uebd2"

var panelHue = map[string]role{
	"session":   roleContext,
	"agent":     roleInput,
	"activity":  roleReady,
	"alerts":    roleWarning,
	"todos":     roleChartPink,
	"context":   roleCache,
	"prefill":   roleWorking,
	"workspace": roleAccent,
	"usage":     roleChartGold,
	"subagents": roleOutput,
	"tools":     roleChartPink,
}

type sidebarGlyphs struct {
	working      string
	ready        string
	err          string
	toolRunning  string
	toolDone     string
	toolFailed   string
	todoDone     string
	todoActive   string
	todoPending  string
	alertError   string
	alertWarning string
	statusLead   string
}

var plainSidebarGlyphs = sidebarGlyphs{
	working:      "◆",
	ready:        "●",
	err:          "×",
	toolRunning:  "◐",
	toolDone:     "✓",
	toolFailed:   "✗",
	todoDone:     "✓",
	todoActive:   "◐",
	todoPending:  "○",
	alertError:   "✕",
	alertWarning: "▲",
	statusLead:   "›",
}

var nerdSidebarGlyphs = sidebarGlyphs{
	working:      "\uea77",
	ready:        "\ueba4",
	err:          "\uea87",
	toolRunning:  "\uea77",
	toolDone:     "\ueab2",
	toolFailed:   "\uea76",
	todoDone:     "\uebb3",
	todoActive:   "\uf042",
	todoPending:  "\uebb5",
	alertError:   "\uea87",
	alertWarning: "\uea6c",
	statusLead:   "\ueab6",
}

var (
	dropRankReservedToolRow  = -1.0
	dropRankToolName         = 0.0
	dropRankMoreFiles        = 3.0
	dropRankListedFile       = 5.0
	dropRankStaleFiles       = 6.0
	dropRankToolsStatus      = 10.0
	dropRankSessionRecapBy   = 15.0
	dropRankSubagents        = 18.0
	dropRankUsage            = 20.0
	dropRankAgent            = 28.0
	dropRankWorkspace        = 30.0
	dropRankOlderRecentTool  = 50.0
	dropRankAggregate        = 60.0
	dropRankMoreRunning      = 65.0
	dropRankLatestRecentTool = 70.0
	dropRankActiveTool       = 75.0
	dropRankAlerts           = 80.0
	dropRankPerformance      = 85.0
	dropRankSessionStatus    = 87.0
	dropRankSession          = 88.0
	dropRankTodos            = 90.0
	dropRankPrefill          = 100.0
	dropRankRequired         = math.Inf(1)
)

type sidebarSection struct {
	id              string
	title           string
	summary         string
	compactSummary  string
	summaryOptional bool
	hue             role
	icon            string
	lit             role
}

type sidebarGroup struct {
	name       string
	section    *sidebarSection
	rows       []string
	dropRank   float64
	summarizes []string
	requires   []string
}

func chromeRows(style string) int {
	if style == "minimal" {
		return 2
	}
	return 3
}

func sidebarSplitRow(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	if right == "" {
		return truncateANSIWithEllipsis(left, width)
	}
	rw := visibleWidth(right)
	if rw+1 >= width {
		return truncateANSIWithEllipsis(right, width)
	}
	fittedLeft := truncateANSIWithEllipsis(left, width-rw-1)
	gap := width - visibleWidth(fittedLeft) - rw
	if gap < 1 {
		gap = 1
	}
	return fittedLeft + strings.Repeat(" ", gap) + right
}

func truncateANSIWithEllipsis(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	return truncateANSI(s, maxCols-1) + "…"
}

func truncateStartPlain(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if visibleWidth(text) <= width {
		return text
	}
	if width == 1 {
		return "…"
	}
	runes := []rune(text)
	var tail []rune
	w := 0
	for i := len(runes) - 1; i >= 0; i-- {
		rw := runeCellWidth(runes[i])
		if w+rw > width-1 {
			break
		}
		tail = append(tail, runes[i])
		w += rw
	}
	for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
		tail[i], tail[j] = tail[j], tail[i]
	}
	return "…" + string(tail)
}

func fitPath(path string, width int) string {
	if width <= 0 {
		return ""
	}
	if visibleWidth(path) <= width {
		return path
	}
	dirs := strings.Split(path, "/")
	name := dirs[len(dirs)-1]
	dirs = dirs[:len(dirs)-1]
	tail := name
	for i := len(dirs) - 1; i >= 0; i-- {
		next := dirs[i] + "/" + tail
		if visibleWidth(next)+2 > width {
			break
		}
		tail = next
	}
	if visibleWidth(tail)+2 <= width {
		return "…/" + tail
	}
	if visibleWidth(name) <= width {
		return name
	}
	if width <= 3 {
		return truncateStartPlain(name, width)
	}
	endWithEllipsis := truncateStartPlain(name, (width-1)/2+1)
	end := strings.TrimPrefix(endWithEllipsis, "…")
	leadBudget := width - visibleWidth(end) - 1
	return truncateANSI(name, leadBudget) + "…" + end
}

func labeledRow(label, value string, width int, valRole, lblRole role) string {
	if width <= 0 {
		return ""
	}
	lblMax := min(labelColumnWidth, max(0, width-8))
	left := truncatePlain(label, lblMax)
	rightMax := max(0, width-visibleWidth(left)-1)
	right := truncatePlain(value, rightMax)
	gap := max(1, width-visibleWidth(left)-visibleWidth(right))
	return truncateANSI(paintColor(lblRole, left)+strings.Repeat(" ", gap)+paintColor(valRole, right), width)
}

func progressMeter(percent float64, meterWidth int, r role, style string) string {
	if meterWidth <= 0 {
		return ""
	}
	fullGlyph := "█"
	partialRunes := []rune("▏▎▍▌▋▊▉")
	trackGlyph := "░"
	if style == "minimal" {
		fullGlyph = "━"
		partialRunes = []rune("╸")
		trackGlyph = "─"
	}
	steps := len(partialRunes) + 1
	clamped := math.Max(0, math.Min(100, percent))
	units := int(math.Round((clamped * float64(meterWidth*steps)) / 100.0))
	if clamped > 0 && units < 1 {
		units = 1
	}
	if units > meterWidth*steps {
		units = meterWidth * steps
	}
	full := units / steps
	partial := units % steps
	var fill strings.Builder
	fill.WriteString(strings.Repeat(fullGlyph, full))
	if partial > 0 {
		fill.WriteRune(partialRunes[partial-1])
	}
	rem := meterWidth - full
	if partial > 0 {
		rem--
	}
	if rem < 0 {
		rem = 0
	}
	return paintColor(r, fill.String()) + paintColor(roleDim, strings.Repeat(trackGlyph, rem))
}

func isCompletionGlowing(act runActivitySnap, now time.Time) bool {
	if act.Phase != "settled" {
		return false
	}
	settledAt := act.SettledAtMs
	if settledAt <= 0 && act.StartedAtMs > 0 && act.DurationMs >= 0 {
		settledAt = act.StartedAtMs + act.DurationMs
	}
	if settledAt <= 0 {
		return false
	}
	since := now.UnixMilli() - settledAt
	return since >= 0 && since < completionGlowMs
}

func formatDuration(durationMs int64) string {
	if durationMs < 0 {
		durationMs = 0
	}
	totalSec := durationMs / 1000
	if totalSec < 1 {
		return "<1s"
	}
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	mins := totalSec / 60
	secs := totalSec % 60
	if mins < 60 {
		return fmt.Sprintf("%dm %02ds", mins, secs)
	}
	hours := mins / 60
	remMins := mins % 60
	return fmt.Sprintf("%dh %02dm", hours, remMins)
}

func formatAge(elapsedMs int64) string {
	if elapsedMs < 0 {
		elapsedMs = 0
	}
	mins := elapsedMs / 60000
	if mins < 1 {
		return "just now"
	}
	if mins < 60 {
		return fmt.Sprintf("%dm ago", mins)
	}
	hours := mins / 60
	if hours < 24 {
		return fmt.Sprintf("%dh ago", hours)
	}
	return fmt.Sprintf("%dd ago", hours/24)
}

func formatRecapCost(cost float64) string {
	if cost < 0 {
		cost = 0
	}
	if cost < 0.01 {
		return fmt.Sprintf("$%.4f", cost)
	}
	return fmt.Sprintf("$%.3f", cost)
}

func shortModelName(model string) string {
	if idx := strings.IndexByte(model, '/'); idx >= 0 {
		model = model[idx+1:]
	}
	return modelDateStampRe.ReplaceAllString(model, "")
}

func sidebarContextRole(pct float64, hasPct bool, cfg atelierConfig) role {
	r := footerContextRole(pct, hasPct, cfg, roleDim)
	if r == roleContext {
		return roleCache
	}
	return r
}

func wrapLines(text string, width, maxLines int) []string {
	if maxLines <= 0 {
		return nil
	}
	safeW := max(1, width)
	clean := SanitizeTerminalText(strings.TrimSpace(text))
	if clean == "" {
		return nil
	}
	// Word-wrap respecting cell width.
	words := strings.Fields(clean)
	var wrapped []string
	var line strings.Builder
	lineW := 0
	flush := func() {
		if line.Len() > 0 {
			wrapped = append(wrapped, line.String())
			line.Reset()
			lineW = 0
		}
	}
	for _, word := range words {
		ww := visibleWidth(word)
		if lineW == 0 {
			if ww <= safeW {
				line.WriteString(word)
				lineW = ww
			} else {
				// Hard-break overly long token.
				for _, r := range word {
					rw := runeCellWidth(r)
					if lineW+rw > safeW && lineW > 0 {
						flush()
					}
					line.WriteRune(r)
					lineW += rw
				}
			}
			continue
		}
		if lineW+1+ww <= safeW {
			line.WriteByte(' ')
			line.WriteString(word)
			lineW += 1 + ww
		} else {
			flush()
			if ww <= safeW {
				line.WriteString(word)
				lineW = ww
			} else {
				for _, r := range word {
					rw := runeCellWidth(r)
					if lineW+rw > safeW && lineW > 0 {
						flush()
					}
					line.WriteRune(r)
					lineW += rw
				}
			}
		}
	}
	flush()
	if len(wrapped) == 0 {
		return nil
	}
	if len(wrapped) <= maxLines {
		out := make([]string, len(wrapped))
		for i, l := range wrapped {
			out[i] = truncatePlain(l, safeW)
		}
		return out
	}
	out := make([]string, maxLines)
	for i := range maxLines {
		out[i] = truncatePlain(wrapped[i], safeW)
	}
	out[maxLines-1] = truncatePlain(out[maxLines-1]+" …", safeW)
	return out
}

func runSummaryText(act runActivitySnap, now time.Time) (ctx string, elapsed string, ok bool) {
	if act.Phase == "" || act.Phase == "idle" {
		return "", "", false
	}
	nowMs := now.UnixMilli()
	if act.Phase == "settled" {
		dur := act.DurationMs
		if dur <= 0 && act.StartedAtMs > 0 {
			dur = nowMs - act.StartedAtMs
		}
		return "last run ", formatDuration(dur), true
	}
	dur := int64(0)
	if act.StartedAtMs > 0 {
		dur = nowMs - act.StartedAtMs
	}
	if act.TurnNumber > 0 {
		ctx = fmt.Sprintf("Turn %d  ", act.TurnNumber)
	}
	return ctx, formatDuration(dur), true
}

func activityStatusRow(st atelierState, width int, now time.Time, g sidebarGlyphs) string {
	act := st.Activity
	if act == "" {
		act = "ready"
	}
	var glyph, label string
	var r role
	switch act {
	case "working":
		glyph, label, r = g.working, "Working", roleWorking
	case "error":
		glyph, label, r = g.err, "Error", roleError
	default:
		glyph, label, r = g.ready, "Ready", roleReady
	}
	status := paintColor(r, glyph) + " " + paintColorBold(r, label)
	ctx, elapsed, ok := runSummaryText(st.RunActivity, now)
	if !ok {
		return sidebarSplitRow(status, "", width)
	}
	full := ctx + elapsed
	rightText := elapsed
	if visibleWidth(status)+1+visibleWidth(full) <= width {
		rightText = full
	}
	return sidebarSplitRow(status, paintColor(roleMuted, rightText), width)
}

func toolNameColWidth(tools []toolAct, contentWidth int) int {
	widest := 4
	for _, t := range tools {
		name := SanitizeTerminalText(t.Name)
		if name == "" {
			name = "tool"
		}
		if w := visibleWidth(name); w > widest {
			widest = w
		}
	}
	return min(widest, min(10, max(0, contentWidth)))
}

func toolActivityRow(tool toolAct, contentWidth, nameWidth int, now time.Time, g sidebarGlyphs) string {
	var r role
	var glyphChar string
	switch tool.Status {
	case "running":
		r, glyphChar = roleWorking, g.toolRunning
	case "failed":
		r, glyphChar = roleError, g.toolFailed
	default:
		r, glyphChar = roleReady, g.toolDone
	}
	glyph := paintColor(r, glyphChar)
	elapsed := tool.DurationMs
	if elapsed <= 0 && tool.StartedAt > 0 {
		elapsed = now.UnixMilli() - tool.StartedAt
	}
	trailing := ""
	if tool.Status != "done" || elapsed >= 1000 {
		if tool.Status != "done" || tool.DurationMs > 0 || tool.StartedAt > 0 {
			trailing = formatDuration(elapsed)
		}
	}
	trailingW := 0
	if trailing != "" {
		trailingW = visibleWidth(trailing) + 1
	}
	avail := max(0, contentWidth-trailingW-2)
	tName := SanitizeTerminalText(tool.Name)
	if tName == "" {
		tName = "tool"
	}
	tSummary := SanitizeTerminalText(tool.Summary)
	trailRole := r
	if tool.Status == "done" {
		trailRole = roleMuted
	}
	if tSummary == "" {
		parts := []string{glyph, paintColor(roleMuted, truncatePlain(tName, avail))}
		if trailing != "" {
			parts = append(parts, paintColor(trailRole, trailing))
		}
		return truncateANSI(strings.Join(parts, " "), contentWidth)
	}
	fittedNameW := min(nameWidth, max(min(4, avail), avail-minToolSummaryCols-1))
	summaryW := avail - fittedNameW - 1
	if summaryW < 3 {
		fittedNameW = min(nameWidth, avail)
		summaryW = 0
	}
	var parts []string
	parts = append(parts, glyph)
	if fittedNameW > 0 {
		parts = append(parts, padRightANSI(paintColor(roleMuted, truncatePlain(tName, fittedNameW)), fittedNameW))
	}
	if summaryW > 0 {
		parts = append(parts, padRightANSI(paintColor(rolePrimary, truncatePlain(tSummary, summaryW)), summaryW))
	}
	if trailing != "" {
		parts = append(parts, paintColor(trailRole, trailing))
	}
	return truncateANSI(strings.Join(parts, " "), contentWidth)
}

func toolCountRow(act runActivitySnap) string {
	total := act.CompletedCount + act.FailedCount
	unit := "tools"
	if total == 1 {
		unit = "tool"
	}
	base := fmt.Sprintf("%d %s", total, unit)
	if act.FailedCount > 0 {
		return paintColor(roleMuted, base+", ") + paintColor(roleError, fmt.Sprintf("%d failed", act.FailedCount))
	}
	return paintColor(roleMuted, base)
}

func responsePerfSidebarRows(act runActivitySnap, width int) []string {
	ttft, tps := responsePerfValues(act.Performance)
	ttftRole := roleDim
	if ttft.available {
		ttftRole = roleOutput
	}
	tpsRole := roleDim
	tpsText := tps.text
	if tps.available {
		tpsRole = roleOutput
		tpsText = tps.text + " tok/s"
	}
	speedLbl := "Output speed"
	if width < 25 {
		speedLbl = "Speed"
	}
	return []string{
		labeledRow("First token", ttft.text, width, ttftRole, roleMuted),
		labeledRow(speedLbl, tpsText, width, tpsRole, roleMuted),
	}
}

func buildActivityGroups(st atelierState, width int, now time.Time, g sidebarGlyphs, reserveRows bool) []sidebarGroup {
	act := st.RunActivity
	var lit role
	switch {
	case st.Activity == "working":
		lit = roleWorking
	case st.Activity == "error":
		lit = roleError
	case isCompletionGlowing(act, now):
		lit = roleSuccess
	}
	sec := &sidebarSection{id: "activity", title: "Activity", lit: lit}

	running := act.Phase == "running"
	activeIDs := make(map[string]bool, len(act.ActiveTools))
	for _, t := range act.ActiveTools {
		activeIDs[t.ID] = true
	}
	sortedActive := make([]toolAct, len(act.ActiveTools))
	copy(sortedActive, act.ActiveTools)
	sort.SliceStable(sortedActive, func(i, j int) bool {
		return sortedActive[i].StartedAt < sortedActive[j].StartedAt
	})
	visibleActive := sortedActive
	if running && len(sortedActive) > maxActiveTools {
		visibleActive = sortedActive[len(sortedActive)-maxActiveTools:]
	}
	hiddenActive := len(sortedActive) - len(visibleActive)

	var recent []toolAct
	for _, t := range act.RecentTools {
		if !activeIDs[t.ID] {
			recent = append(recent, t)
			if len(recent) >= 3 {
				break
			}
		}
	}

	var withSummary []toolAct
	for _, t := range visibleActive {
		if t.Summary != "" {
			withSummary = append(withSummary, t)
		}
	}
	for _, t := range recent {
		if t.Summary != "" {
			withSummary = append(withSummary, t)
		}
	}
	nameW := toolNameColWidth(withSummary, width)

	var moreRunning []string
	if hiddenActive > 0 {
		moreRunning = []string{paintColor(roleMuted, fmt.Sprintf("%d more running", hiddenActive))}
	}
	toolCount := act.CompletedCount + act.FailedCount
	var aggRows []string
	if toolCount > 0 {
		aggRows = []string{toolCountRow(act)}
	}
	var summarizes []string
	if toolCount > 0 && toolCount <= len(recent) {
		for _, t := range recent {
			summarizes = append(summarizes, "activityRecent:"+t.ID)
		}
	}

	var perfRows []string
	perfRank := dropRankPerformance
	isIdle := act.Phase == "" || act.Phase == "idle"
	if !isIdle || reserveRows || act.Performance != nil {
		perfRows = responsePerfSidebarRows(act, width)
	}
	if isIdle && act.Performance == nil {
		perfRank = dropRankReservedToolRow + 0.5
	}

	groups := []sidebarGroup{
		{
			name:     "activityStatus",
			section:  sec,
			rows:     []string{activityStatusRow(st, width, now, g)},
			dropRank: dropRankRequired,
		},
		{
			name:     "activityPerformance",
			section:  sec,
			rows:     perfRows,
			dropRank: perfRank,
		},
	}
	for i, t := range visibleActive {
		groups = append(groups, sidebarGroup{
			name:     "activityActive:" + t.ID,
			section:  sec,
			rows:     []string{toolActivityRow(t, width, nameW, now, g)},
			dropRank: dropRankActiveTool + float64(i+1)/100.0,
		})
	}
	groups = append(groups, sidebarGroup{
		name:     "activityMoreRunning",
		section:  sec,
		rows:     moreRunning,
		dropRank: dropRankMoreRunning,
	})
	for i, t := range recent {
		rank := dropRankLatestRecentTool
		if i > 0 {
			rank = dropRankOlderRecentTool + float64(len(recent)-i-1)
		}
		groups = append(groups, sidebarGroup{
			name:     "activityRecent:" + t.ID,
			section:  sec,
			rows:     []string{toolActivityRow(t, width, nameW, now, g)},
			dropRank: rank,
		})
	}
	if reserveRows {
		filled := len(visibleActive) + len(moreRunning) + len(recent)
		for slot := filled; slot < reservedToolRows; slot++ {
			row := ""
			if slot == 0 {
				msg := "No tools yet"
				if act.Phase == "settled" {
					msg = "No tools used"
				}
				row = paintColor(roleDim, truncatePlain(msg, width))
			}
			groups = append(groups, sidebarGroup{
				name:     fmt.Sprintf("activityReserved:%d", slot),
				section:  sec,
				rows:     []string{row},
				dropRank: dropRankReservedToolRow - float64(slot)/100.0,
			})
		}
	}
	groups = append(groups, sidebarGroup{
		name:       "activityAggregate",
		section:    sec,
		rows:       aggRows,
		dropRank:   dropRankAggregate,
		summarizes: summarizes,
	})
	return groups
}

type diffCols struct {
	added   int
	removed int
	width   int
}

func signedCount(sign string, count int) string {
	if count <= 0 {
		return ""
	}
	return sign + fmtTokens(count)
}

func fileAddedText(f changedFile) string {
	switch f.Status {
	case "new":
		return "new"
	case "binary":
		return "binary"
	case "conflict":
		if f.Added == 0 && f.Removed == 0 {
			return "conflict"
		}
		return signedCount("+", f.Added)
	default:
		return signedCount("+", f.Added)
	}
}

func fileRemovedText(f changedFile) string {
	if f.Status != "modified" && f.Status != "conflict" {
		return ""
	}
	return signedCount("−", f.Removed)
}

func computeDiffCols(files []changedFile, totalAdded, totalRemoved int) diffCols {
	added := visibleWidth(signedCount("+", totalAdded))
	removed := visibleWidth(signedCount("−", totalRemoved))
	maxLabel := 0
	for _, f := range files {
		counted := f.Status == "modified" || (f.Status == "conflict" && (f.Added > 0 || f.Removed > 0))
		if counted {
			if w := visibleWidth(fileAddedText(f)); w > added {
				added = w
			}
			if w := visibleWidth(fileRemovedText(f)); w > removed {
				removed = w
			}
		} else {
			if w := visibleWidth(fileAddedText(f)); w > maxLabel {
				maxLabel = w
			}
		}
	}
	numeric := added
	if removed > 0 {
		numeric += removed + 1
	}
	return diffCols{added: added, removed: removed, width: max(numeric, maxLabel)}
}

func padStart(s string, width int) string {
	w := visibleWidth(s)
	if w >= width {
		return s
	}
	return strings.Repeat(" ", width-w) + s
}

func formatDiffCells(added, removed string, cols diffCols, addedRole role) string {
	addedCell := paintColor(addedRole, padStart(added, cols.added))
	if cols.removed > 0 {
		return addedCell + " " + paintColor(roleError, padStart(removed, cols.removed))
	}
	return addedCell
}

func formatChangedFileRow(f changedFile, cols diffCols, width int) string {
	conflict := f.Status == "conflict"
	var right string
	if f.Status == "modified" || (conflict && (f.Added > 0 || f.Removed > 0)) {
		addRole := roleChartGreen
		if conflict {
			addRole = roleError
		}
		right = formatDiffCells(fileAddedText(f), fileRemovedText(f), cols, addRole)
	} else {
		lblRole := roleMuted
		if f.Status == "new" {
			lblRole = roleChartGreen
		} else if conflict {
			lblRole = roleError
		}
		right = paintColor(lblRole, padStart(fileAddedText(f), cols.width))
	}
	room := max(1, width-visibleWidth(right)-1)
	rawPath := SanitizeTerminalText(f.Path)
	if rawPath == "" {
		rawPath = placeholderDash
	}
	fitted := fitPath(rawPath, room)
	var left string
	if conflict {
		left = paintColor(roleError, fitted)
	} else {
		nameStart := strings.LastIndexByte(fitted, '/') + 1
		left = paintColor(roleMuted, fitted[:nameStart]) + paintColor(rolePrimary, fitted[nameStart:])
	}
	return sidebarSplitRow(left, right, width)
}

func buildWorkspaceGroups(pulse workspacePulse, width int) []sidebarGroup {
	sec := &sidebarSection{
		id:              "workspace",
		title:           "Changed files",
		summaryOptional: true,
	}
	if pulse.Conflicts > 0 {
		sec.lit = roleError
	}
	switch pulse.Status {
	case "inspecting", "":
		return []sidebarGroup{{name: "changedFilesLead", section: sec, rows: []string{paintColor(roleDim, "Checking…")}, dropRank: dropRankWorkspace}}
	case "not-repo":
		return []sidebarGroup{{name: "changedFilesLead", section: sec, rows: []string{paintColor(roleDim, "Not a Git repository")}, dropRank: dropRankWorkspace}}
	case "unavailable":
		return []sidebarGroup{{name: "changedFilesLead", section: sec, rows: []string{paintColor(roleWarning, "Git unavailable")}, dropRank: dropRankWorkspace}}
	}
	var staleRows []string
	if pulse.Status == "stale" {
		staleRows = []string{paintColor(roleDim, "May be out of date")}
	}
	changedCount := pulse.TrackedFiles + pulse.UntrackedFiles
	if changedCount <= 0 {
		changedCount = len(pulse.Files)
	}
	if pulse.Status == "clean" || changedCount <= 0 {
		return []sidebarGroup{
			{name: "changedFilesLead", section: sec, rows: []string{paintColor(roleDim, "No changes")}, dropRank: dropRankWorkspace},
			{name: "changedFilesStale", section: sec, rows: staleRows, dropRank: dropRankStaleFiles},
		}
	}
	shown := pulse.Files
	if len(shown) > maxListedFiles {
		shown = shown[:maxListedFiles]
	}
	totalAdded := pulse.LinesAdded
	totalRemoved := pulse.LinesRemoved
	if totalAdded == 0 && totalRemoved == 0 {
		for _, f := range pulse.Files {
			totalAdded += f.Added
			totalRemoved += f.Removed
		}
	}
	cols := computeDiffCols(shown, totalAdded, totalRemoved)
	if totalAdded > 0 || totalRemoved > 0 {
		sec.summary = formatDiffCells(signedCount("+", totalAdded), signedCount("−", totalRemoved), cols, roleChartGreen)
	}
	rows := make([]string, len(shown))
	for i, f := range shown {
		rows[i] = formatChangedFileRow(f, cols, width)
	}
	remaining := changedCount - len(shown)
	var moreRows []string
	if remaining > 0 {
		if len(rows) > 0 {
			moreRows = []string{paintColor(roleMuted, fmt.Sprintf("%d more", remaining))}
		} else {
			moreRows = []string{paintColor(roleMuted, fmt.Sprintf("%d changed files", remaining))}
		}
	}
	var leadRows []string
	var extraRows []string
	if len(rows) > 0 {
		leadRows = rows[:1]
		extraRows = rows[1:]
	}
	groups := []sidebarGroup{
		{name: "changedFilesLead", section: sec, rows: leadRows, dropRank: dropRankWorkspace},
	}
	for i, r := range extraRows {
		groups = append(groups, sidebarGroup{
			name:     fmt.Sprintf("changedFile:%d", i),
			section:  sec,
			rows:     []string{r},
			dropRank: dropRankListedFile + float64(len(extraRows)-i)/100.0,
		})
	}
	groups = append(groups,
		sidebarGroup{name: "changedFilesMore", section: sec, rows: moreRows, dropRank: dropRankMoreFiles},
		sidebarGroup{name: "changedFilesStale", section: sec, rows: staleRows, dropRank: dropRankStaleFiles},
	)
	return groups
}

func buildTodoGroups(st atelierState, width int, g sidebarGlyphs) []sidebarGroup {
	if len(st.Todos) == 0 {
		return nil
	}
	done := 0
	for _, td := range st.Todos {
		if td.Status == "completed" {
			done++
		}
	}
	listed := st.Todos
	if len(st.Todos) > maxListedTodos {
		listed = make([]todoItem, 0, len(st.Todos)-done)
		for _, td := range st.Todos {
			if td.Status != "completed" {
				listed = append(listed, td)
			}
		}
	}
	shown := listed
	if len(shown) > maxListedTodos {
		shown = shown[:maxListedTodos]
	}
	overflow := len(listed) - len(shown)

	sumRole := roleMuted
	if done == len(st.Todos) {
		sumRole = roleReady
	}
	sec := &sidebarSection{
		id:      "todos",
		title:   "Todos",
		summary: paintColor(sumRole, fmt.Sprintf("%d of %d", done, len(st.Todos))),
	}
	rows := make([]string, 0, len(shown)+1)
	for _, td := range shown {
		var glyphRole role
		var glyphChar string
		textRole := rolePrimary
		switch td.Status {
		case "completed":
			glyphRole, glyphChar, textRole = roleReady, g.todoDone, roleDim
		case "in_progress":
			glyphRole, glyphChar = roleWarning, g.todoActive
		default:
			glyphRole, glyphChar = roleDim, g.todoPending
		}
		text := truncatePlain(td.Text, max(0, width-2))
		rows = append(rows, paintColor(glyphRole, glyphChar)+" "+paintColor(textRole, text))
	}
	if overflow > 0 {
		rows = append(rows, paintColor(roleMuted, fmt.Sprintf("%d more", overflow)))
	}
	return []sidebarGroup{{name: "todos", section: sec, rows: rows, dropRank: dropRankTodos}}
}

func buildAlertGroups(otherStatuses []string, width int, g sidebarGlyphs) []sidebarGroup {
	type alertEntry struct {
		r    role
		text string
	}
	var alerts []alertEntry
	for _, raw := range otherStatuses {
		clean := SanitizeTerminalText(strings.TrimSpace(raw))
		if clean == "" {
			continue
		}
		if errorStatusRe.MatchString(clean) {
			alerts = append(alerts, alertEntry{r: roleError, text: clean})
		} else if warningStatusRe.MatchString(clean) {
			alerts = append(alerts, alertEntry{r: roleWarning, text: clean})
		}
	}
	if len(alerts) == 0 {
		return nil
	}
	lit := roleWarning
	for _, a := range alerts {
		if a.r == roleError {
			lit = roleError
			break
		}
	}
	sec := &sidebarSection{id: "alerts", title: "Alerts", lit: lit}
	rows := make([]string, len(alerts))
	for i, a := range alerts {
		glyph := g.alertWarning
		if a.r == roleError {
			glyph = g.alertError
		}
		rows[i] = paintColor(a.r, truncatePlain(glyph+" "+a.text, width))
	}
	return []sidebarGroup{{name: "alerts", section: sec, rows: rows, dropRank: dropRankAlerts}}
}

func buildContextGroups(st atelierState, footer *fe.Footer, width int, style string) []sidebarGroup {
	m := deriveMetrics(footer)
	sec := &sidebarSection{id: "context", title: "Context"}
	if !m.hasContext {
		return []sidebarGroup{{
			name:     "context",
			section:  sec,
			rows:     []string{paintColor(roleDim, "Unavailable")},
			dropRank: dropRankRequired,
		}}
	}
	ctxRole := sidebarContextRole(m.contextPercent, true, st.Config)
	if ctxRole == roleWarning || ctxRole == roleError {
		sec.lit = ctxRole
	}
	pct := math.Max(0, m.contextPercent)
	pctText := fmt.Sprintf("%.1f%%", pct)
	meterW := width - visibleWidth(pctText) - 1
	percentage := paintColorBold(ctxRole, pctText)
	winText := placeholderDash
	if m.contextWindow > 0 {
		winText = fmtTokens(m.contextWindow)
	}
	sec.summary = paintColor(roleMuted, fmtTokens(m.contextTokens)+" of "+winText)
	sec.compactSummary = paintColor(roleMuted, fmtTokens(m.contextTokens)+"/"+winText)
	row := percentage
	if meterW >= 4 {
		row = progressMeter(pct, meterW, ctxRole, style) + " " + percentage
	}
	return []sidebarGroup{{
		name:     "context",
		section:  sec,
		rows:     []string{row},
		dropRank: dropRankRequired,
	}}
}

func buildPrefillGroups(st atelierState, width int, style string) []sidebarGroup {
	pf := st.Prefill
	if pf == nil || !pf.Active {
		return nil
	}
	views := st.Config.PrefillViews
	if len(views) == 0 {
		views = []string{"percent", "tokens", "eta", "rate"}
	}
	hasView := func(v string) bool {
		for _, x := range views {
			if x == v {
				return true
			}
		}
		return false
	}

	pct := pf.Percent
	if pct <= 1.0 && pct >= 0 {
		pct *= 100.0
	}
	if pct == 0 && pf.Total > 0 && pf.Processed > 0 {
		pct = (float64(pf.Processed) / float64(pf.Total)) * 100.0
	}
	pct = math.Max(0, math.Min(100, pct))

	pctText := ""
	if hasView("percent") {
		pctText = fmt.Sprintf("%d%%", int(math.Round(pct)))
	}
	pctW := visibleWidth(pctText)
	meterW := max(0, width-pctW-func() int {
		if pctText != "" {
			return 1
		}
		return 0
	}())
	meter := progressMeter(pct, meterW, roleWorking, style)
	percentage := paintColorBold(roleWorking, pctText)
	barRow := meter
	if pctText != "" && meterW > 0 {
		barRow = meter + " " + percentage
	} else if pctText != "" {
		barRow = percentage
	}

	rows := []string{barRow}

	etaText := ""
	if hasView("eta") && pf.ETASec > 0 && !math.IsNaN(pf.ETASec) && !math.IsInf(pf.ETASec, 0) {
		sec := max(1, int(math.Round(pf.ETASec)))
		etaText = fmt.Sprintf("~%ds", sec)
	}
	rateText := ""
	if hasView("rate") && pf.RatePerSec > 0 && !math.IsNaN(pf.RatePerSec) && !math.IsInf(pf.RatePerSec, 0) {
		rateText = fmtTokens(int(math.Round(pf.RatePerSec))) + " tok/s"
	}
	seen := make(map[string]bool)
	for _, v := range views {
		if seen[v] {
			continue
		}
		seen[v] = true
		switch v {
		case "tokens":
			proc := pf.UncachedProcessed
			tot := pf.UncachedTotal
			if tot <= 0 {
				proc = pf.Processed
				tot = pf.Total
			}
			rows = append(rows, labeledRow("Tokens", fmtTokens(proc)+" / "+fmtTokens(tot), width, rolePrimary, roleMuted))
		case "eta":
			if etaText != "" {
				val := etaText
				if rateText != "" {
					val = etaText + " · " + rateText
				}
				rows = append(rows, labeledRow("First token", val, width, rolePrimary, roleMuted))
			}
		case "rate":
			if rateText != "" && etaText == "" {
				rows = append(rows, labeledRow("Speed", rateText, width, rolePrimary, roleMuted))
			}
		}
	}

	sec := &sidebarSection{id: "prefill", title: "Prefill", lit: roleWorking}
	return []sidebarGroup{{name: "prefill", section: sec, rows: rows, dropRank: dropRankPrefill}}
}

func buildSessionGroups(st atelierState, footer *fe.Footer, width int, g sidebarGlyphs, now time.Time) []sidebarGroup {
	recap := st.SessionRecap
	goalText := SanitizeTerminalText(strings.TrimSpace(recap.Goal))
	goalSource := recap.GoalSource
	if goalText == "" && footer != nil {
		if sn := SanitizeTerminalText(strings.TrimSpace(footer.SessionName)); sn != "" {
			goalText = sn
			goalSource = "name"
		}
	}

	var goalRows []string
	if goalText != "" {
		for _, l := range wrapLines(goalText, width, sessionGoalMaxLines) {
			if goalSource == "name" {
				goalRows = append(goalRows, paintColor(rolePrimary, l))
			} else {
				goalRows = append(goalRows, paintColorBold(rolePrimary, l))
			}
		}
	} else {
		hint := "Set a goal with /atelier goal"
		if st.Config.SessionRecap {
			hint = "Goal is written once the task is clear"
		}
		for _, l := range wrapLines(hint, width, sessionGoalMaxLines) {
			goalRows = append(goalRows, paintColor(roleDim, l))
		}
	}

	statusText := SanitizeTerminalText(strings.TrimSpace(recap.Status))
	statusSource := recap.StatusSource
	if statusText == "" {
		for _, td := range st.Todos {
			if td.Status == "in_progress" {
				statusText = SanitizeTerminalText(strings.TrimSpace(td.Text))
				statusSource = "todo"
				break
			}
		}
	}

	var statusRows []string
	if statusText != "" {
		isTodo := statusSource == "todo"
		leadGlyph := g.statusLead
		mark := paintColor(panelHue["session"], leadGlyph)
		textRole := roleMuted
		if isTodo {
			leadGlyph = g.todoActive
			mark = paintColor(roleWorking, leadGlyph)
			textRole = roleWorking
		}
		indent := visibleWidth(leadGlyph) + 1
		wrapped := wrapLines(statusText, max(1, width-indent), sessionStatusMaxLines)
		for i, l := range wrapped {
			prefix := strings.Repeat(" ", indent)
			if i == 0 {
				prefix = mark + " "
			}
			statusRows = append(statusRows, prefix+paintColor(textRole, l))
		}
	}

	sec := &sidebarSection{
		id:              "session",
		title:           "Session",
		summaryOptional: true,
	}
	if recap.Summarizing {
		sec.summary = paintColor(roleDim, "updating…")
		sec.compactSummary = paintColor(roleDim, "…")
	} else if st.Activity != "working" && recap.LastRunAtMs > 0 {
		sec.summary = paintColor(roleDim, formatAge(now.UnixMilli()-recap.LastRunAtMs))
	}

	var recapByRows []string
	if recap.Model != "" || recap.Cost > 0 {
		costStr := ""
		if recap.Cost > 0 {
			costStr = formatRecapCost(recap.Cost)
			if recap.Subscription {
				costStr += " (sub)"
			}
		}
		modelStr := ""
		if recap.Model != "" {
			modelStr = SanitizeTerminalText(shortModelName(recap.Model))
		}
		left := modelStr
		if !(modelStr != "" && visibleWidth(modelStr)+recapRowGap+visibleWidth(costStr) <= width) {
			if costStr != "" {
				left = "recap"
			}
		}
		if left != "" || costStr != "" {
			recapByRows = []string{"", paintColor(roleDim, sidebarSplitRow(left, costStr, width))}
		}
	}

	return []sidebarGroup{
		{name: "sessionGoal", section: sec, rows: goalRows, dropRank: dropRankSession},
		{name: "sessionStatus", section: sec, rows: statusRows, dropRank: dropRankSessionStatus},
		{name: "sessionRecapBy", section: sec, rows: recapByRows, dropRank: dropRankSessionRecapBy, requires: []string{"sessionStatus"}},
	}
}

func buildAgentGroups(footer *fe.Footer, width int) []sidebarGroup {
	var modelID, provider, thinking, sessionName string
	var subscription bool
	if footer != nil {
		modelID = SanitizeTerminalText(strings.TrimSpace(footer.Model))
		if modelID == "unknown" {
			modelID = ""
		}
		provider = SanitizeTerminalText(strings.TrimSpace(footer.Provider))
		thinking = SanitizeTerminalText(strings.TrimSpace(footer.ThinkingLevel))
		sessionName = SanitizeTerminalText(strings.TrimSpace(footer.SessionName))
		subscription = footer.UsingSubscription
	}
	knownModel := modelID != "" || provider != ""

	modelVal := paintColor(roleDim, placeholderDash)
	if modelID != "" {
		modelVal = paintColorBold(rolePrimary, modelID)
	}
	provVal, provRole := placeholderDash, roleDim
	if provider != "" {
		provVal, provRole = provider, rolePrimary
	}
	thinkVal, thinkRole := placeholderDash, roleDim
	if thinking != "" {
		thinkVal, thinkRole = thinking, rolePrimary
	}
	billVal, billRole := placeholderDash, roleDim
	if knownModel {
		billRole = rolePrimary
		if subscription {
			billVal = "Subscription"
		} else {
			billVal = "Metered"
		}
	}

	rows := []string{
		sidebarSplitRow(paintColor(roleMuted, "Model"), modelVal, width),
		labeledRow("Provider", provVal, width, provRole, roleMuted),
		labeledRow("Thinking", thinkVal, width, thinkRole, roleMuted),
		labeledRow("Billing", billVal, width, billRole, roleMuted),
	}
	if sessionName != "" {
		rows = append(rows, labeledRow("Session", sessionName, width, rolePrimary, roleMuted))
	}
	sec := &sidebarSection{id: "agent", title: "Agent"}
	return []sidebarGroup{{name: "agent", section: sec, rows: rows, dropRank: dropRankAgent}}
}

func buildUsageGroups(st atelierState, footer *fe.Footer, width int) []sidebarGroup {
	m := deriveMetrics(footer)
	var rows []string
	if m.usageAvailable {
		hitText := placeholderDash
		hitRole := roleDim
		if m.hasCacheHit {
			hitText = fmt.Sprintf("%.1f%%", m.cacheHitPercent)
			hitRole = rolePrimary
		}
		rows = append(rows,
			labeledRow("Input", fmtUsageTokens(m.input), width, roleInput, roleMuted),
			labeledRow("Output", fmtUsageTokens(m.output), width, roleOutput, roleMuted),
			labeledRow("Cache read", fmtUsageTokens(m.cacheRead), width, roleCache, roleMuted),
			labeledRow("Cache hit", hitText, width, hitRole, roleMuted),
		)
	}
	if m.costAvailable {
		dec := st.Config.currencyDecimals()
		rows = append(rows, labeledRow("Cost", fmt.Sprintf("$%.*f", dec, math.Max(0, m.cost)), width, roleCost, roleMuted))
	}
	sec := &sidebarSection{id: "usage", title: "Usage"}
	return []sidebarGroup{{name: "usage", section: sec, rows: rows, dropRank: dropRankUsage}}
}

const (
	maxSubagentChartSeries = 4
	maxSubagentListedRuns  = 4
)

var (
	subagentChartRoles = [...]role{roleChartPink, roleChartGreen, roleChartGold, roleAccent}
	sparklineRunes     = [...]rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
)

func fmtCost(cost float64, decimals int) string {
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		cost = 0
	}
	if decimals < 0 {
		decimals = 3
	}
	return fmt.Sprintf("$%.*f", decimals, cost)
}

func renderSubagentSparkline(points []subagentCostPoint, maxCost float64, width int) string {
	if width <= 0 || len(points) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(width * 3)
	for col := range width {
		var idx int
		if width == 1 || len(points) == 1 {
			idx = len(points) - 1
		} else {
			idx = col * (len(points) - 1) / (width - 1)
		}
		v := points[idx].Cost
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			v = 0
		}
		level := 0
		if maxCost > 0 {
			frac := v / maxCost
			if frac > 1 {
				frac = 1
			}
			level = int(math.Round(frac * float64(len(sparklineRunes)-1)))
			if level < 0 {
				level = 0
			}
			if level >= len(sparklineRunes) {
				level = len(sparklineRunes) - 1
			}
		}
		b.WriteRune(sparklineRunes[level])
	}
	return b.String()
}

func buildSubagentGroups(st atelierState, width int) []sidebarGroup {
	u := st.SubagentUsage
	if u == nil || (len(u.Runs) == 0 && u.Pending == 0 && u.Unavailable == 0 && len(u.CostHistory) == 0 && !u.Limited) {
		return nil
	}
	dec := st.Config.currencyDecimals()

	var totalCost float64
	hasPriced := false
	for _, r := range u.Runs {
		if r.Priced && !math.IsNaN(r.Cost) && !math.IsInf(r.Cost, 0) && r.Cost >= 0 {
			totalCost += r.Cost
			hasPriced = true
		}
	}

	sec := &sidebarSection{id: "subagents", title: "Subagents"}
	switch {
	case hasPriced:
		sec.summary = paintColor(roleCost, fmtCost(totalCost, dec))
	case u.Pending > 0:
		sec.summary = paintColor(roleDim, "pending")
	}

	var rows []string

	// Collect cost-history series with at least one point and compute shared scale.
	var activeSeries []subagentCostSeries
	maxCost := 0.0
	anyPartialSeries := false
	for _, s := range u.CostHistory {
		if s.Partial {
			anyPartialSeries = true
		}
		if len(s.Points) == 0 {
			continue
		}
		activeSeries = append(activeSeries, s)
		for _, pt := range s.Points {
			if !math.IsNaN(pt.Cost) && !math.IsInf(pt.Cost, 0) && pt.Cost > maxCost {
				maxCost = pt.Cost
			}
		}
	}

	if len(activeSeries) > 0 && width >= 12 {
		shown := activeSeries
		if len(shown) > maxSubagentChartSeries {
			shown = shown[len(shown)-maxSubagentChartSeries:]
		}
		for i, s := range shown {
			r := subagentChartRoles[i%len(subagentChartRoles)]
			name := SanitizeTerminalText(s.Agent)
			if name == "" {
				name = "agent"
			}
			lastCost := s.Points[len(s.Points)-1].Cost
			costStr := fmtCost(lastCost, dec)
			costW := visibleWidth(costStr)

			// Allocate space: [name] [sparkline] [cost]
			sparkW := min(10, max(4, width/3))
			nameMax := width - sparkW - costW - 2
			if nameMax < 4 {
				sparkW = max(2, width-4-costW-2)
				nameMax = max(1, width-sparkW-costW-2)
			}
			if sparkW >= 2 && nameMax >= 1 {
				spark := renderSubagentSparkline(s.Points, maxCost, sparkW)
				left := paintColor(r, truncatePlain(name, nameMax))
				right := paintColor(r, spark) + " " + paintColor(roleCost, costStr)
				rows = append(rows, sidebarSplitRow(left, right, width))
			} else {
				rows = append(rows, sidebarSplitRow(paintColor(r, name), paintColor(roleCost, costStr), width))
			}
		}
	} else if len(u.Runs) > 0 {
		// Top runs by cost (stable order on tie) when no cost curves are available yet.
		sorted := make([]subagentUsageRun, len(u.Runs))
		copy(sorted, u.Runs)
		sort.SliceStable(sorted, func(i, j int) bool {
			if sorted[i].Priced != sorted[j].Priced {
				return sorted[i].Priced
			}
			return sorted[i].Cost > sorted[j].Cost
		})
		limit := min(len(sorted), maxSubagentListedRuns)
		for i, run := range sorted[:limit] {
			r := subagentChartRoles[i%len(subagentChartRoles)]
			name := SanitizeTerminalText(run.Agent)
			if name == "" {
				name = "agent"
			}
			costText := placeholderDash
			costRole := roleDim
			if run.Priced {
				costText = fmtCost(run.Cost, dec)
				costRole = roleCost
			}
			rows = append(rows, sidebarSplitRow(paintColor(r, name), paintColor(costRole, costText), width))
		}
		if len(sorted) > limit {
			rows = append(rows, paintColor(roleDim, fmt.Sprintf("+%d more", len(sorted)-limit)))
		}
	} else if u.Pending > 0 {
		rows = append(rows, paintColor(roleDim, "Cost curves · awaiting usage"))
	}

	if u.Pending > 0 {
		label := fmt.Sprintf("Running (%d) · curves update on reply", u.Pending)
		if width < 30 {
			label = fmt.Sprintf("Pending (%d)", u.Pending)
		}
		rows = append(rows, truncateANSIWithEllipsis(paintColor(roleDim, label), width))
	}

	partial := anyPartialSeries || u.Unavailable > 0 || u.Limited || u.HistoryUnavailable > 0
	if partial {
		var parts []string
		if u.Unavailable > 0 {
			parts = append(parts, fmt.Sprintf("%d unavailable", u.Unavailable))
		}
		if u.HistoryUnavailable > 0 && u.Unavailable == 0 {
			parts = append(parts, fmt.Sprintf("%d history unavailable", u.HistoryUnavailable))
		}
		msg := "Partial · metadata unavailable"
		if len(parts) > 0 {
			msg = "Partial · " + strings.Join(parts, ", ")
		}
		rows = append(rows, truncateANSIWithEllipsis(paintColor(roleWarning, msg), width))
	}

	if len(rows) == 0 {
		return nil
	}
	rows = append(rows, truncateANSIWithEllipsis(paintColor(roleDim, "/atelier usage · expand graph"), width))

	return []sidebarGroup{{
		name:     "subagentCostChart",
		section:  sec,
		rows:     rows,
		dropRank: dropRankSubagents,
	}}
}

func activeToolNameRows(names []string, contentWidth int) []string {
	if len(names) == 0 {
		return nil
	}
	painted := make([]string, len(names))
	leftW, rightW := 0, 0
	for i, raw := range names {
		clean := SanitizeTerminalText(raw)
		p := paintColor(rolePrimary, clean)
		painted[i] = p
		w := visibleWidth(clean)
		if i%2 == 0 {
			if w > leftW {
				leftW = w
			}
		} else {
			if w > rightW {
				rightW = w
			}
		}
	}
	const gap = "  "
	if leftW+len(gap)+rightW > contentWidth {
		return painted
	}
	rows := make([]string, 0, (len(painted)+1)/2)
	for i := 0; i < len(painted); i += 2 {
		left := painted[i]
		if i+1 < len(painted) {
			rows = append(rows, padRightANSI(left, leftW)+gap+painted[i+1])
		} else {
			rows = append(rows, left)
		}
	}
	return rows
}

func buildToolsGroups(st atelierState, safeWidth, contentWidth int) []sidebarGroup {
	showNames := st.Config.ShowSidebarToolNames && safeWidth > compactSidebarMaxWidth
	var nameRows []string
	if showNames {
		nameRows = activeToolNameRows(st.ActiveToolNames, contentWidth)
	}
	avail := max(st.AvailableTools, len(st.ActiveToolNames))
	count := fmt.Sprintf("%d of %d", len(st.ActiveToolNames), avail)
	sec := &sidebarSection{id: "tools", title: "Tools"}
	if len(nameRows) > 0 {
		sec.summary = paintColor(roleMuted, count)
	}
	var statusRows []string
	if len(nameRows) == 0 {
		statusRows = []string{labeledRow("Enabled", count, contentWidth, rolePrimary, roleMuted)}
	}
	groups := []sidebarGroup{
		{name: "toolsStatus", section: sec, rows: statusRows, dropRank: dropRankToolsStatus},
	}
	for i, row := range nameRows {
		groups = append(groups, sidebarGroup{
			name:     fmt.Sprintf("activeToolNames:%d", i),
			section:  sec,
			rows:     []string{row},
			dropRank: dropRankToolName + float64(len(nameRows)-i)/100.0,
		})
	}
	return groups
}

func headingTitleText(sec *sidebarSection, style string) string {
	if style == "minimal" && sec.icon != "" {
		return sec.icon + " " + sec.title
	}
	return sec.title
}

func summaryFitsHeading(sec *sidebarSection, text string, width int, style string) bool {
	if text == "" {
		return true
	}
	titleW := visibleWidth(headingTitleText(sec, style))
	sumW := visibleWidth(text)
	if style == "framed" {
		return width-crownPrefixWidth-titleW-1-sumW-3 >= 1
	}
	return titleW+2+sumW <= width
}

func placeSummaries(groups []sidebarGroup, headingWidth, innerWidth int, style string) []sidebarGroup {
	moved := make(map[string]*sidebarSection)
	seen := make(map[string]bool)
	out := make([]sidebarGroup, len(groups))
	for i, g := range groups {
		if g.section == nil {
			out[i] = g
			continue
		}
		sec := g.section
		if !seen[sec.id] {
			seen[sec.id] = true
			if !summaryFitsHeading(sec, sec.summary, headingWidth, style) {
				origSummary := sec.summary
				repl := *sec
				repl.summary = ""
				repl.compactSummary = ""
				repl.summaryOptional = false
				if sec.compactSummary != "" && summaryFitsHeading(sec, sec.compactSummary, headingWidth, style) {
					repl.summary = sec.compactSummary
				}
				moved[sec.id] = &repl
				ng := g
				ng.section = &repl
				if repl.summary == "" && !sec.summaryOptional && origSummary != "" {
					ng.rows = append([]string{sidebarSplitRow("", origSummary, innerWidth)}, g.rows...)
				}
				out[i] = ng
				continue
			}
		}
		if repl, ok := moved[sec.id]; ok {
			ng := g
			ng.section = repl
			out[i] = ng
		} else {
			out[i] = g
		}
	}
	return out
}

func withConditionsMet(groups []sidebarGroup) []sidebarGroup {
	names := make(map[string]bool, len(groups))
	for _, g := range groups {
		names[g.name] = true
	}
	out := make([]sidebarGroup, 0, len(groups))
	for _, g := range groups {
		if len(g.summarizes) > 0 {
			anyDropped := false
			for _, dep := range g.summarizes {
				if !names[dep] {
					anyDropped = true
					break
				}
			}
			if !anyDropped {
				continue
			}
		}
		if len(g.requires) > 0 {
			allPresent := true
			for _, req := range g.requires {
				if !names[req] {
					allPresent = false
					break
				}
			}
			if !allPresent {
				continue
			}
		}
		out = append(out, g)
	}
	return out
}

func measureGroups(groups []sidebarGroup, style string) int {
	h := 0
	prevID := ""
	cRows := chromeRows(style)
	for _, g := range groups {
		h += len(g.rows)
		if g.section != nil {
			if g.section.id != prevID {
				h += cRows
				prevID = g.section.id
			}
		} else {
			prevID = ""
		}
	}
	return h
}

func composeGroups(groups []sidebarGroup, height int, style string) []sidebarGroup {
	var avail []sidebarGroup
	for _, g := range groups {
		if len(g.rows) > 0 {
			avail = append(avail, g)
		}
	}
	kept := make(map[string]bool, len(avail))
	for _, g := range avail {
		kept[g.name] = true
	}
	currentActive := func() []sidebarGroup {
		var list []sidebarGroup
		for _, g := range avail {
			if kept[g.name] {
				list = append(list, g)
			}
		}
		return withConditionsMet(list)
	}
	fits := func() bool {
		return measureGroups(currentActive(), style) <= height
	}

	var dropped []sidebarGroup
	for !fits() {
		var drop *sidebarGroup
		active := currentActive()
		for i := range active {
			g := &active[i]
			limit := dropRankRequired
			if drop != nil {
				limit = drop.dropRank
			}
			if g.dropRank < limit {
				drop = g
			}
		}
		if drop == nil {
			break
		}
		delete(kept, drop.name)
		dropped = append(dropped, *drop)
	}

	for i := len(dropped) - 1; i >= 0; i-- {
		g := dropped[i]
		kept[g.name] = true
		if !fits() {
			delete(kept, g.name)
		}
	}
	return currentActive()
}

func paintFrame(sec *sidebarSection, text string) string {
	if sec.lit != "" {
		return paintColor(sec.lit, text)
	}
	return paintColorTint(roleMuted, text, 0)
}

func renderFramedPanel(sec *sidebarSection, rows []string, width int, pulse bool) []string {
	safeW := max(4, width)
	innerW := safeW - 4
	titleRole := sec.lit
	if titleRole == "" {
		titleRole = sec.hue
	}
	if titleRole == "" {
		titleRole = rolePrimary
	}
	title := paintColorBold(titleRole, sec.title)
	tail := paintFrame(sec, "╮")
	if sec.summary != "" {
		tail = " " + sec.summary + paintFrame(sec, " ╮")
	}
	fill := max(0, safeW-crownPrefixWidth-visibleWidth(sec.title)-1-visibleWidth(tail))
	jewelRole := sec.lit
	if jewelRole == "" {
		jewelRole = sec.hue
	}
	if jewelRole == "" {
		jewelRole = roleMuted
	}
	breathing := sec.lit == roleWorking && pulse
	var jewel string
	if sec.icon != "" {
		if breathing {
			jewel = paintColorTint(jewelRole, sec.icon, 0.3)
		} else {
			jewel = paintColor(jewelRole, sec.icon)
		}
	} else {
		if breathing {
			jewel = paintColor(jewelRole, "✧")
		} else {
			jewel = paintColor(jewelRole, "✦")
		}
	}
	crown := paintFrame(sec, "╭─ ") + jewel + " " + title + " " + paintFrame(sec, strings.Repeat("─", fill)) + tail
	edge := paintFrame(sec, "│")
	out := make([]string, 0, len(rows)+3)
	out = append(out, truncateANSI(crown, safeW))
	for _, row := range rows {
		out = append(out, edge+" "+padRightANSI(row, innerW)+" "+edge)
	}
	out = append(out, paintFrame(sec, "╰"+strings.Repeat("─", safeW-2)+"╯"))
	out = append(out, "")
	return out
}

func renderMinimalPanel(sec *sidebarSection, rows []string, width int) []string {
	r := sec.lit
	if r == "" {
		r = sec.hue
	}
	if r == "" {
		r = rolePrimary
	}
	title := paintColorBold(r, sec.title)
	heading := title
	if sec.icon != "" {
		heading = paintColor(r, sec.icon) + " " + title
	}
	out := make([]string, 0, len(rows)+2)
	out = append(out, sidebarSplitRow(heading, sec.summary, width))
	out = append(out, rows...)
	out = append(out, "")
	return out
}

func renderSidebarGroups(groups []sidebarGroup, width int, now time.Time, style string) []string {
	var rendered []string
	pulse := (now.UnixMilli()/sidebarAnimIntervalMs)%2 == 1
	for i := 0; i < len(groups); {
		g := groups[i]
		if g.section == nil {
			rendered = append(rendered, g.rows...)
			i++
			continue
		}
		sec := g.section
		var rows []string
		for i < len(groups) && groups[i].section != nil && groups[i].section.id == sec.id {
			rows = append(rows, groups[i].rows...)
			i++
		}
		if style == "framed" {
			rendered = append(rendered, renderFramedPanel(sec, rows, width, pulse)...)
		} else {
			rendered = append(rendered, renderMinimalPanel(sec, rows, width)...)
		}
	}
	return rendered
}

func renderSidebarDock(rows []string, width, height int, resizing bool, anchor string) []string {
	contentW := max(0, width-2)
	edge := "  "
	if resizing {
		edge = paintColor(roleWarning, "│") + " "
	}
	stack := rows
	if anchor == "bottom" && len(stack) > 0 && stack[len(stack)-1] == "" {
		stack = stack[:len(stack)-1]
	}
	docked := stack
	if anchor == "bottom" && len(stack) < height {
		pad := make([]string, height-len(stack))
		docked = append(pad, stack...)
	}
	out := make([]string, height)
	for i := range height {
		line := ""
		if i < len(docked) {
			line = docked[i]
		}
		out[i] = truncateANSI(edge+padRightANSI(line, contentW), width)
	}
	return out
}

// renderSidebar renders the Atelier live activity sidebar at width x height.
func renderSidebar(width, height int, st atelierState, footer *fe.Footer, otherStatuses []string, resizing bool, now time.Time) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	cfg := st.Config
	style := cfg.sidebarStyleOrDefault()
	panelW := max(0, width-2)
	contentW := max(0, panelW-1)
	headingW := contentW
	if style == "framed" {
		contentW = max(0, panelW-4)
		headingW = panelW
	}
	g := plainSidebarGlyphs
	if cfg.NerdFont {
		g = nerdSidebarGlyphs
	}

	var ordered []sidebarGroup
	if resizing {
		ordered = append(ordered, sidebarGroup{
			name:     "resize",
			rows:     []string{paintColor(roleWarning, "RESIZE · drag divider"), ""},
			dropRank: dropRankRequired,
		})
	}

	panelLayout := cfg.SidebarPanelLayout
	if len(panelLayout) == 0 {
		panelLayout = defaultSidebarPanelLayout()
	}

	applyMeta := func(id string, groups []sidebarGroup) []sidebarGroup {
		hue := panelHue[id]
		icon := ""
		if cfg.NerdFont {
			icon = panelIcons[id]
		}
		for i := range groups {
			if groups[i].section != nil {
				groups[i].section.hue = hue
				groups[i].section.icon = icon
			}
		}
		return groups
	}

	availableVisible := false
	for _, entry := range panelLayout {
		if !entry.Visible {
			continue
		}
		switch entry.ID {
		case "session":
			availableVisible = true
			ordered = append(ordered, applyMeta("session", buildSessionGroups(st, footer, contentW, g, now))...)
		case "agent":
			availableVisible = true
			ordered = append(ordered, applyMeta("agent", buildAgentGroups(footer, contentW))...)
		case "activity":
			availableVisible = true
			ordered = append(ordered, applyMeta("activity", buildActivityGroups(st, contentW, now, g, cfg.ReserveSidebarToolRows))...)
		case "alerts":
			availableVisible = true
			ordered = append(ordered, applyMeta("alerts", buildAlertGroups(otherStatuses, contentW, g))...)
		case "todos":
			availableVisible = true
			ordered = append(ordered, applyMeta("todos", buildTodoGroups(st, contentW, g))...)
		case "context":
			availableVisible = true
			ordered = append(ordered, applyMeta("context", buildContextGroups(st, footer, contentW, style))...)
		case "prefill":
			availableVisible = true
			ordered = append(ordered, applyMeta("prefill", buildPrefillGroups(st, contentW, style))...)
		case "workspace":
			availableVisible = true
			ordered = append(ordered, applyMeta("workspace", buildWorkspaceGroups(st.WorkspacePulse, contentW))...)
		case "usage":
			availableVisible = true
			ordered = append(ordered, applyMeta("usage", buildUsageGroups(st, footer, contentW))...)
		case "subagents":
			availableVisible = true
			ordered = append(ordered, applyMeta("subagents", buildSubagentGroups(st, contentW))...)
		case "tools":
			availableVisible = true
			ordered = append(ordered, applyMeta("tools", buildToolsGroups(st, width, contentW))...)
		}
	}

	if !availableVisible {
		sec := &sidebarSection{id: "__empty__", title: "Sidebar"}
		if cfg.NerdFont {
			sec.icon = emptySidebarIcon
		}
		ordered = append(ordered, sidebarGroup{
			name:     "empty",
			section:  sec,
			rows:     []string{"No available panels", "Open /atelier Settings"},
			dropRank: dropRankRequired,
		})
	}

	anchor := cfg.SidebarAnchor
	stackHeight := height
	if anchor == "bottom" {
		stackHeight = height + 1
	}
	placed := placeSummaries(ordered, headingW, contentW, style)
	composed := composeGroups(placed, stackHeight, style)
	rendered := renderSidebarGroups(composed, headingW, now, style)
	return renderSidebarDock(rendered, width, height, resizing, anchor)
}

// ---------------------------------------------------------------------------
// Formatting Helpers (referenced by proof/portmap.json)
// ---------------------------------------------------------------------------

// fmtTokens formats compact token counts matching src/metrics.ts:83-90 (with B for billions).
func fmtTokens(n int) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n < 1_000:
		return fmt.Sprintf("%d", n)
	case n < 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000.0)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", int(math.Round(float64(n)/1_000.0)))
	case n < 10_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000.0)
	case n < 1_000_000_000:
		return fmt.Sprintf("%dM", int(math.Round(float64(n)/1_000_000.0)))
	default:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000.0)
	}
}

// fmtUsageTokens keeps one decimal place (and reaches billions) for the Usage panel.
func fmtUsageTokens(n int) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n < 1_000:
		return fmt.Sprintf("%d", n)
	case n < 1_000_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000.0)
	case n < 1_000_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000.0)
	default:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000.0)
	}
}

// fmtTTFT formats time-to-first-token in milliseconds or seconds, or em-dash when unavailable.
func fmtTTFT(ms float64) string {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 {
		return placeholderDash
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", int(math.Round(ms)))
	}
	return fmt.Sprintf("%.1fs", ms/1000.0)
}
