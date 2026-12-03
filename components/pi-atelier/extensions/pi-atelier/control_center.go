package piatelier

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

// controlCenterAction is returned by ControlCenterOverlay when the user
// selects an action that opens another overlay (such as Settings Workspace)
// or closes the Control Center.
type controlCenterAction struct {
	Kind string // "close", "settings"
	Page string // for Kind == "settings": "general", "rail", "sidebar", "recap"
}

type controlCenterView int

const (
	ccViewMain controlCenterView = iota
	ccViewTools
)

type controlCenterRow struct {
	id       string
	section  string // optional section header drawn above this row
	label    string
	value    string
	detail   string
	disabled bool
}

// ControlCenterOverlay implements upstream src/menu.ts's Atelier Control Center
// (Settings quick entries, Controls for Sidebar & Active Tools, and Status & Usage
// summary), including an inline searchable per-tool toggle sub-view.
type ControlCenterOverlay struct {
	rt         *Runtime
	ctx        sdk.Context
	view       controlCenterView
	row        int
	statusLine string
	invalidate func()

	// Tools sub-view state
	allTools   []string
	activeSet  map[string]bool
	toolQuery  string
	toolRow    int
	toolScroll int
	toolStatus string
}

// NewControlCenterOverlay creates an interactive Control Center overlay.
func NewControlCenterOverlay(rt *Runtime, ctx sdk.Context) *ControlCenterOverlay {
	return &ControlCenterOverlay{
		rt:        rt,
		ctx:       ctx,
		view:      ccViewMain,
		activeSet: make(map[string]bool),
	}
}

func (c *ControlCenterOverlay) SetInvalidate(fn func()) {
	c.invalidate = fn
}

func (c *ControlCenterOverlay) mainRows() []controlCenterRow {
	snap := c.rt.Snapshot()
	vis := "Hidden"
	if snap.SidebarVisible {
		vis = "Shown"
	}
	modeLabel := "Manual"
	if snap.SidebarMode == SidebarModeAuto {
		modeLabel = "Auto"
	}
	activeCount := len(snap.ActiveToolNames)
	toolSummary := fmt.Sprintf("%d active", activeCount)
	if snap.AvailableTools > 0 {
		toolSummary = fmt.Sprintf("%d / %d active", activeCount, snap.AvailableTools)
	}

	return []controlCenterRow{
		{
			id:      "settings-general",
			section: "SETTINGS",
			label:   "General",
			value:   fmt.Sprintf("preset:%s", snap.Config.Preset),
			detail:  "Footer, Nerd Font icons, completion notifications, and quick toggles",
		},
		{
			id:     "settings-rail",
			label:  "Status rail",
			value:  string(snap.Config.Density),
			detail: "Preset, density, segments, and response speed (TTFT/TPS)",
		},
		{
			id:     "settings-sidebar",
			label:  "Sidebar",
			value:  fmt.Sprintf("%s · %dc", snap.Config.SidebarStyle, snap.Config.SidebarWidth),
			detail: "Style, anchor, width, panels, and startup visibility",
		},
		{
			id:     "settings-recap",
			label:  "Session recap",
			value:  onOff(snap.Config.SessionRecap),
			detail: "Automatic session goal and status summary",
		},
		{
			id:      "ctrl-sidebar",
			section: "CONTROLS",
			label:   "Sidebar",
			value:   fmt.Sprintf("%s (%s)", vis, modeLabel),
			detail:  "Enter toggles visibility · m or ←/→ cycles Auto / Manual",
		},
		{
			id:     "ctrl-tools",
			label:  "Active tools",
			value:  toolSummary,
			detail: "Search and enable/disable tools for this session",
		},
	}
}

