package piatelier

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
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
		{
			id:     "ctrl-usage",
			label:  "Subagent usage",
			value:  subagentUsageSummary(snap.SubagentUsage),
			detail: "Inspect subagent cost curves and run breakdown (/atelier usage)",
		},
	}
}

func subagentUsageSummary(u *SubagentUsageSnapshot) string {
	if u == nil || (len(u.Runs) == 0 && u.Pending == 0) {
		return "0 runs"
	}
	if len(u.Runs) == 0 && u.Pending > 0 {
		return fmt.Sprintf("%d pending", u.Pending)
	}
	return fmt.Sprintf("%d runs", len(u.Runs))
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
	if width < 6 {
		return nil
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
	st := newWSStyle(os.Getenv("NO_COLOR") == "")
	secStyle := func(s string) string { return st.wrap("1;38;2;196;167;231", s) }
	selLabel := func(s string) string { return st.wrap("1;38;2;240;244;248", s) }
	selVal := func(s string) string { return st.wrap("1;38;2;116;224;208", s) }
	okStyle := func(s string) string { return st.wrap("38;2;74;222;128", s) }

	var out []string
	title := " ◆ Atelier Control Center "
	titleW := visWidth(title)
	rem := max(0, innerW-1-titleW)
	out = append(out, truncateVis(st.border("╭─")+st.accentBold(title)+st.border(strings.Repeat("─", rem)+"╮"), width, ""))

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
				out = append(out, st.border("│")+strings.Repeat(" ", innerW)+st.border("│"))
			}
			out = append(out, st.border("│")+fitVis(" "+secStyle(r.section), innerW)+st.border("│"))
		}
		isSel := i == c.row
		if isSel {
			activeDetail = r.detail
		}
		nameCol := fmt.Sprintf("%-20s", r.label)
		var line string
		if isSel {
			line = " " + st.accentBold("▸ ") + selLabel(nameCol) + "  " + selVal(r.value)
		} else {
			line = "   " + st.primary(nameCol) + "  " + st.muted(r.value)
		}
		out = append(out, st.border("│")+fitVis(line, innerW)+st.border("│"))
	}

	// Status & Usage summary section
	snap := c.rt.Snapshot()
	out = append(out, st.border("├"+strings.Repeat("─", innerW)+"┤"))
	out = append(out, st.border("│")+fitVis(" "+secStyle("STATUS & USAGE"), innerW)+st.border("│"))

	turnInfo := fmt.Sprintf("Turn: %d · Tools: %d done", snap.RunActivity.TurnNumber, snap.RunActivity.CompletedCount)
	if snap.RunActivity.FailedCount > 0 {
		turnInfo += fmt.Sprintf(", %d failed", snap.RunActivity.FailedCount)
	}
	out = append(out, st.border("│")+fitVis("   "+st.primary(turnInfo), innerW)+st.border("│"))

	pulseText := formatPulseSummary(snap.WorkspacePulse)
	out = append(out, st.border("│")+fitVis("   "+st.muted(pulseText), innerW)+st.border("│"))

	out = append(out, st.border("├"+strings.Repeat("─", innerW)+"┤"))
	if c.statusLine != "" {
		out = append(out, st.border("│")+fitVis(" "+okStyle("✓ "+c.statusLine), innerW)+st.border("│"))
	} else {
		out = append(out, st.border("│")+fitVis(" "+st.muted(TruncateRunes(activeDetail, max(1, innerW-2))), innerW)+st.border("│"))
	}
	help := " ↑/↓ navigate · Enter open/toggle · m/←/→ sidebar mode · Esc close"
	out = append(out, st.border("│")+fitVis(st.dim(TruncateRunes(help, max(1, innerW-1))), innerW)+st.border("│"))
	out = append(out, st.border("╰"+strings.Repeat("─", innerW)+"╯"))
	return out
}

func (c *ControlCenterOverlay) renderToolsView(width int) []string {
	innerW := width - 2
	st := newWSStyle(os.Getenv("NO_COLOR") == "")
	selLabel := func(s string) string { return st.wrap("1;38;2;240;244;248", s) }
	enabledStyle := func(s string) string { return st.wrap("1;38;2;74;222;128", s) }

	var out []string
	title := " ◆ Active Tools "
	titleW := visWidth(title)
	rem := max(0, innerW-1-titleW)
	out = append(out, truncateVis(st.border("╭─")+st.accentBold(title)+st.border(strings.Repeat("─", rem)+"╮"), width, ""))

	searchLabel := " Search: "
	if c.toolQuery == "" {
		out = append(out, st.border("│")+fitVis(st.muted(searchLabel)+st.dim("type to filter..."), innerW)+st.border("│"))
	} else {
		out = append(out, st.border("│")+fitVis(st.muted(searchLabel)+st.primary(c.toolQuery)+st.accentBold("▏"), innerW)+st.border("│"))
	}
	out = append(out, st.border("├"+strings.Repeat("─", innerW)+"┤"))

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
		out = append(out, st.border("│")+fitVis("   "+st.muted("No matching tools"), innerW)+st.border("│"))
		for range 5 {
			out = append(out, st.border("│")+strings.Repeat(" ", innerW)+st.border("│"))
		}
	} else {
		end := min(c.toolScroll+maxVisible, len(filtered))
		for i := c.toolScroll; i < end; i++ {
			name := filtered[i]
			isSel := i == c.toolRow
			stateColor := st.muted("disabled")
			if c.activeSet[name] {
				stateColor = enabledStyle("enabled")
			}
			nameCol := fmt.Sprintf("%-28s", TruncateRunes(name, 28))
			var line string
			if isSel {
				line = " " + st.accentBold("▸ ") + selLabel(nameCol) + "  " + stateColor
			} else {
				line = "   " + st.primary(nameCol) + "  " + stateColor
			}
			out = append(out, st.border("│")+fitVis(line, innerW)+st.border("│"))
		}
		for i := end - c.toolScroll; i < 6; i++ {
			out = append(out, st.border("│")+strings.Repeat(" ", innerW)+st.border("│"))
		}
	}

	out = append(out, st.border("├"+strings.Repeat("─", innerW)+"┤"))
	if c.toolStatus != "" {
		out = append(out, st.border("│")+fitVis(" "+c.toolStatus, innerW)+st.border("│"))
	} else {
		countLine := fmt.Sprintf("%d of %d tools enabled", len(c.activeSet), len(c.allTools))
		out = append(out, st.border("│")+fitVis(" "+st.muted(countLine), innerW)+st.border("│"))
	}
	help := " ↑/↓ navigate · Enter/Space toggle · Type to search · Esc back"
	out = append(out, st.border("│")+fitVis(st.dim(TruncateRunes(help, max(1, innerW-1))), innerW)+st.border("│"))
	out = append(out, st.border("╰"+strings.Repeat("─", innerW)+"╯"))
	return out
}

