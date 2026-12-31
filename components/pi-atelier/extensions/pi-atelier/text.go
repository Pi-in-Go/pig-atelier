package piatelier

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

const placeholderText = "--"

// SanitizeInline collapses control characters, ANSI escape sequences, tabs,
// carriage returns, and newlines into single spaces and trims outer space.
func SanitizeInline(s string) string {
	if s == "" {
		return ""
	}
	// Fast path: already printable ASCII with no leading/trailing or repeated spaces.
	if s[0] != ' ' && s[len(s)-1] != ' ' {
		clean := true
		prevSpace := false
		for i := range len(s) {
			c := s[i]
			if c < 0x20 || c > 0x7e {
				clean = false
				break
			}
			if c == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else {
				prevSpace = false
			}
		}
		if clean {
			return s
		}
	}
	stripped := stripANSI(s)
	var b strings.Builder
	b.Grow(len(stripped))
	lastSpace := false
	for _, r := range stripped {
		if r == '\t' || r == '\r' || r == '\n' || unicode.IsControl(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if r == ' ' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			next := s[i+1]
			if next == '[' {
				i += 2
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
				if i < len(s) {
					i++
				}
				continue
			}
			if next == ']' {
				i += 2
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
				continue
			}
			i += 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// TruncateRunes truncates s to at most maxRunes runes, appending an ellipsis
// when truncated.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if len(s) <= maxRunes {
		return s
	}
	ascii := true
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		if maxRunes == 1 {
			return "…"
		}
		return s[:maxRunes-1] + "…"
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

// FormatTokens formats a token count compactly (e.g. 950, 12.4k, 1.2M).
func FormatTokens(n int) string {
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
		v := float64(n) / 1_000_000.0
		return fmt.Sprintf("%.2fM", v)
	}
}

// FormatDuration formats milliseconds as <1s, 12s, 3m 04s, or 1h 05m.
func FormatDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSeconds := ms / 1000
	if totalSeconds < 1 {
		return "<1s"
	}
	if totalSeconds < 60 {
		return fmt.Sprintf("%ds", totalSeconds)
	}
	minutes := totalSeconds / 60
	seconds := totalSeconds % 60
	if minutes < 60 {
		return fmt.Sprintf("%dm %02ds", minutes, seconds)
	}
	hours := minutes / 60
	remMin := minutes % 60
	return fmt.Sprintf("%dh %02dm", hours, remMin)
}

// FormatTTFT formats time-to-first-token milliseconds.
func FormatTTFT(ms float64) string {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 {
		return placeholderText
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", int(math.Round(ms)))
	}
	return fmt.Sprintf("%.1fs", ms/1000.0)
}

// FormatTPS formats output tokens/sec.
func FormatTPS(tps float64, estimated bool) string {
	if math.IsNaN(tps) || math.IsInf(tps, 0) || tps < 0 {
		return placeholderText
	}
	prefix := ""
	if estimated {
		prefix = "~"
	}
	return fmt.Sprintf("%s%.1f", prefix, tps)
}

// FormatCost formats USD cost with bounded decimal places.
func FormatCost(cost float64, decimals int, subscription bool) string {
	if decimals < 0 {
		decimals = 0
	}
	if decimals > MaxCurrencyDecimals {
		decimals = MaxCurrencyDecimals
	}
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return "$" + placeholderText
	}
	out := fmt.Sprintf("$%.*f", decimals, cost)
	if subscription {
		return out + " (sub)"
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
