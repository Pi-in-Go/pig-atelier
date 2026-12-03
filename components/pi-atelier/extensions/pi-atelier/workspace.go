package piatelier

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
	"Recap",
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

type wsRowKind int

const (
	wsRowPreference wsRowKind = iota
	wsRowPreset
	wsRowDensity
	wsRowSegment
	wsRowField
	wsRowSidebarPanel
	wsRowRecapModel
)

type wsRow struct {
	kind    wsRowKind
	id      string
	segID   SegmentID
	fieldID FooterFieldID
}

func sameWSRow(a, b wsRow) bool {
	return a.kind == b.kind && a.id == b.id && a.segID == b.segID && a.fieldID == b.fieldID
}

type wsLayoutLine struct {
	line    string
	focused bool
	heading bool
}

type wsKeyHint struct {
	key      string
	label    string
	priority int
	disabled bool
}

type wsFeedback struct {
	message string
	kind    string // "info", "warning", "error"
}

const (
	wsTwoColMinWidth    = 76
	wsPageListWidth     = 17
	wsPageListColWidth  = wsPageListWidth + 3
	wsSettingNameWidth  = 18
	wsDefaultMaxHeight  = 26
	wsMinHeight         = 14
	wsMinScrollRows     = 6
	wsMinNoteScrollRows = 4
	wsHintGap           = "  "
	wsHintGroupGap      = 4
	wsSessionModelLabel = "Session model"
	wsSidebarWidthStep  = 4
)

var wsSegmentLabels = map[SegmentID]string{
	SegmentPi:          "Pi",
	SegmentBrand:       "Brand",
	SegmentActivity:    "Activity",
	SegmentMetrics:     "Tokens & cost",
	SegmentPerformance: "Speed",
	SegmentContext:     "Context",
	SegmentModel:       "Model",
	SegmentGit:         "Git",
	SegmentStatuses:    "Extension status",
	SegmentMenu:        "Menu shortcut",
}

var wsSegmentDescriptions = map[SegmentID]string{
	SegmentPi:          "A single π at the start of the rail, a compact alternative to Brand.",
	SegmentBrand:       "The Atelier mark at the start of the rail.",
	SegmentActivity:    "Whether Pi is working or ready.",
	SegmentMetrics:     "Input and output tokens, cache hit rate, and cost.",
	SegmentPerformance: "Time to first token and output speed.",
	SegmentContext:     "How much of the context window is in use.",
	SegmentModel:       "The current model and thinking level.",
	SegmentGit:         "The project folder and Git branch.",
	SegmentStatuses:    "Status text published by other extensions.",
	SegmentMenu:        "The shortcut that opens the Control Center.",
}

var wsFieldLabels = map[FooterFieldID]string{
	FieldInput:         "Input tokens",
	FieldOutput:        "Output tokens",
	FieldCache:         "Cache",
	FieldCost:          "Cost",
	FieldTTFT:          "First token",
	FieldTPS:           "Tokens per second",
	FieldContextWindow: "Window size",
	FieldAutoCompact:   "Auto-compact",
	FieldModel:         "Model name",
	FieldThinking:      "Thinking level",
	FieldWorkspace:     "Folder",
	FieldBranch:        "Branch",
}

var wsFieldDescriptions = map[FooterFieldID]string{
	FieldInput:         "Tokens sent to the model this session.",
	FieldOutput:        "Tokens the model wrote this session.",
	FieldCache:         "How much of the input came from the prompt cache.",
	FieldCost:          "What this session has cost so far.",
	FieldTTFT:          "How long the last response took to start.",
	FieldTPS:           "How fast the last response was written.",
	FieldContextWindow: "The size of the context window, after the percentage.",
	FieldAutoCompact:   "A mark shown while auto-compaction is on.",
	FieldModel:         "The current model's name.",
	FieldThinking:      "The current thinking level.",
	FieldWorkspace:     "The project folder.",
	FieldBranch:        "The Git branch, with * when there are uncommitted changes.",
}

var wsSidebarPanelTitles = map[string]string{
	"session":   "Session",
	"agent":     "Agent",
	"activity":  "Activity",
	"alerts":    "Alerts",
	"todos":     "Todos",
	"context":   "Context",
	"prefill":   "Prefill",
	"workspace": "Workspace",
	"usage":     "Usage",
	"subagents": "Subagents",
	"tools":     "Tools",
}

var wsPreferenceLabels = map[string]string{
	"gen-nerd":      "Font",
	"gen-footer":    "Atelier footer",
	"gen-notify":    "Notifications",
	"sb-startup":    "Show at startup",
	"sb-width":      "Width",
	"sb-style":      "Style",
	"sb-anchor":     "Anchor",
	"sb-reserve":    "Reserve tool rows",
	"sb-tools":      "Show tool names",
	"sb-prefill":    "Prefill progress",
	"recap-enabled": "Session recap",
	"recap-model":   "Recap model",
}

var wsPreferenceDescriptions = map[string]string{
	"gen-nerd":      "Plain text works with any font. Nerd Font adds icons but needs a Nerd Font in your terminal.",
	"gen-footer":    "The status rail and composer. Off restores Pi's own footer when Settings closes.",
	"gen-notify":    "Notify when a run finishes.",
	"sb-startup":    "Show the sidebar when Pi starts.",
	"sb-width":      "Sidebar column width (28–72 cols). Press ←/→ to step or Enter to cycle.",
	"sb-style":      "Framed panels with lit borders, or quiet headings without frames.",
	"sb-anchor":     "Stack panels from the top, or rest them on the footer so growth pushes up.",
	"sb-reserve":    "Activity keeps three tool rows, blank until tools run, so its height holds between runs.",
	"sb-tools":      "List active tool names in the sidebar Tools panel.",
	"sb-prefill":    "While a local model reads a long prompt, a sidebar panel shows how far it has read.",
	"recap-enabled": "A model writes the Session panel's goal once and its status after each run.",
	"recap-model":   "The session model reuses its prompt cache. Another model gets a transcript excerpt.",
}

var wsPageNotes = [tabCount]string{
	"Saved as you change them.",
	"Changes apply to this session now. Press s to save them.",
	"Panel changes apply when you press s. The rest save at once.",
	"Saved as you change them.",
}

// SettingsWorkspaceOverlay renders Pi Atelier's interactive 4-page Settings modal.
type SettingsWorkspaceOverlay struct {
	rt              *Runtime
	onChange        func()
	tab             workspaceTab
	focusByPage     [tabCount]int
	scrollByPage    [tabCount]int
	openSegments    map[SegmentID]bool
	recapModelsOpen bool

	savedCfg     Config
	draftCfg     Config
	undoStack    []Config
	railDirty    bool
	sidebarDirty bool
	discardArmed bool

	feedback       *wsFeedback
	viewportHeight int
	invalidate     func()
}

// NewSettingsWorkspaceOverlay creates a multi-tab Settings Workspace overlay positioned on initialPage.
func NewSettingsWorkspaceOverlay(rt *Runtime, onChange func(), initialPage string) *SettingsWorkspaceOverlay {
	rt.mu.Lock()
	cfg := cloneConfig(rt.config)
	rt.mu.Unlock()
	normalizeConfig(&cfg)

	return &SettingsWorkspaceOverlay{
		rt:           rt,
		onChange:     onChange,
		tab:          tabFromPage(initialPage),
		openSegments: make(map[SegmentID]bool),
		savedCfg:     cloneConfig(cfg),
		draftCfg:     cloneConfig(cfg),
	}
}

func (w *SettingsWorkspaceOverlay) SetInvalidate(fn func()) {
	w.invalidate = fn
}

func (w *SettingsWorkspaceOverlay) SetViewportHeight(rows int) {
	w.viewportHeight = rows
}

func (w *SettingsWorkspaceOverlay) isDirty() bool {
	return w.railDirty || w.sidebarDirty
}

func (w *SettingsWorkspaceOverlay) pageDirty(t workspaceTab) bool {
	if t == tabRail {
		return w.railDirty
	}
	if t == tabSidebar {
		return w.sidebarDirty
	}
	return false
}

func (w *SettingsWorkspaceOverlay) recomputeDirty() {
	w.railDirty = w.draftCfg.Preset != w.savedCfg.Preset ||
		w.draftCfg.Density != w.savedCfg.Density ||
		!segmentLayoutsEqual(w.draftCfg.SegmentLayout, w.savedCfg.SegmentLayout) ||
		!slices.Equal(w.draftCfg.HiddenFooterFields, w.savedCfg.HiddenFooterFields)
	w.sidebarDirty = !sidebarPanelLayoutsEqual(w.draftCfg.SidebarPanelLayout, w.savedCfg.SidebarPanelLayout)
}

func (w *SettingsWorkspaceOverlay) recapModelChoices() []string {
	choices := []string{""}
	configured := strings.TrimSpace(w.draftCfg.SessionRecapModel)
	if configured != "" {
		choices = append(choices, configured)
	}
	return choices
}