func (c *ControlCenterOverlay) loadTools() {
	var names []string
	if all, err := c.ctx.GetAllTools(); err == nil && len(all) > 0 {
		seen := make(map[string]bool, len(all))
		for _, t := range all {
			if t.Name != "" && !seen[t.Name] {
				seen[t.Name] = true
				names = append(names, t.Name)
			}
		}
	}
	active, err := c.ctx.GetActiveTools()
	if err != nil {
		active = c.rt.Snapshot().ActiveToolNames
	}
	c.activeSet = make(map[string]bool, len(active))
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		seen[n] = true
	}
	for _, a := range active {
		c.activeSet[a] = true
		if !seen[a] {
			seen[a] = true
			names = append(names, a)
		}
	}
	slices.Sort(names)
	c.allTools = names
	c.toolQuery = ""
	c.toolRow = 0
	c.toolScroll = 0
	c.toolStatus = ""
}

func (c *ControlCenterOverlay) filteredTools() []string {
	q := strings.ToLower(strings.TrimSpace(c.toolQuery))
	if q == "" {
		return c.allTools
	}
	var out []string
	for _, name := range c.allTools {
		if strings.Contains(strings.ToLower(name), q) {
			out = append(out, name)
		}
	}
	return out
}

func (c *ControlCenterOverlay) Render(width int) []string {
	if width < 48 {
		width = 48
	}
	if width > 84 {
		width = 84
	}
	if c.view == ccViewTools {
		return c.renderToolsView(width)
	}
	return c.renderMainView(width)
}

func (c *ControlCenterOverlay) renderMainView(width int) []string {
	innerW := width - 2
	border := func(s string) string { return "\x1b[1;38;2;196;167;231m" + s + "\x1b[0m" }
	accent := func(s string) string { return "\x1b[1;38;2;120;174;255m" + s + "\x1b[0m" }
	muted := func(s string) string { return "\x1b[38;2;154;163;176m" + s + "\x1b[0m" }
	dim := func(s string) string { return "\x1b[38;2;114;122;134m" + s + "\x1b[0m" }
	primary := func(s string) string { return "\x1b[38;2;226;232;240m" + s + "\x1b[0m" }
	secStyle := func(s string) string { return "\x1b[1;38;2;196;167;231m" + s + "\x1b[0m" }

	fit := func(s string, target int) string {
		return fitVis(s, target)
	}

	var out []string
	title := " ◆ Atelier Control Center "
	titleRem := innerW - len([]rune(title))
	if titleRem < 2 {
		titleRem = 2
	}
	out = append(out, border("┏━━")+accent(title)+border(strings.Repeat("━", titleRem-2)+"┓"))

	rows := c.mainRows()
	if c.row < 0 {
		c.row = 0
	}
	if c.row >= len(rows) && len(rows) > 0 {
		c.row = len(rows) - 1
	}

	var activeDetail string
	for i, r := range rows {
		if r.section != "" {
			if i > 0 {
				out = append(out, border("┃")+strings.Repeat(" ", innerW)+border("┃"))
			}
			out = append(out, border("┃")+fit(" "+secStyle(r.section), innerW)+border("┃"))
		}
		isSel := i == c.row
		if isSel {
			activeDetail = r.detail
		}
		nameCol := fmt.Sprintf("%-20s", r.label)
		var line string
		if isSel {
			line = " " + accent("▸ ") + "\x1b[1;38;2;240;244;248m" + nameCol + "\x1b[0m  " + "\x1b[1;38;2;116;224;208m" + r.value + "\x1b[0m"
		} else {
			line = "   " + primary(nameCol) + "  " + muted(r.value)
		}
		out = append(out, border("┃")+fit(line, innerW)+border("┃"))
	}

	// Status & Usage summary section
	snap := c.rt.Snapshot()
	out = append(out, border("┠"+strings.Repeat("─", innerW)+"┨"))
	out = append(out, border("┃")+fit(" "+secStyle("STATUS & USAGE"), innerW)+border("┃"))

	turnInfo := fmt.Sprintf("Turn: %d · Tools: %d done", snap.RunActivity.TurnNumber, snap.RunActivity.CompletedCount)
	if snap.RunActivity.FailedCount > 0 {
		turnInfo += fmt.Sprintf(", %d failed", snap.RunActivity.FailedCount)
	}
	out = append(out, border("┃")+fit("   "+primary(turnInfo), innerW)+border("┃"))

	pulseText := formatPulseSummary(snap.WorkspacePulse)
	out = append(out, border("┃")+fit("   "+muted(pulseText), innerW)+border("┃"))

	out = append(out, border("┠"+strings.Repeat("─", innerW)+"┨"))
	if c.statusLine != "" {
		out = append(out, border("┃")+fit(" \x1b[38;2;74;222;128m✓ "+c.statusLine+"\x1b[0m", innerW)+border("┃"))
	} else {
		out = append(out, border("┃")+fit(" "+muted(TruncateRunes(activeDetail, innerW-2)), innerW)+border("┃"))
	}
	help := " ↑/↓ navigate · Enter open/toggle · m/←/→ sidebar mode · Esc close"
	out = append(out, border("┃")+fit(dim(TruncateRunes(help, innerW-1)), innerW)+border("┃"))
	out = append(out, border("┗"+strings.Repeat("━", innerW)+"┛"))
	return out
}

