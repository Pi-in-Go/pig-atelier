package piatelier

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

const (
	ConfigFileName      = "pi-atelier.json"
	DefaultSidebarWidth = 44
	MinSidebarWidth     = 28
	MaxSidebarWidth     = 72
	MinMainWidth        = 64
	MaxCurrencyDecimals = 6
)

type PresetName string

const (
	PresetEditorial PresetName = "editorial"
	PresetMinimal   PresetName = "minimal"
	PresetClassic   PresetName = "classic"
	PresetCustom    PresetName = "custom"
)

type Density string

const (
	DensityComfortable Density = "comfortable"
	DensityCompact     Density = "compact"
)

type SidebarStyle string

const (
	SidebarStyleFramed  SidebarStyle = "framed"
	SidebarStyleMinimal SidebarStyle = "minimal"
)

type SidebarMeters string

const (
	SidebarMetersClassic  SidebarMeters = "classic"
	SidebarMetersGradient SidebarMeters = "gradient"
)

type SidebarAnchor string

const (
	SidebarAnchorTop    SidebarAnchor = "top"
	SidebarAnchorBottom SidebarAnchor = "bottom"
)

type SidebarMode string

const (
	SidebarModeManual SidebarMode = "manual"
	SidebarModeAuto   SidebarMode = "auto"
)

type SegmentID string

const (
	SegmentPi          SegmentID = "pi"
	SegmentBrand       SegmentID = "brand"
	SegmentActivity    SegmentID = "activity"
	SegmentMetrics     SegmentID = "metrics"
	SegmentPerformance SegmentID = "performance"
	SegmentContext     SegmentID = "context"
	SegmentModel       SegmentID = "model"
	SegmentGit         SegmentID = "git"
	SegmentStatuses    SegmentID = "statuses"
	SegmentMenu        SegmentID = "menu"
)

var ProductSegmentOrder = []SegmentID{
	SegmentPi,
	SegmentBrand,
	SegmentActivity,
	SegmentMetrics,
	SegmentPerformance,
	SegmentContext,
	SegmentModel,
	SegmentGit,
	SegmentStatuses,
	SegmentMenu,
}

type FooterFieldID string

const (
	FieldInput         FooterFieldID = "input"
	FieldOutput        FooterFieldID = "output"
	FieldCache         FooterFieldID = "cache"
	FieldCost          FooterFieldID = "cost"
	FieldTTFT          FooterFieldID = "ttft"
	FieldTPS           FooterFieldID = "tps"
	FieldContextWindow FooterFieldID = "contextWindow"
	FieldAutoCompact   FooterFieldID = "autoCompact"
	FieldModel         FooterFieldID = "model"
	FieldThinking      FooterFieldID = "thinking"
	FieldWorkspace     FooterFieldID = "workspace"
	FieldBranch        FooterFieldID = "branch"
)

var AllFooterFields = []FooterFieldID{
	FieldInput, FieldOutput, FieldCache, FieldCost,
	FieldTTFT, FieldTPS,
	FieldContextWindow, FieldAutoCompact,
	FieldModel, FieldThinking,
	FieldWorkspace, FieldBranch,
}

type SegmentLayoutEntry struct {
	ID      SegmentID `json:"id"`
	Visible bool      `json:"visible"`
}

type SidebarPanelLayoutEntry struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
}

var BuiltinSidebarPanelIDs = []string{
	"session",
	"agent",
	"activity",
	"alerts",
	"todos",
	"context",
	"prefill",
	"workspace",
	"usage",
	"subagents",
	"tools",
}

// Config is the persisted pi-atelier.json configuration.
type Config struct {
	Preset                  PresetName                `json:"preset"`
	Density                 Density                   `json:"density"`
	SegmentLayout           []SegmentLayoutEntry      `json:"segmentLayout"`
	HiddenFooterFields      []FooterFieldID           `json:"hiddenFooterFields"`
	NerdFont                bool                      `json:"nerdFont"`
	Shortcut                string                    `json:"shortcut"`
	ResizeShortcut          string                    `json:"resizeShortcut"`
	ToggleShortcut          string                    `json:"toggleShortcut"`
	ContextWarning          int                       `json:"contextWarning"`
	ContextDanger           int                       `json:"contextDanger"`
	CurrencyDecimals        int                       `json:"currencyDecimals"`
	ShowSidebarToolNames    bool                      `json:"showSidebarToolNames"`
	ShowSidebarOnStartup    bool                      `json:"showSidebarOnStartup"`
	SidebarWidth            int                       `json:"sidebarWidth"`
	SidebarStyle            SidebarStyle              `json:"sidebarStyle"`
	SidebarMeters           SidebarMeters             `json:"sidebarMeters"`
	SidebarAnchor           SidebarAnchor             `json:"sidebarAnchor"`
	ReserveSidebarToolRows  bool                      `json:"reserveSidebarToolRows"`
	SidebarPanelLayout      []SidebarPanelLayoutEntry `json:"sidebarPanelLayout"`
	CompletionNotifications bool                      `json:"completionNotifications"`
	ShowFooter              bool                      `json:"showFooter"`
	PrefillEnabled          bool                      `json:"prefillEnabled"`
	PrefillViews            []string                  `json:"prefillViews"`
	PrefillProviders        []string                  `json:"prefillProviders"`
	SessionRecap            bool                      `json:"sessionRecap"`
	SessionRecapModel       string                    `json:"sessionRecapModel"`
}

