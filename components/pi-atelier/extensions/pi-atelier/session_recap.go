package piatelier

import "strings"

const (
	SessionGoalEntry  = "pi-atelier:goal"
	SessionRecapEntry = "pi-atelier:recap"
	maxSessionText    = 160
)

type SessionRecap struct {
	Goal           string  `json:"goal,omitempty"`
	GoalSource     string  `json:"goalSource,omitempty"`
	Status         string  `json:"status,omitempty"`
	StatusSource   string  `json:"statusSource,omitempty"`
	Model          string  `json:"model,omitempty"`
	Cost           float64 `json:"cost,omitempty"`
	Subscription   bool    `json:"subscription,omitempty"`
	LastRunAtMs    int64   `json:"lastRunAtMs,omitempty"`
	AutoRegenerate bool    `json:"autoRegenerate,omitempty"`
	Summarizing    bool    `json:"summarizing,omitempty"`
}

func NormalizeGoal(raw string) string {
	clean := SanitizeInline(raw)
	if clean == "" {
		return ""
	}
	return TruncateRunes(clean, maxSessionText)
}

// ExtractReplyStatus extracts the first informative sentence from an assistant reply
// as a fallback status when no model recap or in-progress todo is present.
func ExtractReplyStatus(reply string) string {
	for _, line := range strings.Split(reply, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "```") {
			continue
		}
		clean := SanitizeInline(trimmed)
		lower := strings.ToLower(strings.TrimRight(clean, ".!"))
		if clean == "" || lower == "done" || lower == "ok" || lower == "sure" {
			continue
		}
		return TruncateRunes(clean, maxSessionText)
	}
	return ""
}

// EffectiveStatus returns the active in-progress TODO text when one exists,
// falling back to the stored session recap status.
func (r SessionRecap) EffectiveStatus(todos []NormalizedTodo) (text, source string) {
	for _, td := range todos {
		if td.Status == TodoInProgress && td.Text != "" {
			return td.Text, "todo"
		}
	}
	return r.Status, r.StatusSource
}