func (c *ControlCenterOverlay) renderToolsView(width int) []string {
	innerW := width - 2
	border := func(s string) string { return "\x1b[1;38;2;196;167;231m" + s + "\x1b[0m" }
	accent := func(s string) string { return "\x1b[1;38;2;120;174;255m" + s + "\x1b[0m" }
	muted := func(s string) string { return "\x1b[38;2;154;163;176m" + s + "\x1b[0m" }
	dim := func(s string) string { return "\x1b[38;2;114;122;134m" + s + "\x1b[0m" }
	primary := func(s string) string { return "\x1b[38;2;226;232;240m" + s + "\x1b[0m" }

	fit := func(s string, target int) string {
		return fitVis(s, target)
	}

	var out []string
	title := " ◆ Active Tools "
	titleRem := innerW - len([]rune(title))
	if titleRem < 2 {
		titleRem = 2
	}
	out = append(out, border("┏━━")+accent(title)+border(strings.Repeat("━", titleRem-2)+"┓"))

	searchLabel := " Search: "
	if c.toolQuery == "" {
		out = append(out, border("┃")+fit(muted(searchLabel)+dim("type to filter..."), innerW)+border("┃"))
	} else {
		out = append(out, border("┃")+fit(muted(searchLabel)+primary(c.toolQuery)+accent("▏"), innerW)+border("┃"))
	}
	out = append(out, border("┠"+strings.Repeat("─", innerW)+"┨"))

	filtered := c.filteredTools()
	if c.toolRow < 0 {
		c.toolRow = 0
	}
	if c.toolRow >= len(filtered) && len(filtered) > 0 {
		c.toolRow = len(filtered) - 1
	}

	const maxVisible = 12
	if c.toolRow < c.toolScroll {
		c.toolScroll = c.toolRow
	}
	if c.toolRow >= c.toolScroll+maxVisible {
		c.toolScroll = c.toolRow - maxVisible + 1
	}
	if c.toolScroll < 0 {
		c.toolScroll = 0
	}

	if len(filtered) == 0 {
		out = append(out, border("┃")+fit("   "+muted("No matching tools"), innerW)+border("┃"))
		for i := 1; i < 6; i++ {
			out = append(out, border("┃")+strings.Repeat(" ", innerW)+border("┃"))
		}
	} else {
		end := c.toolScroll + maxVisible
		if end > len(filtered) {
			end = len(filtered)
		}
		for i := c.toolScroll; i < end; i++ {
			name := filtered[i]
			isSel := i == c.toolRow
			stateStr := "disabled"
			stateColor := muted(stateStr)
			if c.activeSet[name] {
				stateStr = "enabled"
				stateColor = "\x1b[1;38;2;74;222;128m" + stateStr + "\x1b[0m"
			}
			nameCol := fmt.Sprintf("%-28s", TruncateRunes(name, 28))
			var line string
			if isSel {
				line = " " + accent("▸ ") + "\x1b[1;38;2;240;244;248m" + nameCol + "\x1b[0m  " + stateColor
			} else {
				line = "   " + primary(nameCol) + "  " + stateColor
			}
			out = append(out, border("┃")+fit(line, innerW)+border("┃"))
		}
		for i := end - c.toolScroll; i < 6; i++ {
			out = append(out, border("┃")+strings.Repeat(" ", innerW)+border("┃"))
		}
	}

	out = append(out, border("┠"+strings.Repeat("─", innerW)+"┨"))
	if c.toolStatus != "" {
		out = append(out, border("┃")+fit(" "+c.toolStatus, innerW)+border("┃"))
	} else {
		countLine := fmt.Sprintf("%d of %d tools enabled", len(c.activeSet), len(c.allTools))
		out = append(out, border("┃")+fit(" "+muted(countLine), innerW)+border("┃"))
	}
	help := " ↑/↓ navigate · Enter/Space toggle · Type to search · Esc back"
	out = append(out, border("┃")+fit(dim(TruncateRunes(help, innerW-1)), innerW)+border("┃"))
	out = append(out, border("┗"+strings.Repeat("━", innerW)+"┛"))
	return out
}