func (c *ControlCenterOverlay) HandleInput(data string) (sdk.RemoteComponentResult, error) {
	if tui.IsKeyRelease(data) {
		return sdk.RemoteComponentResult{}, nil
	}
	if c.view == ccViewTools {
		return c.handleToolsInput(data)
	}
	return c.handleMainInput(data)
}

func (c *ControlCenterOverlay) handleMainInput(data string) (sdk.RemoteComponentResult, error) {
	rows := c.mainRows()
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || data == "q" || data == "Q":
		return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "close"}}, nil
	case tui.MatchesKey(data, tui.Key.Up) || data == "k":
		if len(rows) > 0 {
			c.row = (c.row - 1 + len(rows)) % len(rows)
			c.statusLine = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case tui.MatchesKey(data, tui.Key.Down) || data == "j":
		if len(rows) > 0 {
			c.row = (c.row + 1) % len(rows)
			c.statusLine = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case data == "m" || data == "M" || tui.MatchesKey(data, tui.Key.Right) || tui.MatchesKey(data, tui.Key.Left):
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
	case tui.MatchesKey(data, tui.Key.Enter) || tui.MatchesKey(data, tui.Key.Space):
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
		case "ctrl-usage":
			return sdk.RemoteComponentResult{Done: true, Value: controlCenterAction{Kind: "usage"}}, nil
		}
	}
	return sdk.RemoteComponentResult{}, nil
}

func (c *ControlCenterOverlay) handleToolsInput(data string) (sdk.RemoteComponentResult, error) {
	filtered := c.filteredTools()
	st := newWSStyle(os.Getenv("NO_COLOR") == "")
	switch {
	case tui.MatchesKey(data, tui.Key.Escape):
		if c.toolQuery != "" {
			c.toolQuery = ""
			c.toolRow = 0
			c.toolScroll = 0
			return sdk.RemoteComponentResult{}, nil
		}
		c.view = ccViewMain
		c.toolStatus = ""
		return sdk.RemoteComponentResult{}, nil
	case tui.MatchesKey(data, tui.Key.Up):
		if len(filtered) > 0 {
			c.toolRow = (c.toolRow - 1 + len(filtered)) % len(filtered)
			c.toolStatus = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case tui.MatchesKey(data, tui.Key.Down):
		if len(filtered) > 0 {
			c.toolRow = (c.toolRow + 1) % len(filtered)
			c.toolStatus = ""
		}
		return sdk.RemoteComponentResult{}, nil
	case tui.MatchesKey(data, tui.Key.Backspace):
		if len(c.toolQuery) > 0 {
			runes := []rune(c.toolQuery)
			c.toolQuery = string(runes[:len(runes)-1])
			c.toolRow = 0
			c.toolScroll = 0
		}
		return sdk.RemoteComponentResult{}, nil
	case tui.MatchesKey(data, tui.Key.Enter) || tui.MatchesKey(data, tui.Key.Space):
		if c.toolRow >= 0 && c.toolRow < len(filtered) {
			name := filtered[c.toolRow]
			if c.activeSet[name] {
				if len(c.activeSet) <= 1 {
					c.toolStatus = st.warn("! At least one tool must remain active")
					c.ctx.Notify("At least one tool must remain active", "warning")
					return sdk.RemoteComponentResult{}, nil
				}
				delete(c.activeSet, name)
				c.toolStatus = st.muted("Disabled " + name)
			} else {
				c.activeSet[name] = true
				c.toolStatus = st.wrap("38;2;74;222;128", "✓ Enabled "+name)
			}
			next := make([]string, 0, len(c.activeSet))
			for _, t := range c.allTools {
				if c.activeSet[t] {
					next = append(next, t)
				}
			}
			c.ctx.SetActiveTools(next)
			c.rt.refreshTools(c.ctx)
			c.rt.publish(c.ctx)
		}
		return sdk.RemoteComponentResult{}, nil
	default:
		// Printable search input (handles Kitty CSI-u printable keys and plain UTF-8)
		if ch, ok := tui.DecodePrintableKey(data); ok && ch != "" {
			c.toolQuery += ch
			c.toolRow = 0
			c.toolScroll = 0
			c.toolStatus = ""
		} else if len(data) > 0 && data[0] != 0x1b && data[0] >= 0x20 {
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
			changed := p.TrackedFiles + p.UntrackedFiles
			if changed == 0 {
				changed = len(p.Files)
			}
			parts = append(parts, fmt.Sprintf("%d changed", changed))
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