// DefaultConfig returns the upstream v0.22.0+ (commit 6ebcd0279c) defaults,
// including response speed (performance segment) enabled by default in editorial.
func DefaultConfig() Config {
	cfg := Config{
		Preset:                  PresetEditorial,
		Density:                 DensityComfortable,
		SegmentLayout:           SegmentLayoutForPreset(PresetEditorial),
		HiddenFooterFields:      []FooterFieldID{},
		NerdFont:                false,
		Shortcut:                "f6",
		ResizeShortcut:          "ctrl+shift+r",
		ToggleShortcut:          "",
		ContextWarning:          70,
		ContextDanger:           90,
		CurrencyDecimals:        3,
		ShowSidebarToolNames:    false,
		ShowSidebarOnStartup:    true,
		SidebarWidth:            DefaultSidebarWidth,
		SidebarStyle:            SidebarStyleFramed,
		SidebarMeters:           SidebarMetersClassic,
		SidebarAnchor:           SidebarAnchorTop,
		ReserveSidebarToolRows:  false,
		SidebarPanelLayout:      DefaultSidebarPanelLayout(),
		CompletionNotifications: true,
		ShowFooter:              true,
		PrefillEnabled:          true,
		PrefillViews:            []string{"percent", "tokens", "eta", "rate"},
		PrefillProviders:        []string{"llama.cpp"},
		SessionRecap:            true,
		SessionRecapModel:       "",
	}
	return cfg
}

func DefaultSidebarPanelLayout() []SidebarPanelLayoutEntry {
	hidden := map[string]bool{
		"session": true,
		"agent":   true,
		"usage":   true,
		"tools":   true,
	}
	out := make([]SidebarPanelLayoutEntry, 0, len(BuiltinSidebarPanelIDs))
	for _, id := range BuiltinSidebarPanelIDs {
		out = append(out, SidebarPanelLayoutEntry{
			ID:      id,
			Visible: !hidden[id],
		})
	}
	return out
}

// SegmentLayoutForPreset returns the canonical segment visibility layout for a preset.
// Per upstream commit 6ebcd0279c, editorial enables "performance" (TTFT + TPS) by default.
func SegmentLayoutForPreset(preset PresetName) []SegmentLayoutEntry {
	var visible map[SegmentID]bool
	switch preset {
	case PresetMinimal:
		visible = map[SegmentID]bool{
			SegmentActivity: true,
			SegmentMetrics:  true,
			SegmentContext:  true,
			SegmentModel:    true,
			SegmentMenu:     true,
		}
	case PresetClassic:
		visible = map[SegmentID]bool{
			SegmentMetrics:  true,
			SegmentContext:  true,
			SegmentModel:    true,
			SegmentGit:      true,
			SegmentStatuses: true,
		}
	default: // editorial
		visible = map[SegmentID]bool{
			SegmentActivity:    true,
			SegmentMetrics:     true,
			SegmentPerformance: true,
			SegmentContext:     true,
			SegmentModel:       true,
			SegmentGit:         true,
			SegmentStatuses:    true,
			SegmentMenu:        true,
		}
	}
	out := make([]SegmentLayoutEntry, 0, len(ProductSegmentOrder))
	for _, id := range ProductSegmentOrder {
		out = append(out, SegmentLayoutEntry{ID: id, Visible: visible[id]})
	}
	return out
}