func (c *ControlCenterOverlay) HandleInput(data string) (sdk.RemoteComponentResult, error) {
	if c.view == ccViewTools {
		return c.handleToolsInput(data)
	}
	return c.handleMainInput(data)
}

func (c *ControlCenterOverlay) handleMainInput(data string) (sdk.RemoteComponentResult, error) {
	rows := c.mainRows()
	switch data {
	case "\x1b", "q", "Q", "\x1b[27u":
		return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "close"}}, nil
	case "\x1b[A", "\x1b[1;1A", "k":
		if len(rows) > 0 {
			c.row = (c.row - 1 + len(rows)) % len(rows)
			c.statusLine = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case "\x1b[B", "\x1b[1;1B", "j":
		if len(rows) > 0 {
			c.row = (c.row + 1) % len(rows)
			c.statusLine = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case "m", "M", "\x1b[C", "\x1b[D":
		if c.row >= 0 && c.row < len(rows) && rows[c.row].id == "ctrl-sidebar" {
			c.rt.mu.Lock()
			if c.rt.sidebarMode == SidebarModeManual {
				c.rt.sidebarMode = SidebarModeAuto
			} else {
				c.rt.sidebarMode = SidebarModeManual
			}
			vis := c.rt.sidebarVisible
			mode := c.rt.sidebarMode
			c.rt.mu.Unlock()
			c.rt.publish(c.ctx)
			c.statusLine = "Sidebar: " + sidebarStatusText(vis, mode)
		}
		return sdk.RemoteComponentResult{}, nil
	case "\r", "\n", " ", "\x1b[13u":
		if c.row < 0 || c.row >= len(rows) {
			return sdk.RemoteComponentResult{}, nil
		}
		switch rows[c.row].id {
		case "settings-general":
			return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "settings", Page: "general"}}, nil
		case "settings-rail":
			return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "settings", Page: "rail"}}, nil
		case "settings-sidebar":
			return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "settings", Page: "sidebar"}}, nil
		case "settings-recap":
			return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "settings", Page: "recap"}}, nil
		case "ctrl-sidebar":
			c.rt.toggleSidebar(c.ctx)
			snap := c.rt.Snapshot()
			c.statusLine = "Sidebar: " + sidebarStatusText(snap.SidebarVisible, snap.SidebarMode)
			return sdk.RemoteComponentResult{}, nil
		case "ctrl-tools":
			c.loadTools()
			c.view = ccViewTools
			return sdk.RemoteComponentResult{}, nil
		}
	}
	return sdk.RemoteComponentResult{}, nil
}

