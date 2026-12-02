package piatelier

import (
	"fmt"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

// workspaceTab identifies one of the 4 tabs in Pi Atelier's Settings Workspace
// (matching upstream src/settings-workspace.ts: general, rail, sidebar, recap).
type workspaceTab int

const (
	tabGeneral workspaceTab = iota
	tabRail
	tabSidebar
	tabRecap
	tabCount
)

var workspaceTabLabels = [tabCount]string{
	"General",
	"Status rail",
	"Sidebar",
	"Session recap",
}

func tabFromPage(page string) workspaceTab {
	switch strings.ToLower(strings.TrimSpace(page)) {
	case "rail":
		return tabRail
	case "sidebar":
		return tabSidebar
	case "recap":
		return tabRecap
	default:
		return tabGeneral
	}
}

type workspaceItem struct {
	id     string
	label  string
	value  string
	detail string
}
type SettingsWorkspaceOverlay struct {
	rt         *Runtime
	onChange   func()
	tab        workspaceTab
	row        int
	statusLine string
	invalidate func()
}

// NewSettingsWorkspaceOverlay creates a multi-tab Settings Workspace overlay positioned on initialPage.
func NewSettingsWorkspaceOverlay(rt *Runtime, onChange func(), initialPage string) *SettingsWorkspaceOverlay {
	return &SettingsWorkspaceOverlay{
		rt:       rt,
		onChange: onChange,
		tab:      tabFromPage(initialPage),
	}
}

func (w *SettingsWorkspaceOverlay) SetInvalidate(fn func()) {
	w.invalidate = fn
}

func (w *SettingsWorkspaceOverlay) items() []workspaceItem {
	w.rt.mu.Lock()
	cfg := w.rt.config
	vis := w.rt.sidebarVisible
	mode := w.rt.sidebarMode
	w.rt.mu.Unlock()

	switch w.tab {
	case tabRail:
		return []workspaceItem{
			{id: "preset", label: "Preset", value: string(cfg.Preset), detail: "Cycle status rail layout preset: editorial -> minimal -> classic"},
			{id: "density", label: "Density", value: string(cfg.Density), detail: "Toggle spacing between comfortable and compact"},
			{id: "seg-perf", label: "Response speed", value: onOff(cfg.SegmentVisible(SegmentPerformance)), detail: "Show TTFT and TPS speed metrics on the status rail"},
			{id: "seg-metrics", label: "Usage metrics", value: onOff(cfg.SegmentVisible(SegmentMetrics)), detail: "Show input/output tokens, cache hit %, and cost"},
			{id: "seg-context", label: "Context meter", value: onOff(cfg.SegmentVisible(SegmentContext)), detail: "Show context window utilization percentage"},
			{id: "seg-git", label: "Git branch", value: onOff(cfg.SegmentVisible(SegmentGit)), detail: "Show active git branch and dirty indicator"},
			{id: "seg-brand", label: "Brand mark", value: onOff(cfg.SegmentVisible(SegmentBrand)), detail: "Show ATELIER label on the left of the status rail"},
		}
	case tabSidebar:
		return []workspaceItem{
			{id: "sb-visible", label: "Sidebar", value: sidebarStatusText(vis, mode), detail: "Toggle live activity sidebar visibility"},
			{id: "sb-mode", label: "Sidebar mode", value: string(mode), detail: "Switch between manual and auto-collapse hysteresis mode"},
			{id: "sb-style", label: "Style", value: string(cfg.SidebarStyle), detail: "Switch between minimal borderless and framed rounded cards"},
			{id: "sb-anchor", label: "Anchor", value: string(cfg.SidebarAnchor), detail: "Pin sidebar panels to the top or bottom of the terminal"},
			{id: "sb-width", label: "Width", value: fmt.Sprintf("%d cols", cfg.SidebarWidth), detail: "Cycle sidebar width (36 / 44 / 52 / 60 columns)"},
			{id: "sb-reserve", label: "Reserve tool rows", value: onOff(cfg.ReserveSidebarToolRows), detail: "Keep 3 stable tool rows in Activity so lower panels never jump"},
			{id: "sb-startup", label: "Show at startup", value: onOff(cfg.ShowSidebarOnStartup), detail: "Open the sidebar automatically when a session starts"},
			{id: "sb-tools", label: "Show tool names", value: onOff(cfg.ShowSidebarToolNames), detail: "List active tool names in the Tools panel"},
		}
	case tabRecap:
		return []workspaceItem{
			{id: "recap-panel", label: "Session panel", value: onOff(cfg.PanelVisible("session")), detail: "Show the Session goal & status panel in the sidebar"},
			{id: "recap-enabled", label: "Session recap", value: onOff(cfg.SessionRecap), detail: "Automatically summarize session goal and status after runs"},
		}
	default: // tabGeneral
		return []workspaceItem{
			{id: "gen-footer", label: "Atelier footer", value: onOff(cfg.ShowFooter), detail: "Show Atelier's single-line status rail at the bottom"},
			{id: "gen-nerd", label: "Nerd Font icons", value: onOff(cfg.NerdFont), detail: "Use Nerd Font glyphs in status rail and sidebar headers"},
			{id: "gen-notify", label: "Notifications", value: onOff(cfg.CompletionNotifications), detail: "Notify on turn completion when running in the background"},
			{id: "gen-sidebar", label: "Sidebar now", value: sidebarStatusText(vis, mode), detail: "Quick toggle for the live right-hand Activity sidebar"},
			{id: "gen-preset", label: "Rail preset", value: string(cfg.Preset), detail: "Quick cycle: editorial / minimal / classic"},
		}
	}
}

func (w *SettingsWorkspaceOverlay) Render(width int) []string {
	if width < 48 {
		width = 48
	}
	if width > 84 {
		width = 84
	}
	innerW := width - 2
	border := func(s string) string { return "\x1b[1;38;2;196;167;231m" + s + "\x1b[0m" }
	accent := func(s string) string { return "\x1b[1;38;2;120;174;255m" + s + "\x1b[0m" }
	muted := func(s string) string { return "\x1b[38;2;154;163;176m" + s + "\x1b[0m" }
	dim := func(s string) string { return "\x1b[38;2;114;122;134m" + s + "\x1b[0m" }
	primary := func(s string) string { return "\x1b[38;2;226;232;240m" + s + "\x1b[0m" }

	fit := func(s string, target int) string {
		vis := plainLen(s)
		if vis >= target {
			return s
		}
		return s + strings.Repeat(" ", target-vis)
	}

	var out []string
	title := " ✦ Pi Atelier — Settings Workspace "
	titleRem := innerW - len([]rune(title))
	if titleRem < 2 {
		titleRem = 2
	}
	out = append(out, border("┏━━")+accent(title)+border(strings.Repeat("━", titleRem-2)+"┓"))

	// Tab bar
	var tabs []string
	for t := workspaceTab(0); t < tabCount; t++ {
		lbl := fmt.Sprintf(" %d:%s ", int(t)+1, workspaceTabLabels[t])
		if t == w.tab {
			tabs = append(tabs, "\x1b[1;38;2;18;22;26;48;2;120;174;255m"+lbl+"\x1b[0m")
		} else {
			tabs = append(tabs, muted(lbl))
		}
	}
	tabLine := " " + strings.Join(tabs, " ")
	out = append(out, border("┃")+fit(tabLine, innerW)+border("┃"))
	out = append(out, border("┠"+strings.Repeat("─", innerW)+"┨"))

	items := w.items()
	if w.row < 0 {
		w.row = 0
	}
	if w.row >= len(items) && len(items) > 0 {
		w.row = len(items) - 1
	}

	var activeDetail string
	for i, it := range items {
		isSel := i == w.row
		if isSel {
			activeDetail = it.detail
		}
		nameCol := fmt.Sprintf("%-22s", it.label)
		valCol := it.value
		var rowStr string
		if isSel {
			rowStr = " " + accent("▸ ") + "\x1b[1;38;2;240;244;248m" + nameCol + "\x1b[0m  " + "\x1b[1;38;2;116;224;208m" + valCol + "\x1b[0m"
		} else {
			rowStr = "   " + primary(nameCol) + "  " + muted(valCol)
		}
		out = append(out, border("┃")+fit(rowStr, innerW)+border("┃"))
	}

	// Pad to a stable minimum height so switching tabs doesn't jump vertically.
	for i := len(items); i < 8; i++ {
		out = append(out, border("┃")+strings.Repeat(" ", innerW)+border("┃"))
	}

	out = append(out, border("┠"+strings.Repeat("─", innerW)+"┨"))
	if w.statusLine != "" {
		out = append(out, border("┃")+fit(" \x1b[38;2;74;222;128m✓ "+w.statusLine+"\x1b[0m", innerW)+border("┃"))
	} else {
		out = append(out, border("┃")+fit(" "+muted(activeDetail), innerW)+border("┃"))
	}
	help := " ↑/↓ navigate · Enter/Space toggle · Tab/1-4 switch page · Esc close"
	out = append(out, border("┃")+fit(dim(help), innerW)+border("┃"))
	out = append(out, border("┗"+strings.Repeat("━", innerW)+"┛"))
	return out
}

func (w *SettingsWorkspaceOverlay) HandleInput(data string) (sdk.RemoteComponentResult, error) {
	items := w.items()
	switch data {
	case "\x1b", "q", "Q", "\x1b[27u": // Esc, q, Kitty Esc
		return sdk.RemoteComponentResult{Done: true, Value: "closed"}, nil
	case "\t", "\x1b[9u": // Tab -> next page
		w.tab = (w.tab + 1) % tabCount
		w.row = 0
		w.statusLine = ""
		return sdk.RemoteComponentResult{}, nil
	case "\x1b[Z": // Shift+Tab -> prev page
		w.tab = (w.tab + tabCount - 1) % tabCount
		w.row = 0
		w.statusLine = ""
		return sdk.RemoteComponentResult{}, nil
	case "1":
		w.tab, w.row, w.statusLine = tabGeneral, 0, ""
		return sdk.RemoteComponentResult{}, nil
	case "2":
		w.tab, w.row, w.statusLine = tabRail, 0, ""
		return sdk.RemoteComponentResult{}, nil
	case "3":
		w.tab, w.row, w.statusLine = tabSidebar, 0, ""
		return sdk.RemoteComponentResult{}, nil
	case "4":
		w.tab, w.row, w.statusLine = tabRecap, 0, ""
		return sdk.RemoteComponentResult{}, nil
	case "\x1b[A", "\x1b[1;1A", "k": // Up
		if len(items) > 0 {
			w.row = (w.row - 1 + len(items)) % len(items)
			w.statusLine = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case "\x1b[B", "\x1b[1;1B", "j": // Down
		if len(items) > 0 {
			w.row = (w.row + 1) % len(items)
			w.statusLine = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case "\r", "\n", " ", "\x1b[13u", "\x1b[C", "\x1b[D": // Enter, Space, Left/Right toggle
		if w.row >= 0 && w.row < len(items) {
			w.applyAction(items[w.row].id)
		}
		return sdk.RemoteComponentResult{}, nil
	}
	return sdk.RemoteComponentResult{}, nil
}

func (w *SettingsWorkspaceOverlay) applyAction(id string) {
	w.rt.mu.Lock()
	persist := true
	switch id {
	case "gen-footer":
		w.rt.config.ShowFooter = !w.rt.config.ShowFooter
		w.statusLine = "Atelier footer: " + onOff(w.rt.config.ShowFooter)
	case "gen-nerd":
		w.rt.config.NerdFont = !w.rt.config.NerdFont
		w.statusLine = "Nerd Font icons: " + onOff(w.rt.config.NerdFont)
	case "gen-notify":
		w.rt.config.CompletionNotifications = !w.rt.config.CompletionNotifications
		w.statusLine = "Completion notifications: " + onOff(w.rt.config.CompletionNotifications)
	case "gen-sidebar", "sb-visible":
		w.rt.sidebarVisible = !w.rt.sidebarVisible
		persist = false
		w.statusLine = "Sidebar: " + sidebarStatusText(w.rt.sidebarVisible, w.rt.sidebarMode)
	case "gen-preset", "preset":
		next := PresetMinimal
		if w.rt.config.Preset == PresetMinimal {
			next = PresetClassic
		} else if w.rt.config.Preset == PresetClassic {
			next = PresetEditorial
		}
		w.rt.config.ApplyPreset(next)
		w.statusLine = "Preset: " + string(next)
	case "density":
		if w.rt.config.Density == DensityComfortable {
			w.rt.config.Density = DensityCompact
		} else {
			w.rt.config.Density = DensityComfortable
		}
		w.statusLine = "Density: " + string(w.rt.config.Density)
	case "seg-perf":
		w.toggleSegmentLocked(SegmentPerformance, "Response speed")
	case "seg-metrics":
		w.toggleSegmentLocked(SegmentMetrics, "Usage metrics")
	case "seg-context":
		w.toggleSegmentLocked(SegmentContext, "Context meter")
	case "seg-git":
		w.toggleSegmentLocked(SegmentGit, "Git branch")
	case "seg-brand":
		w.toggleSegmentLocked(SegmentBrand, "Brand mark")
	case "sb-mode":
		if w.rt.sidebarMode == SidebarModeManual {
			w.rt.sidebarMode = SidebarModeAuto
		} else {
			w.rt.sidebarMode = SidebarModeManual
		}
		persist = false
		w.statusLine = "Sidebar mode: " + string(w.rt.sidebarMode)
	case "sb-style":
		if w.rt.config.SidebarStyle == SidebarStyleFramed {
			w.rt.config.SidebarStyle = SidebarStyleMinimal
		} else {
			w.rt.config.SidebarStyle = SidebarStyleFramed
		}
		w.statusLine = "Sidebar style: " + string(w.rt.config.SidebarStyle)
	case "sb-anchor":
		if w.rt.config.SidebarAnchor == SidebarAnchorTop {
			w.rt.config.SidebarAnchor = SidebarAnchorBottom
		} else {
			w.rt.config.SidebarAnchor = SidebarAnchorTop
		}
		w.statusLine = "Sidebar anchor: " + string(w.rt.config.SidebarAnchor)
	case "sb-width":
		widths := []int{36, 44, 52, 60}
		next := widths[0]
		for i, cw := range widths {
			if w.rt.config.SidebarWidth <= cw {
				next = widths[(i+1)%len(widths)]
				break
			}
		}
		w.rt.config.SidebarWidth = next
		w.statusLine = fmt.Sprintf("Sidebar width: %d cols", next)
	case "sb-reserve":
		w.rt.config.ReserveSidebarToolRows = !w.rt.config.ReserveSidebarToolRows
		w.statusLine = "Reserve tool rows: " + onOff(w.rt.config.ReserveSidebarToolRows)
	case "sb-startup":
		w.rt.config.ShowSidebarOnStartup = !w.rt.config.ShowSidebarOnStartup
		w.statusLine = "Show at startup: " + onOff(w.rt.config.ShowSidebarOnStartup)
	case "sb-tools":
		w.rt.config.ShowSidebarToolNames = !w.rt.config.ShowSidebarToolNames
		w.statusLine = "Show tool names: " + onOff(w.rt.config.ShowSidebarToolNames)
	case "recap-panel":
		next := !w.rt.config.PanelVisible("session")
		w.rt.config.SetPanelVisible("session", next)
		w.statusLine = "Session panel: " + onOff(next)
	case "recap-enabled":
		w.rt.config.SessionRecap = !w.rt.config.SessionRecap
		w.statusLine = "Session recap: " + onOff(w.rt.config.SessionRecap)
	}
	cfg := w.rt.config
	path := w.rt.userConfigPath
	w.rt.mu.Unlock()

	if persist && path != "" {
		_ = SaveConfig(path, cfg)
	}
	if w.onChange != nil {
		w.onChange()
	}
	if w.invalidate != nil {
		w.invalidate()
	}
}

func (w *SettingsWorkspaceOverlay) toggleSegmentLocked(seg SegmentID, label string) {
	for i := range w.rt.config.SegmentLayout {
		if w.rt.config.SegmentLayout[i].ID == seg {
			w.rt.config.SegmentLayout[i].Visible = !w.rt.config.SegmentLayout[i].Visible
			w.statusLine = label + ": " + onOff(w.rt.config.SegmentLayout[i].Visible)
			return
		}
	}
}

func plainLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
				i++
			}
			if i < len(s) {
				i++
			}
			continue
		}
		_, sz := decodeRuneLen(s[i:])
		i += sz
		n++
	}
	return n
}

func decodeRuneLen(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 1
}