// ApplyPreset updates preset, density, and segment layout while preserving hiddenFooterFields.
func (c *Config) ApplyPreset(preset PresetName) {
	switch preset {
	case PresetMinimal:
		c.Preset = PresetMinimal
		c.Density = DensityCompact
		c.SegmentLayout = SegmentLayoutForPreset(PresetMinimal)
	case PresetClassic:
		c.Preset = PresetClassic
		c.Density = DensityComfortable
		c.SegmentLayout = SegmentLayoutForPreset(PresetClassic)
	default:
		c.Preset = PresetEditorial
		c.Density = DensityComfortable
		c.SegmentLayout = SegmentLayoutForPreset(PresetEditorial)
	}
}

func (c Config) SegmentVisible(id SegmentID) bool {
	for _, entry := range c.SegmentLayout {
		if entry.ID == id {
			return entry.Visible
		}
	}
	return false
}

func (c Config) FieldVisible(id FooterFieldID) bool {
	return !slices.Contains(c.HiddenFooterFields, id)
}

func (c Config) PanelVisible(id string) bool {
	for _, entry := range c.SidebarPanelLayout {
		if entry.ID == id {
			return entry.Visible
		}
	}
	return false
}

func (c *Config) SetPanelVisible(id string, visible bool) {
	for i := range c.SidebarPanelLayout {
		if c.SidebarPanelLayout[i].ID == id {
			c.SidebarPanelLayout[i].Visible = visible
			return
		}
	}
	c.SidebarPanelLayout = append(c.SidebarPanelLayout, SidebarPanelLayoutEntry{ID: id, Visible: visible})
}

// UserConfigPath resolves pi-atelier.json using sdk.AgentDir().
func UserConfigPath() (string, error) {
	dir, err := sdk.AgentDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ConfigFileName), nil
}

// LoadConfigFromPaths reads user config and optional trusted project config,
// returning normalized config and any non-fatal warnings.
func LoadConfigFromPaths(userPath, projectPath string, projectTrusted bool) (Config, []string) {
	cfg := DefaultConfig()
	var warnings []string

	if userPath != "" {
		if raw, err := readJSONMap(userPath); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("Could not read %s: %v", userPath, err))
			}
		} else if raw != nil {
			applyConfigMap(&cfg, raw, true, &warnings)
		}
	}

	if projectTrusted && projectPath != "" {
		if raw, err := readJSONMap(projectPath); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("Could not read %s: %v", projectPath, err))
			}
		} else if raw != nil {
			applyConfigMap(&cfg, raw, false, &warnings)
		}
	}

	normalizeConfig(&cfg)
	return cfg, warnings
}