func (c *ControlCenterOverlay) handleToolsInput(data string) (sdk.RemoteComponentResult, error) {
	filtered := c.filteredTools()
	switch data {
	case "\x1b", "\x1b[27u":
		if c.toolQuery != "" {
			c.toolQuery = ""
			c.toolRow = 0
			c.toolScroll = 0
			return sdk.RemoteComponentResult{}, nil
		}
		c.view = ccViewMain
		c.toolStatus = ""
		return sdk.RemoteComponentResult{}, nil
	case "\x1b[A", "\x1b[1;1A":
		if len(filtered) > 0 {
			c.toolRow = (c.toolRow - 1 + len(filtered)) % len(filtered)
			c.toolStatus = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case "\x1b[B", "\x1b[1;1B":
		if len(filtered) > 0 {
			c.toolRow = (c.toolRow + 1) % len(filtered)
			c.toolStatus = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case "\x7f", "\b": // Backspace
		if len(c.toolQuery) > 0 {
			runes := []rune(c.toolQuery)
			c.toolQuery = string(runes[:len(runes)-1])
			c.toolRow = 0
			c.toolScroll = 0
		}
		return sdk.RemoteComponentResult{}, nil
	case "\r", "\n", " ", "\x1b[13u":
		if c.toolRow >= 0 && c.toolRow < len(filtered) {
			name := filtered[c.toolRow]
			if c.activeSet[name] {
				if len(c.activeSet) <= 1 {
					c.toolStatus = "\x1b[38;2;250;179;135m! At least one tool must remain active\x1b[0m"
					c.ctx.Notify("At least one tool must remain active", "warning")
					return sdk.RemoteComponentResult{}, nil
				}
				delete(c.activeSet, name)
				c.toolStatus = "\x1b[38;2;154;163;176mDisabled " + name + "\x1b[0m"
			} else {
				c.activeSet[name] = true
				c.toolStatus = "\x1b[38;2;74;222;128m✓ Enabled " + name + "\x1b[0m"
			}
			next := make([]string, 0, len(c.activeSet))
			for _, t := range c.allTools {
				if c.activeSet[t] {
					next = append(next, t)
				}
			}
			c.ctx.SetActiveTools(next)
			c.rt.mu.Lock()
			c.rt.activeTools = next
			c.rt.availableTools = len(c.allTools)
			c.rt.mu.Unlock()
			c.rt.publish(c.ctx)
		}
		return sdk.RemoteComponentResult{}, nil
	default:
		// Printable single-character search input (avoid escape sequences)
		if len(data) > 0 && data[0] != 0x1b && data[0] >= 0x20 {
			c.toolQuery += data
			c.toolRow = 0
			c.toolScroll = 0
			c.toolStatus = ""
		}
	}
	return sdk.RemoteComponentResult{}, nil
}

func formatPulseSummary(p WorkspacePulse) string {
	switch p.Status {
	case PulseNotRepo:
		return "Workspace: not a git repository"
	case PulseInspecting:
		return "Workspace: inspecting..."
	case PulseClean:
		if p.Branch != "" {
			return fmt.Sprintf("Workspace: %s · clean", p.Branch)
		}
		return "Workspace: clean"
	default:
		branch := p.Branch
		if branch == "" {
			branch = "git"
		}
		parts := []string{fmt.Sprintf("Workspace: %s", branch)}
		if p.Dirty {
			parts = append(parts, fmt.Sprintf("%d changed", len(p.Files)))
		}
		if p.LinesAdded > 0 || p.LinesRemoved > 0 {
			parts = append(parts, fmt.Sprintf("+%d -%d", p.LinesAdded, p.LinesRemoved))
		}
		if p.Conflicts > 0 {
			parts = append(parts, fmt.Sprintf("%d conflict(s)", p.Conflicts))
		}
		return strings.Join(parts, " · ")
	}
}