func (w *SettingsWorkspaceOverlay) segmentRows() []wsRow {
	var out []wsRow
	for _, entry := range w.draftCfg.SegmentLayout {
		out = append(out, wsRow{kind: wsRowSegment, segID: entry.ID})
		if entry.Visible && w.openSegments[entry.ID] {
			for _, f := range segmentFields(entry.ID) {
				out = append(out, wsRow{kind: wsRowField, segID: entry.ID, fieldID: f})
			}
		}
	}
	return out
}

func (w *SettingsWorkspaceOverlay) rowsForTab(t workspaceTab) []wsRow {
	switch t {
	case tabGeneral:
		return []wsRow{
			{kind: wsRowPreference, id: "gen-nerd"},
			{kind: wsRowPreference, id: "gen-footer"},
			{kind: wsRowPreference, id: "gen-notify"},
		}
	case tabRail:
		out := []wsRow{
			{kind: wsRowPreset},
			{kind: wsRowDensity},
		}
		return append(out, w.segmentRows()...)
	case tabSidebar:
		// Keep sb-style at index 2 for compatibility with existing navigation tests.
		out := []wsRow{
			{kind: wsRowPreference, id: "sb-startup"},
			{kind: wsRowPreference, id: "sb-width"},
			{kind: wsRowPreference, id: "sb-style"},
			{kind: wsRowPreference, id: "sb-anchor"},
			{kind: wsRowPreference, id: "sb-reserve"},
			{kind: wsRowPreference, id: "sb-tools"},
			{kind: wsRowPreference, id: "sb-prefill"},
		}
		for _, entry := range w.draftCfg.SidebarPanelLayout {
			out = append(out, wsRow{kind: wsRowSidebarPanel, id: entry.ID})
		}
		return out
	case tabRecap:
		out := []wsRow{
			{kind: wsRowPreference, id: "recap-enabled"},
			{kind: wsRowPreference, id: "recap-model"},
		}
		if w.recapModelsOpen {
			for _, id := range w.recapModelChoices() {
				out = append(out, wsRow{kind: wsRowRecapModel, id: id})
			}
		}
		return out
	default:
		return nil
	}
}

func (w *SettingsWorkspaceOverlay) clampFocus(t workspaceTab) {
	rows := w.rowsForTab(t)
	if len(rows) == 0 {
		w.focusByPage[t] = 0
		return
	}
	if w.focusByPage[t] < 0 {
		w.focusByPage[t] = 0
	}
	if w.focusByPage[t] >= len(rows) {
		w.focusByPage[t] = len(rows) - 1
	}
}

func (w *SettingsWorkspaceOverlay) selectedRow() (wsRow, bool) {
	w.clampFocus(w.tab)
	rows := w.rowsForTab(w.tab)
	if len(rows) == 0 {
		return wsRow{}, false
	}
	return rows[w.focusByPage[w.tab]], true
}

func (w *SettingsWorkspaceOverlay) focusRow(t workspaceTab, target wsRow) {
	rows := w.rowsForTab(t)
	for i, r := range rows {
		if sameWSRow(r, target) {
			w.focusByPage[t] = i
			return
		}
	}
	w.clampFocus(t)
}

func (w *SettingsWorkspaceOverlay) setFeedback(msg, kind string) {
	w.feedback = &wsFeedback{message: msg, kind: kind}
}

func (w *SettingsWorkspaceOverlay) applyDraftToRuntime() {
	w.rt.mu.Lock()
	w.rt.config = cloneConfig(w.draftCfg)
	w.rt.mu.Unlock()
	if w.onChange != nil {
		w.onChange()
	}
	if w.invalidate != nil {
		w.invalidate()
	}
}

func (w *SettingsWorkspaceOverlay) pushUndo() {
	w.undoStack = append(w.undoStack, cloneConfig(w.draftCfg))
	if len(w.undoStack) > 64 {
		w.undoStack = w.undoStack[len(w.undoStack)-64:]
	}
}

func (w *SettingsWorkspaceOverlay) canOpenFields(seg SegmentID) bool {
	return len(segmentFields(seg)) > 0 && w.draftCfg.SegmentVisible(seg)
}