func atomicWriteFile(path string, data []byte) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != "" {
		target = resolved
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pi-atelier-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// SaveConfig atomically writes cfg to path (creating parent directories if needed).
func SaveConfig(path string, cfg Config) error {
	if path == "" {
		return errors.New("config path is empty")
	}
	normalizeConfig(&cfg)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(path, data)
}

var configSaveMu sync.Mutex

// SaveUserConfigPatch atomically merges patch into the user config JSON file at
// userPath without overwriting unrelated keys or baking project-layer overrides
// into the user file.
func SaveUserConfigPatch(userPath string, patch map[string]any) error {
	if userPath == "" {
		return errors.New("config path is empty")
	}
	configSaveMu.Lock()
	defer configSaveMu.Unlock()

	current := make(map[string]any)
	if raw, err := readJSONMap(userPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if raw != nil {
		current = raw
	}
	for k, v := range patch {
		current[k] = v
	}
	data, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(userPath, data)
}

func readJSONMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

var userOnlyKeys = map[string]bool{
	"showSidebarOnStartup":    true,
	"sidebarWidth":            true,
	"sidebarStyle":            true,
	"sidebarMeters":           true,
	"sidebarAnchor":           true,
	"reserveSidebarToolRows":  true,
	"completionNotifications": true,
	"nerdFont":                true,
	"showFooter":              true,
	"prefillProviders":        true,
	"sessionRecap":            true,
	"sessionRecapModel":       true,
}

func applyConfigMap(cfg *Config, raw map[string]any, allowUserOnly bool, warnings *[]string) {
	allowed := func(key string) bool {
		if allowUserOnly {
			return true
		}
		return !userOnlyKeys[key]
	}

	if v, ok := raw["preset"].(string); ok {
		switch PresetName(v) {
		case PresetEditorial, PresetMinimal, PresetClassic:
			cfg.ApplyPreset(PresetName(v))
		case PresetCustom:
			cfg.Preset = PresetCustom
		default:
			*warnings = append(*warnings, fmt.Sprintf("Unknown preset: %s", v))
		}
	}
	if v, ok := raw["density"].(string); ok {
		switch Density(v) {
		case DensityComfortable, DensityCompact:
			cfg.Density = Density(v)
		default:
			*warnings = append(*warnings, fmt.Sprintf("Unknown density: %s", v))
		}
	}
	if v, ok := raw["segmentLayout"].([]any); ok {
		if parsed := parseSegmentLayout(v, warnings); len(parsed) > 0 {
			cfg.SegmentLayout = parsed
		}
	}
	if v, ok := raw["hiddenFooterFields"].([]any); ok {
		cfg.HiddenFooterFields = parseHiddenFooterFields(v, warnings)
	}
	if allowed("nerdFont") {
		if v, ok := raw["nerdFont"].(bool); ok {
			cfg.NerdFont = v
		}
	}
	if v, ok := raw["shortcut"].(string); ok && strings.TrimSpace(v) != "" {
		cfg.Shortcut = strings.TrimSpace(v)
	}
	if v, ok := raw["resizeShortcut"].(string); ok && strings.TrimSpace(v) != "" {
		cfg.ResizeShortcut = strings.TrimSpace(v)
	}
	if v, ok := raw["toggleShortcut"].(string); ok {
		cfg.ToggleShortcut = strings.TrimSpace(v)
	}
	if v, ok := asInt(raw["contextWarning"]); ok {
		cfg.ContextWarning = clampInt(v, 1, 99)
	}
	if v, ok := asInt(raw["contextDanger"]); ok {
		cfg.ContextDanger = clampInt(v, 1, 100)
	}
	if v, ok := asInt(raw["currencyDecimals"]); ok {
		cfg.CurrencyDecimals = clampInt(v, 0, MaxCurrencyDecimals)
	}
	if v, ok := raw["showSidebarToolNames"].(bool); ok {
		cfg.ShowSidebarToolNames = v
	}
	if allowed("showSidebarOnStartup") {
		if v, ok := raw["showSidebarOnStartup"].(bool); ok {
			cfg.ShowSidebarOnStartup = v
		}
	}
	if allowed("sidebarWidth") {
		if v, ok := asInt(raw["sidebarWidth"]); ok {
			cfg.SidebarWidth = clampInt(v, MinSidebarWidth, MaxSidebarWidth)
		}
	}
	if allowed("sidebarStyle") {
		if v, ok := raw["sidebarStyle"].(string); ok {
			switch SidebarStyle(v) {
			case SidebarStyleFramed, SidebarStyleMinimal:
				cfg.SidebarStyle = SidebarStyle(v)
			default:
				*warnings = append(*warnings, fmt.Sprintf("Unknown sidebarStyle: %s", v))
			}
		}
	}
	if allowed("sidebarMeters") {
		if v, ok := raw["sidebarMeters"].(string); ok {
			switch SidebarMeters(v) {
			case SidebarMetersClassic, SidebarMetersGradient:
				cfg.SidebarMeters = SidebarMeters(v)
			default:
				*warnings = append(*warnings, fmt.Sprintf("Unknown sidebarMeters: %s", v))
			}
		}
	}
	if allowed("sidebarAnchor") {
		if v, ok := raw["sidebarAnchor"].(string); ok {
			switch SidebarAnchor(v) {
			case SidebarAnchorTop, SidebarAnchorBottom:
				cfg.SidebarAnchor = SidebarAnchor(v)
			default:
				*warnings = append(*warnings, fmt.Sprintf("Unknown sidebarAnchor: %s", v))
			}
		}
	}
	if allowed("reserveSidebarToolRows") {
		if v, ok := raw["reserveSidebarToolRows"].(bool); ok {
			cfg.ReserveSidebarToolRows = v
		}
	}
	if allowUserOnly {
		if v, ok := raw["sidebarPanelLayout"].([]any); ok {
			if parsed := parseSidebarPanelLayout(v, warnings); len(parsed) > 0 {
				cfg.SidebarPanelLayout = parsed
			}
		}
	}
	if allowed("completionNotifications") {
		if v, ok := raw["completionNotifications"].(bool); ok {
			cfg.CompletionNotifications = v
		}
	}
	if allowed("showFooter") {
		if v, ok := raw["showFooter"].(bool); ok {
			cfg.ShowFooter = v
		}
	}
	if v, ok := raw["prefillEnabled"].(bool); ok {
		cfg.PrefillEnabled = v
	}
	if v, ok := raw["prefillViews"].([]any); ok {
		views := parseStringSlice(v)
		if len(views) > 0 {
			cfg.PrefillViews = views
		}
	}
	if allowed("prefillProviders") {
		if v, ok := raw["prefillProviders"].([]any); ok {
			cfg.PrefillProviders = parseStringSlice(v)
		}
	}
	if allowed("sessionRecap") {
		if v, ok := raw["sessionRecap"].(bool); ok {
			cfg.SessionRecap = v
		}
	}
	if allowed("sessionRecapModel") {
		if v, ok := raw["sessionRecapModel"].(string); ok {
			cfg.SessionRecapModel = strings.TrimSpace(v)
		}
	}
}

func normalizeConfig(cfg *Config) {
	if cfg.ContextDanger < cfg.ContextWarning {
		cfg.ContextDanger = cfg.ContextWarning
	}
	cfg.SidebarWidth = clampInt(cfg.SidebarWidth, MinSidebarWidth, MaxSidebarWidth)
	cfg.CurrencyDecimals = clampInt(cfg.CurrencyDecimals, 0, MaxCurrencyDecimals)
	if cfg.SidebarStyle != SidebarStyleFramed && cfg.SidebarStyle != SidebarStyleMinimal {
		cfg.SidebarStyle = SidebarStyleFramed
	}
	if cfg.SidebarMeters != SidebarMetersClassic && cfg.SidebarMeters != SidebarMetersGradient {
		cfg.SidebarMeters = SidebarMetersClassic
	}
	if cfg.SidebarAnchor != SidebarAnchorTop && cfg.SidebarAnchor != SidebarAnchorBottom {
		cfg.SidebarAnchor = SidebarAnchorTop
	}
	if cfg.Density != DensityComfortable && cfg.Density != DensityCompact {
		cfg.Density = DensityComfortable
	}
	if len(cfg.SegmentLayout) == 0 {
		cfg.SegmentLayout = SegmentLayoutForPreset(PresetEditorial)
	}
	if len(cfg.SidebarPanelLayout) == 0 {
		cfg.SidebarPanelLayout = DefaultSidebarPanelLayout()
	}
	if cfg.HiddenFooterFields == nil {
		cfg.HiddenFooterFields = []FooterFieldID{}
	}
}

func parseSegmentLayout(items []any, warnings *[]string) []SegmentLayoutEntry {
	seen := make(map[SegmentID]bool)
	var out []SegmentLayoutEntry
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			*warnings = append(*warnings, "Ignoring malformed segmentLayout entry")
			continue
		}
		idStr, _ := m["id"].(string)
		id := SegmentID(idStr)
		if !slices.Contains(ProductSegmentOrder, id) {
			*warnings = append(*warnings, fmt.Sprintf("Unknown segmentLayout segment: %s", idStr))
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		vis, _ := m["visible"].(bool)
		out = append(out, SegmentLayoutEntry{ID: id, Visible: vis})
	}
	for _, id := range ProductSegmentOrder {
		if !seen[id] {
			out = append(out, SegmentLayoutEntry{ID: id, Visible: false})
		}
	}
	return out
}

func parseSidebarPanelLayout(items []any, warnings *[]string) []SidebarPanelLayoutEntry {
	seen := make(map[string]bool)
	var out []SidebarPanelLayoutEntry
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			*warnings = append(*warnings, "Ignoring malformed sidebarPanelLayout entry")
			continue
		}
		id, _ := m["id"].(string)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		vis, _ := m["visible"].(bool)
		out = append(out, SidebarPanelLayoutEntry{ID: id, Visible: vis})
	}
	for _, id := range BuiltinSidebarPanelIDs {
		if !seen[id] {
			out = append(out, SidebarPanelLayoutEntry{ID: id, Visible: id != "session" && id != "agent" && id != "usage" && id != "tools"})
		}
	}
	return out
}

func parseHiddenFooterFields(items []any, warnings *[]string) []FooterFieldID {
	hidden := make(map[FooterFieldID]bool)
	for _, raw := range items {
		s, ok := raw.(string)
		if !ok {
			*warnings = append(*warnings, "hiddenFooterFields entry must be a string")
			continue
		}
		fid := FooterFieldID(s)
		if slices.Contains(AllFooterFields, fid) {
			hidden[fid] = true
		} else {
			*warnings = append(*warnings, fmt.Sprintf("Unknown hiddenFooterFields entry: %s", s))
		}
	}
	out := make([]FooterFieldID, 0, len(hidden))
	for _, fid := range AllFooterFields {
		if hidden[fid] {
			out = append(out, fid)
		}
	}
	return out
}

func parseStringSlice(items []any) []string {
	out := make([]string, 0, len(items))
	for _, raw := range items {
		if s, ok := raw.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}
