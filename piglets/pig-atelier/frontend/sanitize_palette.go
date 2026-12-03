package frontend

import (
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

type rgb struct {
	r, g, b uint8
}

type role string

const (
	roleAccent     role = "accent"
	rolePrimary    role = "primary"
	roleMuted      role = "muted"
	roleDim        role = "dim"
	roleReady      role = "ready"
	roleWorking    role = "working"
	roleInput      role = "input"
	roleOutput     role = "output"
	roleCache      role = "cache"
	roleCost       role = "cost"
	roleContext    role = "context"
	roleMenu       role = "menu"
	roleSuccess    role = "success"
	roleCaution    role = "caution"
	roleWarning    role = "warning"
	roleError      role = "error"
	roleChartPink  role = "chartPink"
	roleChartGreen role = "chartGreen"
	roleChartGold  role = "chartGold"
)

// Upstream Pi Atelier truecolor palette (src/palette.ts).
var paletteRGB = map[role]rgb{
	roleAccent:     {177, 140, 255},
	rolePrimary:    {212, 212, 212},
	roleMuted:      {128, 128, 128},
	roleDim:        {102, 102, 102},
	roleReady:      {110, 168, 254},
	roleWorking:    {255, 159, 67},
	roleInput:      {110, 168, 254},
	roleOutput:     {177, 140, 255},
	roleCache:      {125, 211, 252},
	roleCost:       {255, 159, 67},
	roleContext:    {110, 168, 254},
	roleMenu:       {177, 140, 255},
	roleSuccess:    {74, 222, 128},
	roleCaution:    {234, 200, 110},
	roleWarning:    {255, 159, 67},
	roleError:      {255, 93, 115},
	roleChartPink:  {244, 114, 182},
	roleChartGreen: {74, 222, 128},
	roleChartGold:  {234, 200, 110},
}

func noColorEnabled() bool {
	return os.Getenv("NO_COLOR") != ""
}

var tintBase = rgb{92, 96, 102}

func paint(r role, text string) string {
	if noColorEnabled() {
		return text
	}
	c, ok := paletteRGB[r]
	if !ok {
		c = paletteRGB[rolePrimary]
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[39m", c.r, c.g, c.b, text)
}

func paintBold(r role, text string) string {
	if noColorEnabled() {
		return "\x1b[1m" + text + "\x1b[22m"
	}
	c, ok := paletteRGB[r]
	if !ok {
		c = paletteRGB[rolePrimary]
	}
	return fmt.Sprintf("\x1b[1;38;2;%d;%d;%dm%s\x1b[22;39m", c.r, c.g, c.b, text)
}

func paintTint(r role, text string, strength float64) string {
	if noColorEnabled() {
		return text
	}
	c, ok := paletteRGB[r]
	if !ok {
		c = tintBase
	}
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
		mix(tintBase.r, c.r),
		mix(tintBase.g, c.g),
		mix(tintBase.b, c.b),
		text,
	)
}

// SanitizeTerminalText strips ESC sequences, C0/C1 control bytes, tabs, and
// carriage returns so untrusted tool output, sidebar cells, status rail text,
// and editor content can never inject terminal escapes or break row alignment.
func SanitizeTerminalText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
			i = skipEscapeSeq(s, i)
			continue
		}
		// UTF-8 C1 control characters (U+0080..U+009F) start with 0xC2 0x80..0x9F.
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size
		if r == '\t' {
			b.WriteString("  ")
			continue
		}
		if r == '\r' || r == '\n' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// SanitizeHostSGR preserves valid ANSI SGR sequences (\x1b[...m) emitted by the
// PiG host (e.g. startup [Context]/[Skills] lines and custom overlay components)
// while stripping non-SGR escape sequences (OSC/DCS/cursor moves) and C0/C1
// control bytes so host-styled text is never corrupted or clipped.
func SanitizeHostSGR(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if i+1 < len(s) && s[i+1] == '[' {
				j := i + 2
				for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == ';' || s[j] == ':') {
					j++
				}
				if j < len(s) && s[j] == 'm' {
					b.WriteString(s[i : j+1])
					i = j + 1
					continue
				}
			}
			i = skipEscapeSeq(s, i)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size
		if r == '\t' {
			b.WriteString("    ")
			continue
		}
		if r == '\r' || r == '\n' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func paintBg(r, g, b uint8, text string) string {
	if noColorEnabled() {
		return text
	}
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm%s\x1b[49m", r, g, b, text)
}

func paintFgBg(fg, bg rgb, text string) string {
	if noColorEnabled() {
		return text
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m", fg.r, fg.g, fg.b, bg.r, bg.g, bg.b, text)
}
func skipEscapeSeq(s string, i int) int {
	if i+1 >= len(s) {
		return len(s)
	}
	next := s[i+1]
	switch next {
	case '[': // CSI
		i += 2
		for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
			i++
		}
		if i < len(s) {
			i++
		}
		return i
	case ']': // OSC
		i += 2
		for i < len(s) {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
			i++
		}
		return len(s)
	case 'P', '^', '_': // DCS, PM, APC
		i += 2
		for i < len(s) {
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
			i++
		}
		return len(s)
	default:
		return i + 2
	}
}

// visibleWidth returns the approximate display cell width ignoring ANSI SGR codes.
func visibleWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i = skipEscapeSeq(s, i)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		w += runeCellWidth(r)
	}
	return w
}