func (w *SettingsWorkspaceOverlay) HandleInput(data string) (sdk.RemoteComponentResult, error) {
	isEsc := data == "\x1b" || data == "\x1b[27u" || data == "q" || data == "Q"
	if !isEsc {
		w.discardArmed = false
	}

	switch data {
	case "\x1b", "\x1b[27u", "q", "Q":
		if w.isDirty() && !w.discardArmed {
			w.discardArmed = true
			w.setFeedback("Unsaved changes — press s to save or Esc again to discard", "warning")
			w.triggerInvalidate()
			return sdk.RemoteComponentResult{}, nil
		}
		if w.isDirty() {
			// Restore savedCfg to runtime on discard.
			w.draftCfg = cloneConfig(w.savedCfg)
			w.railDirty = false
			w.sidebarDirty = false
			w.applyDraftToRuntime()
		}
		return sdk.RemoteComponentResult{Done: true, Value: "closed"}, nil

	case "\t", "\x1b[9u":
		w.tab = (w.tab + 1) % tabCount
		w.feedback = nil
		w.triggerInvalidate()
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[Z":
		w.tab = (w.tab + tabCount - 1) % tabCount
		w.feedback = nil
		w.triggerInvalidate()
		return sdk.RemoteComponentResult{}, nil

	case "1":
		w.tab, w.feedback = tabGeneral, nil
		w.triggerInvalidate()
		return sdk.RemoteComponentResult{}, nil
	case "2":
		w.tab, w.feedback = tabRail, nil
		w.triggerInvalidate()
		return sdk.RemoteComponentResult{}, nil
	case "3":
		w.tab, w.feedback = tabSidebar, nil
		w.triggerInvalidate()
		return sdk.RemoteComponentResult{}, nil
	case "4":
		w.tab, w.feedback = tabRecap, nil
		w.triggerInvalidate()
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[A", "\x1b[1;1A", "k":
		rows := w.rowsForTab(w.tab)
		if len(rows) > 0 {
			w.clampFocus(w.tab)
			if w.focusByPage[w.tab] > 0 {
				w.focusByPage[w.tab]--
			} else {
				w.focusByPage[w.tab] = len(rows) - 1
			}
			w.feedback = nil
			w.triggerInvalidate()
		}
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[B", "\x1b[1;1B", "j":
		rows := w.rowsForTab(w.tab)
		if len(rows) > 0 {
			w.clampFocus(w.tab)
			w.focusByPage[w.tab] = (w.focusByPage[w.tab] + 1) % len(rows)
			w.feedback = nil
			w.triggerInvalidate()
		}
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[1;2A", "\x1b[1;2a": // Shift+Up
		w.moveSelected(-1)
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[1;2B", "\x1b[1;2b": // Shift+Down
		w.moveSelected(1)
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[D", "\x1b[1;1D", "h": // Left
		w.stepSelected(-1)
		return sdk.RemoteComponentResult{}, nil

	case "\x1b[C", "\x1b[1;1C", "l": // Right
		w.stepSelected(1)
		return sdk.RemoteComponentResult{}, nil

	case "\r", "\n", " ", "\x1b[13u": // Enter / Space
		w.activateSelected()
		return sdk.RemoteComponentResult{}, nil

	case "s", "S":
		w.saveDraft()
		return sdk.RemoteComponentResult{}, nil

	case "u", "U":
		w.undoLast()
		return sdk.RemoteComponentResult{}, nil

	case "r", "R":
		w.revertDraft()
		return sdk.RemoteComponentResult{}, nil

	case "d", "D":
		if w.tab == tabSidebar {
			w.resetSidebarPanels()
		}
		return sdk.RemoteComponentResult{}, nil
	}

	return sdk.RemoteComponentResult{}, nil
}

func (w *SettingsWorkspaceOverlay) triggerInvalidate() {
	if w.invalidate != nil {
		w.invalidate()
	}
}

func (w *SettingsWorkspaceOverlay) stepSelected(dir int) {
	row, ok := w.selectedRow()
	if !ok {
		return
	}
	switch row.kind {
	case wsRowPreset:
		w.cyclePreset(dir)
	case wsRowDensity:
		w.toggleDensity()
	case wsRowPreference:
		if row.id == "recap-model" {
			w.setRecapModelsOpen(dir > 0)
			return
		}
		if row.id == "sb-width" {
			w.adjustSidebarWidth(dir * wsSidebarWidthStep)
			return
		}
		w.togglePreference(row.id)
	case wsRowSegment:
		if dir > 0 {
			if w.canOpenFields(row.segID) {
				w.openSegments[row.segID] = true
				w.feedback = nil
			}
		} else {
			delete(w.openSegments, row.segID)
			w.feedback = nil
		}
		w.focusRow(tabRail, row)
		w.triggerInvalidate()
	case wsRowField:
		if dir < 0 {
			delete(w.openSegments, row.segID)
			w.focusRow(tabRail, wsRow{kind: wsRowSegment, segID: row.segID})
			w.feedback = nil
			w.triggerInvalidate()
		}
	case wsRowRecapModel:
		if dir < 0 {
			w.setRecapModelsOpen(false)
		}
	}
}

func (w *SettingsWorkspaceOverlay) activateSelected() {
	row, ok := w.selectedRow()
	if !ok {
		return
	}
	switch row.kind {
	case wsRowPreference:
		if row.id == "recap-model" {
			w.setRecapModelsOpen(!w.recapModelsOpen)
			return
		}
		w.togglePreference(row.id)
	case wsRowPreset:
		w.cyclePreset(1)
	case wsRowDensity:
		w.toggleDensity()
	case wsRowSegment:
		w.toggleSegment(row.segID)
	case wsRowField:
		w.toggleField(row.fieldID)
	case wsRowSidebarPanel:
		w.toggleSidebarPanel(row.id)
	case wsRowRecapModel:
		w.chooseRecapModel(row.id)
	}
}

func (w *SettingsWorkspaceOverlay) setRecapModelsOpen(open bool) {
	w.recapModelsOpen = open
	w.feedback = nil
	if open {
		w.focusRow(tabRecap, wsRow{kind: wsRowRecapModel, id: strings.TrimSpace(w.draftCfg.SessionRecapModel)})
	} else {
		w.focusRow(tabRecap, wsRow{kind: wsRowPreference, id: "recap-model"})
	}
	w.triggerInvalidate()
}

func (w *SettingsWorkspaceOverlay) chooseRecapModel(id string) {
	w.recapModelsOpen = false
	w.draftCfg.SessionRecapModel = id
	w.savedCfg.SessionRecapModel = id
	w.persistPreferencePatch(map[string]any{"sessionRecapModel": id})
	label := id
	if label == "" {
		label = wsSessionModelLabel
	}
	w.setFeedback("Recap model: "+label, "info")
	w.focusRow(tabRecap, wsRow{kind: wsRowPreference, id: "recap-model"})
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) adjustSidebarWidth(delta int) {
	next := clampInt(w.draftCfg.SidebarWidth+delta, MinSidebarWidth, MaxSidebarWidth)
	w.draftCfg.SidebarWidth = next
	w.savedCfg.SidebarWidth = next
	w.persistPreferencePatch(map[string]any{"sidebarWidth": next})
	w.setFeedback(fmt.Sprintf("Sidebar width: %d cols", next), "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) togglePreference(id string) {
	patch := make(map[string]any, 1)
	switch id {
	case "gen-nerd":
		w.draftCfg.NerdFont = !w.draftCfg.NerdFont
		w.savedCfg.NerdFont = w.draftCfg.NerdFont
		patch["nerdFont"] = w.draftCfg.NerdFont
		mode := "Plain text"
		if w.draftCfg.NerdFont {
			mode = "Nerd Font"
		}
		w.setFeedback("Font: "+mode, "info")
	case "gen-footer":
		w.draftCfg.ShowFooter = !w.draftCfg.ShowFooter
		w.savedCfg.ShowFooter = w.draftCfg.ShowFooter
		patch["showFooter"] = w.draftCfg.ShowFooter
		w.setFeedback("Atelier footer: "+wsOnOff(w.draftCfg.ShowFooter), "info")
	case "gen-notify":
		w.draftCfg.CompletionNotifications = !w.draftCfg.CompletionNotifications
		w.savedCfg.CompletionNotifications = w.draftCfg.CompletionNotifications
		patch["completionNotifications"] = w.draftCfg.CompletionNotifications
		w.setFeedback("Notifications: "+wsOnOff(w.draftCfg.CompletionNotifications), "info")
	case "sb-startup":
		w.draftCfg.ShowSidebarOnStartup = !w.draftCfg.ShowSidebarOnStartup
		w.savedCfg.ShowSidebarOnStartup = w.draftCfg.ShowSidebarOnStartup
		patch["showSidebarOnStartup"] = w.draftCfg.ShowSidebarOnStartup
		w.setFeedback("Show at startup: "+wsOnOff(w.draftCfg.ShowSidebarOnStartup), "info")
	case "sb-width":
		widths := []int{36, 44, 52, 60}
		next := widths[0]
		for i, cw := range widths {
			if w.draftCfg.SidebarWidth <= cw {
				next = widths[(i+1)%len(widths)]
				break
			}
		}
		w.draftCfg.SidebarWidth = next
		w.savedCfg.SidebarWidth = next
		patch["sidebarWidth"] = next
		w.setFeedback(fmt.Sprintf("Sidebar width: %d cols", next), "info")
	case "sb-style":
		if w.draftCfg.SidebarStyle == SidebarStyleFramed {
			w.draftCfg.SidebarStyle = SidebarStyleMinimal
		} else {
			w.draftCfg.SidebarStyle = SidebarStyleFramed
		}
		w.savedCfg.SidebarStyle = w.draftCfg.SidebarStyle
		patch["sidebarStyle"] = string(w.draftCfg.SidebarStyle)
		w.setFeedback("Sidebar style: "+wsSidebarStyleLabel(w.draftCfg.SidebarStyle), "info")
	case "sb-anchor":
		if w.draftCfg.SidebarAnchor == SidebarAnchorTop {
			w.draftCfg.SidebarAnchor = SidebarAnchorBottom
		} else {
			w.draftCfg.SidebarAnchor = SidebarAnchorTop
		}
		w.savedCfg.SidebarAnchor = w.draftCfg.SidebarAnchor
		patch["sidebarAnchor"] = string(w.draftCfg.SidebarAnchor)
		w.setFeedback("Sidebar anchor: "+wsSidebarAnchorLabel(w.draftCfg.SidebarAnchor), "info")
	case "sb-reserve":
		w.draftCfg.ReserveSidebarToolRows = !w.draftCfg.ReserveSidebarToolRows
		w.savedCfg.ReserveSidebarToolRows = w.draftCfg.ReserveSidebarToolRows
		patch["reserveSidebarToolRows"] = w.draftCfg.ReserveSidebarToolRows
		w.setFeedback("Reserve tool rows: "+wsOnOff(w.draftCfg.ReserveSidebarToolRows), "info")
	case "sb-tools":
		w.draftCfg.ShowSidebarToolNames = !w.draftCfg.ShowSidebarToolNames
		w.savedCfg.ShowSidebarToolNames = w.draftCfg.ShowSidebarToolNames
		patch["showSidebarToolNames"] = w.draftCfg.ShowSidebarToolNames
		w.setFeedback("Show tool names: "+wsOnOff(w.draftCfg.ShowSidebarToolNames), "info")
	case "sb-prefill":
		w.draftCfg.PrefillEnabled = !w.draftCfg.PrefillEnabled
		w.savedCfg.PrefillEnabled = w.draftCfg.PrefillEnabled
		patch["prefillEnabled"] = w.draftCfg.PrefillEnabled
		w.setFeedback("Prefill progress: "+wsOnOff(w.draftCfg.PrefillEnabled), "info")
	case "recap-enabled":
		w.draftCfg.SessionRecap = !w.draftCfg.SessionRecap
		w.savedCfg.SessionRecap = w.draftCfg.SessionRecap
		patch["sessionRecap"] = w.draftCfg.SessionRecap
		w.setFeedback("Session recap: "+wsOnOff(w.draftCfg.SessionRecap), "info")
	default:
		return
	}

	w.persistPreferencePatch(patch)
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) persistPreferencePatch(patch map[string]any) {
	w.rt.mu.Lock()
	path := w.rt.userConfigPath
	w.rt.mu.Unlock()
	if path != "" {
		if err := saveUserConfigPatch(path, patch); err != nil {
			w.setFeedback("Save failed: "+err.Error(), "error")
		}
	}
}

func (w *SettingsWorkspaceOverlay) cyclePreset(dir int) {
	templates := []PresetName{PresetEditorial, PresetMinimal, PresetClassic}
	idx := -1
	for i, p := range templates {
		if w.draftCfg.Preset == p {
			idx = i
			break
		}
	}
	var next PresetName
	if idx < 0 {
		if dir >= 0 {
			next = templates[0]
		} else {
			next = templates[len(templates)-1]
		}
	} else {
		next = templates[(idx+dir+len(templates))%len(templates)]
	}
	w.pushUndo()
	w.draftCfg.ApplyPreset(next)
	w.recomputeDirty()
	w.setFeedback("Switched to the "+string(next)+" preset", "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) toggleDensity() {
	w.pushUndo()
	if w.draftCfg.Density == DensityCompact {
		w.draftCfg.Density = DensityComfortable
	} else {
		w.draftCfg.Density = DensityCompact
	}
	w.draftCfg.Preset = derivePresetIdentity(w.draftCfg)
	w.recomputeDirty()
	w.setFeedback("Density set to "+string(w.draftCfg.Density), "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) toggleSegment(id SegmentID) {
	w.pushUndo()
	var nowVisible bool
	for i := range w.draftCfg.SegmentLayout {
		if w.draftCfg.SegmentLayout[i].ID == id {
			w.draftCfg.SegmentLayout[i].Visible = !w.draftCfg.SegmentLayout[i].Visible
			nowVisible = w.draftCfg.SegmentLayout[i].Visible
			break
		}
	}
	if !nowVisible {
		delete(w.openSegments, id)
	}
	w.draftCfg.Preset = derivePresetIdentity(w.draftCfg)
	w.recomputeDirty()
	state := "hidden"
	if nowVisible {
		state = "shown"
	}
	w.setFeedback(wsSegmentLabels[id]+" "+state, "info")
	w.focusRow(tabRail, wsRow{kind: wsRowSegment, segID: id})
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) toggleField(id FooterFieldID) {
	w.pushUndo()
	wasHidden := slices.Contains(w.draftCfg.HiddenFooterFields, id)
	w.draftCfg.HiddenFooterFields = toggleHiddenField(w.draftCfg.HiddenFooterFields, id)
	w.recomputeDirty()
	state := "hidden"
	if wasHidden {
		state = "shown"
	}
	w.setFeedback(wsFieldLabels[id]+" "+state, "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) toggleSidebarPanel(id string) {
	idx := -1
	for i, e := range w.draftCfg.SidebarPanelLayout {
		if e.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	currentlyVisible := w.draftCfg.SidebarPanelLayout[idx].Visible
	if currentlyVisible {
		visibleCount := 0
		for _, e := range w.draftCfg.SidebarPanelLayout {
			if e.Visible {
				visibleCount++
			}
		}
		if visibleCount <= 1 {
			w.setFeedback("Keep at least one sidebar panel shown", "warning")
			w.triggerInvalidate()
			return
		}
	}
	w.pushUndo()
	w.draftCfg.SidebarPanelLayout[idx].Visible = !currentlyVisible
	w.recomputeDirty()
	state := "hidden"
	if !currentlyVisible {
		state = "shown"
	}
	w.setFeedback(wsPanelTitle(id)+" "+state+"; press s to save", "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) moveSelected(delta int) {
	row, ok := w.selectedRow()
	if !ok {
		return
	}
	switch row.kind {
	case wsRowSegment:
		idx := -1
		for i, e := range w.draftCfg.SegmentLayout {
			if e.ID == row.segID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		target := idx + delta
		if row.segID == SegmentPi || (target >= 0 && target < len(w.draftCfg.SegmentLayout) && w.draftCfg.SegmentLayout[target].ID == SegmentPi) {
			w.setFeedback("Pi always leads the rail", "warning")
			w.triggerInvalidate()
			return
		}
		if target < 0 || target >= len(w.draftCfg.SegmentLayout) {
			edge := "first"
			if delta > 0 {
				edge = "last"
			}
			w.setFeedback(wsSegmentLabels[row.segID]+" is already "+edge, "warning")
			w.triggerInvalidate()
			return
		}
		w.pushUndo()
		w.draftCfg.SegmentLayout[idx], w.draftCfg.SegmentLayout[target] = w.draftCfg.SegmentLayout[target], w.draftCfg.SegmentLayout[idx]
		w.draftCfg.Preset = derivePresetIdentity(w.draftCfg)
		w.recomputeDirty()
		dirWord := "up"
		if delta > 0 {
			dirWord = "down"
		}
		w.setFeedback("Moved "+wsSegmentLabels[row.segID]+" "+dirWord, "info")
		w.focusRow(tabRail, row)
		w.applyDraftToRuntime()

	case wsRowSidebarPanel:
		idx := -1
		for i, e := range w.draftCfg.SidebarPanelLayout {
			if e.ID == row.id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		target := idx + delta
		if target < 0 || target >= len(w.draftCfg.SidebarPanelLayout) {
			edge := "first"
			if delta > 0 {
				edge = "last"
			}
			w.setFeedback(wsPanelTitle(row.id)+" is already "+edge, "warning")
			w.triggerInvalidate()
			return
		}
		w.pushUndo()
		w.draftCfg.SidebarPanelLayout[idx], w.draftCfg.SidebarPanelLayout[target] = w.draftCfg.SidebarPanelLayout[target], w.draftCfg.SidebarPanelLayout[idx]
		w.recomputeDirty()
		dirWord := "up"
		if delta > 0 {
			dirWord = "down"
		}
		w.setFeedback("Moved "+wsPanelTitle(row.id)+" "+dirWord+"; press s to save", "info")
		w.focusRow(tabSidebar, row)
		w.applyDraftToRuntime()

	case wsRowField:
		w.setFeedback("Fields keep their place in the segment; move the segment instead", "warning")
		w.triggerInvalidate()
	default:
		w.setFeedback("Only rail segments and sidebar panels can be moved", "warning")
		w.triggerInvalidate()
	}
}

func (w *SettingsWorkspaceOverlay) resetSidebarPanels() {
	w.pushUndo()
	w.draftCfg.SidebarPanelLayout = DefaultSidebarPanelLayout()
	w.recomputeDirty()
	w.setFeedback("Panels reset to defaults; press s to save", "info")
	w.clampFocus(tabSidebar)
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) saveDraft() {
	saveOffered := w.tab == tabRail || w.tab == tabSidebar || w.isDirty()
	if !saveOffered {
		w.setFeedback("Nothing to save; the settings on this page save as you change them", "warning")
		w.triggerInvalidate()
		return
	}
	if w.sidebarDirty {
		anyVisible := false
		for _, e := range w.draftCfg.SidebarPanelLayout {
			if e.Visible {
				anyVisible = true
				break
			}
		}
		if !anyVisible {
			w.setFeedback("Keep at least one sidebar panel shown", "warning")
			w.triggerInvalidate()
			return
		}
	}

	patch := make(map[string]any)
	if w.railDirty || w.tab == tabRail {
		patch["preset"] = string(w.draftCfg.Preset)
		patch["density"] = string(w.draftCfg.Density)
		patch["segmentLayout"] = w.draftCfg.SegmentLayout
		patch["hiddenFooterFields"] = w.draftCfg.HiddenFooterFields
	}
	if w.sidebarDirty || w.tab == tabSidebar {
		patch["sidebarPanelLayout"] = w.draftCfg.SidebarPanelLayout
	}

	w.rt.mu.Lock()
	path := w.rt.userConfigPath
	w.rt.mu.Unlock()
	if path != "" && len(patch) > 0 {
		if err := saveUserConfigPatch(path, patch); err != nil {
			w.setFeedback("Save failed: "+err.Error(), "error")
			w.triggerInvalidate()
			return
		}
	}

	w.savedCfg = cloneConfig(w.draftCfg)
	w.railDirty = false
	w.sidebarDirty = false
	w.discardArmed = false
	w.setFeedback("Saved as your default", "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) undoLast() {
	if len(w.undoStack) == 0 {
		w.setFeedback("Nothing to undo", "warning")
		w.triggerInvalidate()
		return
	}
	prev := w.undoStack[len(w.undoStack)-1]
	w.undoStack = w.undoStack[:len(w.undoStack)-1]

	// Keep immediate preferences from savedCfg; restore drafted rail/sidebar fields from prev.
	restored := cloneConfig(w.savedCfg)
	restored.Preset = prev.Preset
	restored.Density = prev.Density
	restored.SegmentLayout = cloneSegmentLayout(prev.SegmentLayout)
	restored.HiddenFooterFields = slices.Clone(prev.HiddenFooterFields)
	restored.SidebarPanelLayout = cloneSidebarPanelLayout(prev.SidebarPanelLayout)
	w.draftCfg = restored

	w.recomputeDirty()
	w.clampFocus(w.tab)
	w.setFeedback("Undid last change", "info")
	w.applyDraftToRuntime()
}

func (w *SettingsWorkspaceOverlay) revertDraft() {
	if !w.isDirty() {
		w.setFeedback("No unsaved changes to revert", "warning")
		w.triggerInvalidate()
		return
	}
	w.pushUndo()
	w.draftCfg = cloneConfig(w.savedCfg)
	w.railDirty = false
	w.sidebarDirty = false
	w.discardArmed = false
	w.clampFocus(w.tab)
	w.setFeedback("Reverted unsaved changes", "info")
	w.applyDraftToRuntime()
}

// Render draws the rounded-border Settings Workspace modal at the given terminal width.
func (w *SettingsWorkspaceOverlay) Render(width int) []string {
	if width <= 0 {
		return nil
	}
	if width < 24 {
		width = 24
	}
	color := os.Getenv("NO_COLOR") == ""
	st := newWSStyle(color)

	outerInner := width - 2
	contentWidth := outerInner - 2
	if contentWidth < 1 {
		contentWidth = 1
	}

	wide := width >= wsTwoColMinWidth && contentWidth > wsPageListColWidth+20
	paneWidth := contentWidth
	if wide {
		paneWidth = contentWidth - wsPageListColWidth
	}

	w.clampFocus(w.tab)

	// Build top border: ╭─ Pi Atelier · Settings ───...─── <status> ─╮
	statusText := st.dim("Saved")
	if w.isDirty() {
		statusText = st.warn("Unsaved")
	}
	titlePlain := "Pi Atelier · Settings"
	titleStyled := st.accentBold(titlePlain)
	topBorder := buildTopBorder(width, titlePlain, titleStyled, statusText, st)

	// Build navigation chrome (either left rail or top underlined tabs).
	var tabs []wsLayoutLine
	var list []string
	if wide {
		list = w.renderPageList(st)
	} else {
		tabs = w.renderPageTabs(contentWidth, st)
	}

	// Build pane content: note, preview (on Rail tab), central rows, bottom bar.
	noteText, noteWarn := w.pageNote()
	noteStyled := st.muted(noteText)
	if noteWarn {
		noteStyled = st.warn(noteText)
	}
	note := []wsLayoutLine{
		{line: truncateVis(noteStyled, paneWidth, "…")},
		{line: ""},
	}

	var preview []wsLayoutLine
	if w.tab == tabRail {
		previewLine := renderLiveRailPreview(w.draftCfg, max(1, paneWidth-4), st)
		preview = append(buildPreviewPanel("Preview", " "+previewLine, paneWidth, st), wsLayoutLine{line: ""})
	}

	central := w.buildCentralLines(paneWidth, st)

	selected, hasSel := w.selectedRow()
	var detail string
	if w.feedback != nil {
		switch w.feedback.kind {
		case "warning":
			detail = st.warn(w.feedback.message)
		case "error":
			detail = st.err(w.feedback.message)
		default:
			detail = st.primary(w.feedback.message)
		}
	} else if hasSel {
		detail = st.muted(w.describeRow(selected))
	}

	bottom := []wsLayoutLine{
		{line: ""},
		{line: truncateVis(detail, contentWidth, "…")},
		{line: st.dim(strings.Repeat("─", contentWidth))},
		{line: renderKeyHintBar(w.rowHints(selected, hasSel), w.pageHints(), contentWidth, st)},
	}

	// Determine target viewport height and virtualize central rows.
	maxHeight := w.viewportHeight
	if maxHeight <= 0 {
		maxHeight = wsDefaultMaxHeight
	}
	if maxHeight < wsMinHeight {
		maxHeight = wsMinHeight
	}
	interiorRows := maxHeight - 2
	fixedHead := append([]wsLayoutLine{}, note...)
	fixedHead = append(fixedHead, preview...)

	availCentral := interiorRows - len(tabs) - len(fixedHead) - len(bottom)
	if availCentral < wsMinScrollRows && len(preview) > 0 {
		// Drop preview on very tight viewports before dropping note.
		fixedHead = note
		availCentral = interiorRows - len(tabs) - len(fixedHead) - len(bottom)
	}
	if availCentral < wsMinNoteScrollRows {
		fixedHead = nil
		availCentral = interiorRows - len(tabs) - len(bottom)
	}
	if availCentral < 1 {
		availCentral = 1
	}

	virtLines, nextScroll := virtualizeLines(central, availCentral, w.scrollByPage[w.tab], paneWidth, st)
	w.scrollByPage[w.tab] = nextScroll

	pane := make([]wsLayoutLine, 0, len(fixedHead)+len(virtLines))
	pane = append(pane, fixedHead...)
	pane = append(pane, virtLines...)

	// Ensure stable minimum body height so switching tabs doesn't collapse the modal.
	minPaneRows := max(len(list), 6)
	for len(pane) < minPaneRows {
		pane = append(pane, wsLayoutLine{line: ""})
	}

	var body []wsLayoutLine
	body = append(body, tabs...)
	if wide {
		div := st.dim("│")
		for i, entry := range pane {
			left := ""
			if i < len(list) {
				left = list[i]
			}
			body = append(body, wsLayoutLine{
				line: fitVis(left, wsPageListWidth) + " " + div + " " + fitVis(entry.line, paneWidth),
			})
		}
	} else {
		body = append(body, pane...)
	}
	body = append(body, bottom...)

	out := make([]string, 0, len(body)+2)
	out = append(out, truncateVis(topBorder, width, ""))
	for _, row := range body {
		line := st.border("│") + " " + fitVis(row.line, contentWidth) + " " + st.border("│")
		out = append(out, truncateVis(line, width, ""))
	}
	bottomBorder := st.border("╰" + strings.Repeat("─", outerInner) + "╯")
	out = append(out, truncateVis(bottomBorder, width, ""))
	return out
}

func (w *SettingsWorkspaceOverlay) renderPageList(st wsStyle) []string {
	out := make([]string, 0, tabCount)
	for t := workspaceTab(0); t < tabCount; t++ {
		active := t == w.tab
		bar := " "
		if active {
			bar = st.accent("▌")
		}
		lbl := fmt.Sprintf("%d:%s", int(t)+1, workspaceTabLabels[t])
		if active {
			lbl = st.accentBold(lbl)
		} else {
			lbl = st.muted(lbl)
		}
		dot := ""
		if w.pageDirty(t) {
			dot = st.warn(" •")
		}
		out = append(out, bar+" "+lbl+dot)
	}
	return out
}

func (w *SettingsWorkspaceOverlay) renderPageTabs(width int, st wsStyle) []wsLayoutLine {
	type tabMeta struct {
		tab     workspaceTab
		title   string
		unsaved string
		w       int
	}
	metas := make([]tabMeta, 0, tabCount)
	total := 0
	for t := workspaceTab(0); t < tabCount; t++ {
		title := fmt.Sprintf("%d:%s", int(t)+1, workspaceTabLabels[t])
		unsaved := ""
		if w.pageDirty(t) {
			unsaved = " •"
		}
		tw := visWidth(title + unsaved)
		if t > 0 {
			total += 2
		}
		total += tw
		metas = append(metas, tabMeta{tab: t, title: title, unsaved: unsaved, w: tw})
	}

	styleTitle := func(m tabMeta) string {
		if m.tab == w.tab {
			return st.accentBold(m.title) + st.warn(m.unsaved)
		}
		return st.muted(m.title) + st.warn(m.unsaved)
	}

	if total <= width {
		var labelParts []string
		var underline strings.Builder
		used := 0
		for i, m := range metas {
			if i > 0 {
				labelParts = append(labelParts, "  ")
				underline.WriteString(st.dim("──"))
				used += 2
			}
			labelParts = append(labelParts, styleTitle(m))
			if m.tab == w.tab {
				underline.WriteString(st.accent(strings.Repeat("━", m.w)))
			} else {
				underline.WriteString(st.dim(strings.Repeat("─", m.w)))
			}
			used += m.w
		}
		if rem := width - used; rem > 0 {
			underline.WriteString(st.dim(strings.Repeat("─", rem)))
		}
		return []wsLayoutLine{
			{line: strings.Join(labelParts, "")},
			{line: underline.String()},
			{line: ""},
		}
	}

	// Narrow fallback: show only active tab + position.
	cur := metas[w.tab]
	pos := st.dim(fmt.Sprintf("  %d of %d", int(w.tab)+1, int(tabCount)))
	uLen := min(cur.w, width)
	rem := max(0, width-uLen)
	return []wsLayoutLine{
		{line: truncateVis(styleTitle(cur)+pos, width, "…")},
		{line: st.accent(strings.Repeat("━", uLen)) + st.dim(strings.Repeat("─", rem))},
		{line: ""},
	}
}

func (w *SettingsWorkspaceOverlay) pageNote() (string, bool) {
	if w.tab == tabRail && !w.draftCfg.ShowFooter {
		return "The Atelier footer is off, so the rail is hidden. Turn it on in General.", true
	}
	if w.tab == tabRecap && w.draftCfg.SessionRecap && !w.savedCfg.PanelVisible("session") {
		if w.draftCfg.PanelVisible("session") {
			return "Recaps start once the Session panel is saved on the Sidebar page.", true
		}
		return "Recaps are written only while the Session panel is shown. Show it on the Sidebar page.", true
	}
	return wsPageNotes[w.tab], false
}

func (w *SettingsWorkspaceOverlay) buildCentralLines(paneWidth int, st wsStyle) []wsLayoutLine {
	selected, hasSel := w.selectedRow()
	isFocused := func(r wsRow) bool {
		return hasSel && sameWSRow(r, selected)
	}
	marker := func(focused bool) string {
		if focused {
			return st.accent("›")
		}
		return " "
	}
	nameText := func(text string, focused, quiet bool) string {
		if focused {
			return st.accent(text)
		}
		if quiet {
			return st.muted(text)
		}
		return st.primary(text)
	}
	dot := func(visible bool) string {
		if visible {
			return st.accent("●")
		}
		return st.dim("○")
	}

	settingLine := func(r wsRow, label, value string) wsLayoutLine {
		focused := isFocused(r)
		valStr := "  " + st.primary(value) + "  "
		if focused {
			valStr = st.accent("‹ " + value + " ›")
		}
		return wsLayoutLine{
			line:    marker(focused) + " " + fitVis(nameText(label, focused, false), wsSettingNameWidth) + valStr,
			focused: focused,
		}
	}

	toggleLine := func(r wsRow, label string, visible bool, depth int, tag string) wsLayoutLine {
		focused := isFocused(r)
		indent := strings.Repeat("  ", depth)
		lbl := nameText(label, focused, !visible)
		if tag != "" {
			lbl = fitVis(lbl, wsSettingNameWidth) + st.dim(tag)
		}
		return wsLayoutLine{
			line:    marker(focused) + " " + indent + dot(visible) + " " + lbl,
			focused: focused,
		}
	}

	sectionHeading := func(title string) wsLayoutLine {
		rule := max(0, paneWidth-visWidth(title)-1)
		return wsLayoutLine{
			line:    st.mutedBold(title) + " " + st.dim(strings.Repeat("─", rule)),
			heading: true,
		}
	}

	rows := w.rowsForTab(w.tab)
	var out []wsLayoutLine

	switch w.tab {
	case tabGeneral:
		for _, r := range rows {
			out = append(out, settingLine(r, wsPreferenceLabels[r.id], w.preferenceValue(r.id)))
		}

	case tabRail:
		out = append(out, settingLine(wsRow{kind: wsRowPreset}, "Preset", string(w.draftCfg.Preset)))
		out = append(out, settingLine(wsRow{kind: wsRowDensity}, "Density", string(w.draftCfg.Density)))
		out = append(out, wsLayoutLine{line: ""})
		out = append(out, sectionHeading("Segments"))
		for _, r := range w.segmentRows() {
			if r.kind == wsRowField {
				vis := w.draftCfg.FieldVisible(r.fieldID)
				out = append(out, toggleLine(r, wsFieldLabels[r.fieldID], vis, 1, ""))
				continue
			}
			vis := w.draftCfg.SegmentVisible(r.segID)
			tag := w.segmentTag(r.segID, vis)
			out = append(out, toggleLine(r, wsSegmentLabels[r.segID], vis, 0, tag))
		}

	case tabSidebar:
		headingAdded := false
		for _, r := range rows {
			if r.kind == wsRowPreference {
				out = append(out, settingLine(r, wsPreferenceLabels[r.id], w.preferenceValue(r.id)))
			} else if r.kind == wsRowSidebarPanel {
				if !headingAdded {
					out = append(out, wsLayoutLine{line: ""})
					out = append(out, sectionHeading("Panels"))
					headingAdded = true
				}
				vis := w.draftCfg.PanelVisible(r.id)
				out = append(out, toggleLine(r, wsPanelTitle(r.id), vis, 0, ""))
			}
		}

	case tabRecap:
		configured := strings.TrimSpace(w.draftCfg.SessionRecapModel)
		for _, r := range rows {
			if r.kind == wsRowPreference {
				out = append(out, settingLine(r, wsPreferenceLabels[r.id], w.preferenceValue(r.id)))
			} else if r.kind == wsRowRecapModel {
				focused := isFocused(r)
				current := r.id == configured
				mark := st.dim("○")
				if current {
					mark = st.accent("◉")
				}
				lbl := r.id
				if lbl == "" {
					lbl = wsSessionModelLabel
				}
				out = append(out, wsLayoutLine{
					line:    marker(focused) + "   " + mark + " " + nameText(lbl, focused, !current),
					focused: focused,
				})
			}
		}
	}

	return out
}

func (w *SettingsWorkspaceOverlay) segmentTag(id SegmentID, visible bool) string {
	if id == SegmentPi {
		return "always first"
	}
	fields := segmentFields(id)
	if !visible || len(fields) == 0 {
		return ""
	}
	shown := 0
	for _, f := range fields {
		if w.draftCfg.FieldVisible(f) {
			shown++
		}
	}
	arrow := "▸"
	if w.openSegments[id] {
		arrow = "▾"
	}
	return fmt.Sprintf("%s %d of %d fields", arrow, shown, len(fields))
}

func (w *SettingsWorkspaceOverlay) preferenceValue(id string) string {
	switch id {
	case "gen-nerd":
		if w.draftCfg.NerdFont {
			return "Nerd Font"
		}
		return "Plain text"
	case "gen-footer":
		return wsOnOff(w.draftCfg.ShowFooter)
	case "gen-notify":
		return wsOnOff(w.draftCfg.CompletionNotifications)
	case "sb-startup":
		return wsOnOff(w.draftCfg.ShowSidebarOnStartup)
	case "sb-width":
		return fmt.Sprintf("%d cols", w.draftCfg.SidebarWidth)
	case "sb-style":
		return wsSidebarStyleLabel(w.draftCfg.SidebarStyle)
	case "sb-anchor":
		return wsSidebarAnchorLabel(w.draftCfg.SidebarAnchor)
	case "sb-reserve":
		return wsOnOff(w.draftCfg.ReserveSidebarToolRows)
	case "sb-tools":
		return wsOnOff(w.draftCfg.ShowSidebarToolNames)
	case "sb-prefill":
		return wsOnOff(w.draftCfg.PrefillEnabled)
	case "recap-enabled":
		return wsOnOff(w.draftCfg.SessionRecap)
	case "recap-model":
		if strings.TrimSpace(w.draftCfg.SessionRecapModel) == "" {
			return wsSessionModelLabel
		}
		return w.draftCfg.SessionRecapModel
	default:
		return ""
	}
}

func (w *SettingsWorkspaceOverlay) describeRow(r wsRow) string {
	switch r.kind {
	case wsRowPreference:
		return wsPreferenceDescriptions[r.id]
	case wsRowPreset:
		return "A starting layout for the status rail (editorial, minimal, classic)."
	case wsRowDensity:
		return "Compact uses shorter forms so more fits on one line."
	case wsRowSegment:
		desc := wsSegmentDescriptions[r.segID]
		if r.segID == SegmentPi {
			return desc + " Always first."
		}
		return desc
	case wsRowField:
		return wsFieldDescriptions[r.fieldID]
	case wsRowSidebarPanel:
		if r.id == "session" {
			return "Goal and status of this session. Turn on Session recap to summarize automatically."
		}
		return "Shown in the sidebar in this order."
	case wsRowRecapModel:
		if r.id == "" {
			return "Reuses the conversation's prompt cache; nothing leaves the current provider."
		}
		return "Gets a transcript excerpt without tool output."
	default:
		return ""
	}
}

func (w *SettingsWorkspaceOverlay) rowHints(r wsRow, hasSel bool) []wsKeyHint {
	if !hasSel {
		return nil
	}
	switch r.kind {
	case wsRowPreference:
		if r.id == "recap-model" {
			lbl := "choose"
			if w.recapModelsOpen {
				lbl = "close list"
			}
			return []wsKeyHint{{key: "enter", label: lbl, priority: 12}}
		}
		if r.id == "sb-width" {
			return []wsKeyHint{{key: "←→", label: "change", priority: 12}}
		}
		return []wsKeyHint{{key: "enter", label: "change", priority: 12}}
	case wsRowPreset, wsRowDensity:
		return []wsKeyHint{{key: "←→", label: "change", priority: 12}}
	case wsRowSegment:
		hints := []wsKeyHint{{key: "enter", label: "show/hide", priority: 12}}
		if w.canOpenFields(r.segID) {
			if w.openSegments[r.segID] {
				hints = append(hints, wsKeyHint{key: "←", label: "close fields", priority: 7})
			} else {
				hints = append(hints, wsKeyHint{key: "→", label: "fields", priority: 7})
			}
		}
		if r.segID != SegmentPi {
			hints = append(hints, wsKeyHint{key: "⇧↑↓", label: "move", priority: 5})
		}
		return hints
	case wsRowField:
		return []wsKeyHint{
			{key: "enter", label: "show/hide", priority: 12},
			{key: "←", label: "back", priority: 5},
		}
	case wsRowSidebarPanel:
		return []wsKeyHint{
			{key: "enter", label: "show/hide", priority: 12},
			{key: "⇧↑↓", label: "move", priority: 5},
		}
	case wsRowRecapModel:
		return []wsKeyHint{
			{key: "enter", label: "use", priority: 12},
			{key: "←", label: "back", priority: 5},
		}
	default:
		return nil
	}
}

func (w *SettingsWorkspaceOverlay) pageHints() []wsKeyHint {
	hints := []wsKeyHint{
		{key: "tab", label: "next page", priority: 11},
	}
	if w.tab == tabRail || w.tab == tabSidebar || w.isDirty() {
		prio := 6
		if w.isDirty() {
			prio = 9
		}
		hints = append(hints, wsKeyHint{key: "s", label: "save", priority: prio})
	}
	if w.tab == tabRail || w.tab == tabSidebar {
		hasUndo := len(w.undoStack) > 0
		prio := 2
		if hasUndo {
			prio = 5
		}
		hints = append(hints, wsKeyHint{key: "u", label: "undo", priority: prio, disabled: !hasUndo})
	}
	if w.tab == tabRail || w.isDirty() {
		prio := 1
		if w.isDirty() {
			prio = 4
		}
		hints = append(hints, wsKeyHint{key: "r", label: "revert", priority: prio, disabled: !w.isDirty()})
	}
	if w.tab == tabSidebar {
		hints = append(hints, wsKeyHint{key: "d", label: "reset", priority: 2})
	}
	hints = append(hints, wsKeyHint{key: "esc", label: "close", priority: 10})
	return hints
}

// ---------------------------------------------------------------------------
// Live Status Rail Preview Renderer
// ---------------------------------------------------------------------------

func renderLiveRailPreview(cfg Config, width int, st wsStyle) string {
	compact := cfg.Density == DensityCompact
	nerd := cfg.NerdFont
	sep := st.dim(" │ ")
	if nerd {
		sep = st.dim(" \ue0b1 ")
	}
	if compact {
		sep = st.dim(" ")
	}

	var parts []string
	for _, entry := range cfg.SegmentLayout {
		if !entry.Visible {
			continue
		}
		part := renderPreviewSegment(entry.ID, cfg, compact, nerd, st)
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return truncateVis(st.dim("(all segments hidden)"), width, "…")
	}
	return truncateVis(strings.Join(parts, sep), width, "…")
}

func renderPreviewSegment(id SegmentID, cfg Config, compact, nerd bool, st wsStyle) string {
	switch id {
	case SegmentPi:
		return st.accentBold("π")
	case SegmentBrand:
		if nerd {
			return st.accent("\ue795") + " " + st.muted("ATELIER")
		}
		return st.muted("ATELIER")
	case SegmentActivity:
		lbl := "CRAFTING..."
		if compact {
			lbl = "WORKING"
		}
		if nerd {
			return st.warn("● " + lbl)
		}
		return st.warn(lbl)
	case SegmentMetrics:
		var m []string
		if cfg.FieldVisible(FieldInput) {
			if nerd {
				m = append(m, st.muted("\uf019")+" "+st.primary("12.4k"))
			} else {
				m = append(m, st.muted("in")+" "+st.primary("12.4k"))
			}
		}
		if cfg.FieldVisible(FieldOutput) {
			if nerd {
				m = append(m, st.muted("\uf093")+" "+st.primary("3.2k"))
			} else {
				m = append(m, st.muted("out")+" "+st.primary("3.2k"))
			}
		}
		if cfg.FieldVisible(FieldCache) {
			if nerd {
				m = append(m, st.muted("\uf1c0")+" "+st.primary("72%"))
			} else {
				m = append(m, st.muted("cache")+" "+st.primary("72%"))
			}
		}
		if cfg.FieldVisible(FieldCost) {
			m = append(m, st.primary("$0.142"))
		}
		return strings.Join(m, " ")
	case SegmentPerformance:
		var p []string
		if cfg.FieldVisible(FieldTTFT) {
			if nerd {
				p = append(p, st.muted("\uf017")+" "+st.primary("680ms"))
			} else {
				p = append(p, st.muted("TTFT")+" "+st.primary("680ms"))
			}
		}
		if cfg.FieldVisible(FieldTPS) {
			if nerd {
				p = append(p, st.muted("\uf0e7")+" "+st.primary("54.0"))
			} else {
				p = append(p, st.muted("TPS")+" "+st.primary("54.0"))
			}
		}
		return strings.Join(p, " ")
	case SegmentContext:
		var c []string
		if nerd {
			c = append(c, st.muted("\uf2db")+" "+st.accent("25%"))
		} else {
			c = append(c, st.muted("ctx")+" "+st.accent("25%"))
		}
		if cfg.FieldVisible(FieldContextWindow) && !compact {
			c = append(c, st.dim("128k"))
		}
		if cfg.FieldVisible(FieldAutoCompact) {
			if nerd {
				c = append(c, st.dim("\uf021"))
			} else {
				c = append(c, st.dim("auto"))
			}
		}
		return strings.Join(c, " ")
	case SegmentModel:
		var m []string
		if cfg.FieldVisible(FieldModel) {
			if nerd {
				m = append(m, st.accent("\ueb08")+" "+st.accentBold("artisan-1"))
			} else {
				m = append(m, st.accentBold("artisan-1"))
			}
		}
		if cfg.FieldVisible(FieldThinking) {
			if nerd {
				m = append(m, st.accent("\uf0eb high"))
			} else if compact {
				m = append(m, st.accent("high"))
			} else {
				m = append(m, st.muted("think")+" "+st.accent("high"))
			}
		}
		return strings.Join(m, " ")
	case SegmentGit:
		var g []string
		if cfg.FieldVisible(FieldWorkspace) {
			if nerd {
				g = append(g, st.muted("\uf07b project"))
			} else {
				g = append(g, st.muted("project"))
			}
		}
		if cfg.FieldVisible(FieldBranch) {
			if nerd {
				g = append(g, st.accent("\uf418 feat/settings*"))
			} else if compact {
				g = append(g, st.accent("feat/settings*"))
			} else {
				g = append(g, st.muted("git")+" "+st.accent("feat/settings*"))
			}
		}
		return strings.Join(g, " ")
	case SegmentStatuses:
		return st.muted("SYNC")
	case SegmentMenu:
		key := cfg.Shortcut
		if key == "" {
			key = "f6"
		}
		if nerd {
			return st.muted("\uf013 " + key)
		}
		return st.dim("[" + key + "]")
	default:
		return ""
	}
}

// ---------------------------------------------------------------------------
// Layout & Chrome Helpers
// ---------------------------------------------------------------------------

func buildTopBorder(width int, titlePlain, titleStyled, statusStyled string, st wsStyle) string {
	outerInner := width - 2
	// ╭─ <title> ───...─── <status> ─╮
	statusPlainW := visWidth(statusStyled)
	rightWithStatus := " " + statusStyled + " "
	fill := width - 3 - visWidth(titlePlain) - 1 - (statusPlainW + 2) - 2
	if fill >= 1 {
		return st.border("╭─ ") + titleStyled + " " + st.border(strings.Repeat("─", fill)) + rightWithStatus + st.border("─╮")
	}
	fillNoStatus := width - 3 - visWidth(titlePlain) - 1 - 2
	if fillNoStatus >= 1 {
		return st.border("╭─ ") + titleStyled + " " + st.border(strings.Repeat("─", fillNoStatus)+"─╮")
	}
	return st.border("╭" + strings.Repeat("─", outerInner) + "╮")
}

func buildPreviewPanel(title, line string, width int, st wsStyle) []wsLayoutLine {
	if width < 4 {
		return []wsLayoutLine{{line: fitVis(line, width)}}
	}
	inner := width - 2
	heading := " " + title + " "
	rule := max(0, inner-1-visWidth(heading))
	return []wsLayoutLine{
		{line: st.dim("┌─") + st.muted(heading) + st.dim(strings.Repeat("─", rule)+"┐")},
		{line: st.dim("│") + fitVis(line, inner) + st.dim("│")},
		{line: st.dim("└" + strings.Repeat("─", inner) + "┘")},
	}
}

func renderKeyHintBar(rowHints, pageHints []wsKeyHint, width int, st wsStyle) string {
	row := slices.Clone(rowHints)
	page := slices.Clone(pageHints)

	hintW := func(h wsKeyHint) int {
		return visWidth(h.key) + 3 + visWidth(h.label)
	}
	groupW := func(g []wsKeyHint) int {
		total := 0
		for i, h := range g {
			if i > 0 {
				total += len(wsHintGap)
			}
			total += hintW(h)
		}
		return total
	}
	measure := func() int {
		gap := 0
		if len(row) > 0 && len(page) > 0 {
			gap = wsHintGroupGap
		}
		return groupW(row) + groupW(page) + gap
	}

	for len(row)+len(page) > 1 && measure() > width {
		inRow := true
		lowIdx := -1
		lowPrio := 1<<30 - 1
		for i, h := range row {
			if h.priority < lowPrio {
				lowPrio = h.priority
				lowIdx = i
				inRow = true
			}
		}
		for i, h := range page {
			if h.priority < lowPrio {
				lowPrio = h.priority
				lowIdx = i
				inRow = false
			}
		}
		if lowIdx < 0 {
			break
		}
		if inRow {
			row = append(row[:lowIdx], row[lowIdx+1:]...)
		} else {
			page = append(page[:lowIdx], page[lowIdx+1:]...)
		}
	}

	renderCap := func(h wsKeyHint) string {
		if h.disabled {
			return st.dim("[" + h.key + "] " + h.label)
		}
		return st.dim("[") + st.accentBold(h.key) + st.dim("] ") + st.muted(h.label)
	}

	var leftParts, rightParts []string
	for _, h := range row {
		leftParts = append(leftParts, renderCap(h))
	}
	for _, h := range page {
		rightParts = append(rightParts, renderCap(h))
	}
	left := strings.Join(leftParts, wsHintGap)
	right := strings.Join(rightParts, wsHintGap)
	minGap := 0
	if len(row) > 0 && len(page) > 0 {
		minGap = wsHintGroupGap
	}
	gap := max(minGap, width-groupW(row)-groupW(page))
	return truncateVis(left+strings.Repeat(" ", gap)+right, width, "")
}

func virtualizeLines(central []wsLayoutLine, rows, scrollOffset, width int, st wsStyle) ([]wsLayoutLine, int) {
	if len(central) <= rows {
		return central, 0
	}
	if rows <= 0 {
		return nil, 0
	}
	focused := 0
	for i, l := range central {
		if l.focused {
			focused = i
			break
		}
	}
	anchor := focused
	if rows >= 4 && focused > 0 && central[focused-1].heading {
		anchor = focused - 1
	}

	if rows == 1 {
		idx := min(focused, len(central)-1)
		return []wsLayoutLine{central[idx]}, idx
	}
	if rows == 2 {
		if focused <= 0 {
			rem := len(central) - 1
			return []wsLayoutLine{central[0], {line: fitVis(st.dim(fmt.Sprintf("  ↓ %d more", rem)), width)}}, 0
		}
		return []wsLayoutLine{{line: fitVis(st.dim(fmt.Sprintf("  ↑ %d more", focused)), width)}, central[focused]}, focused
	}

	topCap := rows - 1
	bottomOffset := len(central) - topCap
	midCap := rows - 2

	var offset int
	if focused < topCap {
		offset = 0
	} else if focused >= bottomOffset {
		offset = bottomOffset
	} else {
		maxMidOffset := len(central) - midCap - 1
		offset = clampInt(scrollOffset, 1, max(1, maxMidOffset))
		if anchor < offset {
			offset = anchor
		} else if focused >= offset+midCap {
			offset = focused - midCap + 1
		}
		offset = clampInt(offset, 1, max(1, maxMidOffset))
	}

	atTop := offset == 0
	atBottom := offset == bottomOffset
	bodyLen := rows
	if !atTop {
		bodyLen--
	}
	if !atBottom {
		bodyLen--
	}
	end := min(len(central), offset+bodyLen)

	out := make([]wsLayoutLine, 0, rows)
	if !atTop {
		out = append(out, wsLayoutLine{line: fitVis(st.dim(fmt.Sprintf("  ↑ %d more", offset)), width)})
	}
	out = append(out, central[offset:end]...)
	if !atBottom {
		rem := len(central) - end
		out = append(out, wsLayoutLine{line: fitVis(st.dim(fmt.Sprintf("  ↓ %d more", rem)), width)})
	}
	return out, offset
}

// ---------------------------------------------------------------------------
// Config Helpers & Atomic JSON Patch Persistence
// ---------------------------------------------------------------------------

func cloneConfig(cfg Config) Config {
	out := cfg
	out.SegmentLayout = cloneSegmentLayout(cfg.SegmentLayout)
	out.HiddenFooterFields = slices.Clone(cfg.HiddenFooterFields)
	out.SidebarPanelLayout = cloneSidebarPanelLayout(cfg.SidebarPanelLayout)
	out.PrefillViews = slices.Clone(cfg.PrefillViews)
	out.PrefillProviders = slices.Clone(cfg.PrefillProviders)
	return out
}

func cloneSegmentLayout(in []SegmentLayoutEntry) []SegmentLayoutEntry {
	out := make([]SegmentLayoutEntry, len(in))
	copy(out, in)
	return out
}

func cloneSidebarPanelLayout(in []SidebarPanelLayoutEntry) []SidebarPanelLayoutEntry {
	out := make([]SidebarPanelLayoutEntry, len(in))
	copy(out, in)
	return out
}

func segmentLayoutsEqual(a, b []SegmentLayoutEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sidebarPanelLayoutsEqual(a, b []SidebarPanelLayoutEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func segmentFields(id SegmentID) []FooterFieldID {
	switch id {
	case SegmentMetrics:
		return []FooterFieldID{FieldInput, FieldOutput, FieldCache, FieldCost}
	case SegmentPerformance:
		return []FooterFieldID{FieldTTFT, FieldTPS}
	case SegmentContext:
		return []FooterFieldID{FieldContextWindow, FieldAutoCompact}
	case SegmentModel:
		return []FooterFieldID{FieldModel, FieldThinking}
	case SegmentGit:
		return []FooterFieldID{FieldWorkspace, FieldBranch}
	default:
		return nil
	}
}

func toggleHiddenField(hidden []FooterFieldID, id FooterFieldID) []FooterFieldID {
	set := make(map[FooterFieldID]bool, len(hidden)+1)
	for _, f := range hidden {
		set[f] = true
	}
	if set[id] {
		delete(set, id)
	} else {
		set[id] = true
	}
	out := make([]FooterFieldID, 0, len(set))
	for _, f := range AllFooterFields {
		if set[f] {
			out = append(out, f)
		}
	}
	return out
}

func derivePresetIdentity(cfg Config) PresetName {
	for _, p := range []PresetName{PresetEditorial, PresetMinimal, PresetClassic} {
		tmpl := DefaultConfig()
		tmpl.ApplyPreset(p)
		if cfg.Density == tmpl.Density && segmentLayoutsEqual(cfg.SegmentLayout, tmpl.SegmentLayout) {
			return p
		}
	}
	return PresetCustom
}

func saveUserConfigPatch(path string, patch map[string]any) error {
	if path == "" {
		return nil
	}
	existing, err := readJSONMap(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			existing = make(map[string]any)
		} else {
			existing = make(map[string]any)
		}
	}
	if existing == nil {
		existing = make(map[string]any)
	}
	for k, v := range patch {
		existing[k] = v
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func wsPanelTitle(id string) string {
	if t, ok := wsSidebarPanelTitles[id]; ok {
		return t
	}
	return id
}

func wsOnOff(v bool) string {
	if v {
		return "On"
	}
	return "Off"
}

func wsSidebarStyleLabel(s SidebarStyle) string {
	if s == SidebarStyleMinimal {
		return "Minimal"
	}
	return "Framed"
}

func wsSidebarAnchorLabel(a SidebarAnchor) string {
	if a == SidebarAnchorBottom {
		return "Bottom"
	}
	return "Top"
}

// ---------------------------------------------------------------------------
// ANSI-Aware Styling, Width Measurement, and Safe Truncation
// ---------------------------------------------------------------------------

type wsStyle struct {
	color bool
}

func newWSStyle(color bool) wsStyle {
	return wsStyle{color: color}
}

func (s wsStyle) wrap(code, text string) string {
	if !s.color || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s wsStyle) border(t string) string     { return s.wrap("38;2;120;174;255", t) }
func (s wsStyle) accent(t string) string     { return s.wrap("38;2;120;174;255", t) }
func (s wsStyle) accentBold(t string) string { return s.wrap("1;38;2;120;174;255", t) }
func (s wsStyle) primary(t string) string    { return s.wrap("38;2;226;232;240", t) }
func (s wsStyle) muted(t string) string      { return s.wrap("38;2;154;163;176", t) }
func (s wsStyle) mutedBold(t string) string  { return s.wrap("1;38;2;154;163;176", t) }
func (s wsStyle) dim(t string) string        { return s.wrap("38;2;114;122;134", t) }
func (s wsStyle) warn(t string) string       { return s.wrap("38;2;245;189;88", t) }
func (s wsStyle) err(t string) string        { return s.wrap("38;2;248;113;113", t) }

func fitVis(s string, target int) string {
	if target <= 0 {
		return ""
	}
	w := visWidth(s)
	if w > target {
		return truncateVis(s, target, "")
	}
	if w == target {
		return s
	}
	return s + strings.Repeat(" ", target-w)
}

func visWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			i = skipANSISequence(s, i)
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		w += runeDisplayWidth(r)
	}
	return w
}

func truncateVis(s string, maxWidth int, ellipsis string) string {
	if maxWidth <= 0 {
		return ""
	}
	if visWidth(s) <= maxWidth {
		return s
	}
	ellW := visWidth(ellipsis)
	budget := maxWidth
	if ellW > 0 && ellW <= maxWidth {
		budget = maxWidth - ellW
	} else if ellW > maxWidth {
		ellipsis = ""
	}

	var b strings.Builder
	b.Grow(len(s))
	used := 0
	sawANSI := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			next := skipANSISequence(s, i)
			b.WriteString(s[i:next])
			sawANSI = true
			i = next
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		rw := runeDisplayWidth(r)
		if used+rw > budget {
			break
		}
		b.WriteString(s[i : i+sz])
		used += rw
		i += sz
	}
	if sawANSI {
		b.WriteString("\x1b[0m")
	}
	if ellipsis != "" && used+ellW <= maxWidth {
		b.WriteString(ellipsis)
	}
	return b.String()
}

func skipANSISequence(s string, i int) int {
	next := s[i+1]
	if next == '[' {
		j := i + 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}
		if j < len(s) {
			j++
		}
		return j
	}
	if next == ']' {
		j := i + 2
		for j < len(s) {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return j
	}
	if i+2 <= len(s) {
		return i + 2
	}
	return len(s)
}

func runeDisplayWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	// East Asian wide / fullwidth ranges.
	if (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0x303E) ||
		(r >= 0x3041 && r <= 0x33FF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE6F) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) {
		return 2
	}
	return 1
}