func runeCellWidth(r rune) int {
	// CJK / fullwidth ranges.
	if (r >= 0x1100 && r <= 0x115f) ||
		(r >= 0x2e80 && r <= 0x9fff) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) {
		return 2
	}
	return 1
}

// truncateANSI truncates an ANSI-styled string to at most maxCols visible cells
// and appends a reset if truncated.
func truncateANSI(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	w := 0
	inANSI := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			end := skipEscapeSeq(s, i)
			b.WriteString(s[i:end])
			inANSI = true
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		cw := runeCellWidth(r)
		if w+cw > maxCols {
			break
		}
		b.WriteRune(r)
		w += cw
		i += size
	}
	if inANSI {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// padRightANSI truncates or pads an ANSI string to exact visible cell width.
func padRightANSI(s string, width int) string {
	if width <= 0 {
		return ""
	}
	t := truncateANSI(s, width)
	vw := visibleWidth(t)
	if vw < width {
		return t + strings.Repeat(" ", width-vw)
	}
	return t
}

func truncatePlain(s string, maxCols int) string {
	s = SanitizeTerminalText(s)
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		cw := runeCellWidth(r)
		if w+cw > maxCols-1 {
			break
		}
		b.WriteRune(r)
		w += cw
	}
	b.WriteRune('…')
	return b.String()
}

func splitRowANSI(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	if right == "" {
		return padRightANSI(left, width)
	}
	rw := visibleWidth(right)
	if rw+1 >= width {
		return padRightANSI(right, width)
	}
	lwBudget := width - rw - 1
	fittedLeft := truncateANSI(left, lwBudget)
	gap := width - visibleWidth(fittedLeft) - rw
	if gap < 1 {
		gap = 1
	}
	return fittedLeft + strings.Repeat(" ", gap) + right
}

// wrapANSI wraps an ANSI-styled string to at most maxWidth visible cells per
// line while preserving active SGR sequences across wrapped line breaks.
func wrapANSI(s string, maxWidth int) []string {
	if maxWidth <= 1 || visibleWidth(s) <= maxWidth {
		return []string{s}
	}
	var out []string
	var cur strings.Builder
	var activeSGR strings.Builder
	curW := 0

	flush := func() {
		if activeSGR.Len() > 0 {
			cur.WriteString("\x1b[0m")
		}
		out = append(out, cur.String())
		cur.Reset()
		if activeSGR.Len() > 0 {
			cur.WriteString(activeSGR.String())
		}
		curW = 0
	}

	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			end := skipEscapeSeq(s, i)
			seq := s[i:end]
			cur.WriteString(seq)
			if len(seq) >= 3 && seq[1] == '[' && seq[len(seq)-1] == 'm' {
				if seq == "\x1b[0m" || seq == "\x1b[m" {
					activeSGR.Reset()
				} else {
					activeSGR.WriteString(seq)
				}
			}
			i = end
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		cw := runeCellWidth(r)
		if curW+cw > maxWidth && curW > 0 {
			flush()
		}
		cur.WriteRune(r)
		curW += cw
		i += size
	}
	if cur.Len() > 0 || len(out) == 0 {
		if activeSGR.Len() > 0 {
			cur.WriteString("\x1b[0m")
		}
		out = append(out, cur.String())
	}
	return out
}
