package frontend

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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

var (
	noColorState atomic.Int32 // 0 = unset (fallback to os.Getenv), 1 = false, 2 = true
	noMouseOnce  sync.Once
	noMouseVal   bool
)

func setNoColor(enabled bool) {
	if enabled {
		noColorState.Store(2)
	} else {
		noColorState.Store(1)
	}
}

func noColorEnabled() bool {
	switch noColorState.Load() {
	case 2:
		return true
	case 1:
		return false
	default:
		return os.Getenv("NO_COLOR") != ""
	}
}

// stripColorSGR removes color-setting SGR parameters (30-39, 40-49, 90-97,
// 100-107, 38;... / 48;... / 58;...) from an ANSI SGR sequence while keeping
// non-color attributes (e.g. reset 0, bold 1, dim 2, italic 3, underline 4,
// inverse 7, 22-27) intact. If no parameters remain, it returns "".
func stripColorSGR(seq string) string {
	if len(seq) < 3 || seq[0] != 0x1b || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return ""
	}
	inner := seq[2 : len(seq)-1]
	if inner == "" {
		return seq
	}
	parts := strings.Split(inner, ";")
	kept := make([]string, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if p == "" {
			kept = append(kept, p)
			continue
		}
		// Colon-separated extended color subparameters like 38:2:... / 48:5:... / 58:...
		if colon := strings.IndexByte(p, ':'); colon >= 0 {
			head := p[:colon]
			if head == "38" || head == "48" || head == "58" {
				continue
			}
			kept = append(kept, p)
			continue
		}
		n := 0
		valid := true
		for k := range len(p) {
			if p[k] < '0' || p[k] > '9' {
				valid = false
				break
			}
			n = n*10 + int(p[k]-'0')
		}
		if !valid {
			continue
		}
		switch {
		case n == 38 || n == 48 || n == 58:
			// Extended foreground/background/underline color:
			// 38;5;N (skip 2) or 38;2;R;G;B (skip 4)
			if i+1 < len(parts) {
				switch parts[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				default:
					i++
				}
			}
		case (n >= 30 && n <= 39) || (n >= 40 && n <= 49) || (n >= 90 && n <= 97) || (n >= 100 && n <= 107) || n == 59:
			// Standard/bright/default FG/BG/underline color: drop.
		default:
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(kept, ";") + "m"
}
func noMouseEnabled() bool {
	noMouseOnce.Do(func() {
		noMouseVal = os.Getenv("PIG_ATELIER_NO_MOUSE") == "1"
	})
	return noMouseVal
}

var tintBase = rgb{92, 96, 102}

func rgbPrefix(c rgb) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", c.r, c.g, c.b)
}

func mixTint(base, color rgb, strength float64) rgb {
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
	return rgb{
		r: mix(base.r, color.r),
		g: mix(base.g, color.g),
		b: mix(base.b, color.b),
	}
}

var (
	tintBasePrefix  = rgbPrefix(tintBase)
	palettePrefixes = func() map[role]string {
		m := make(map[role]string, len(paletteRGB))
		for r, c := range paletteRGB {
			m[r] = rgbPrefix(c)
		}
		return m
	}()
	boldPrefixes = func() map[role]string {
		m := make(map[role]string, len(paletteRGB))
		for r, c := range paletteRGB {
			m[r] = fmt.Sprintf("\x1b[1;38;2;%d;%d;%dm", c.r, c.g, c.b)
		}
		return m
	}()
	tintDefaultPrefixes = func() map[role]string {
		m := make(map[role]string, len(paletteRGB))
		for r, c := range paletteRGB {
			m[r] = rgbPrefix(mixTint(tintBase, c, 0.4))
		}
		return m
	}()
)

func paint(r role, text string) string {
	if noColorEnabled() {
		return text
	}
	prefix, ok := palettePrefixes[r]
	if !ok {
		prefix = palettePrefixes[rolePrimary]
	}
	return prefix + text + "\x1b[39m"
}

func paintBold(r role, text string) string {
	if noColorEnabled() {
		return "\x1b[1m" + text + "\x1b[22m"
	}
	prefix, ok := boldPrefixes[r]
	if !ok {
		prefix = boldPrefixes[rolePrimary]
	}
	return prefix + text + "\x1b[22;39m"
}

func paintTint(r role, text string, strength float64) string {
	if noColorEnabled() {
		return text
	}
	c, ok := paletteRGB[r]
	if !ok {
		return tintBasePrefix + text + "\x1b[39m"
	}
	if strength == 0 {
		return tintBasePrefix + text + "\x1b[39m"
	}
	if strength == 0.4 {
		return tintDefaultPrefixes[r] + text + "\x1b[39m"
	}
	return rgbPrefix(mixTint(tintBase, c, strength)) + text + "\x1b[39m"
}

func isPlainPrintableASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// SanitizeTerminalText strips ESC sequences, C0/C1 control bytes, tabs, and
// carriage returns so untrusted tool output, sidebar cells, status rail text,
// and editor content can never inject terminal escapes or break row alignment.
func SanitizeTerminalText(s string) string {
	if s == "" {
		return ""
	}
	if isPlainPrintableASCII(s) {
		return s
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
	if isPlainPrintableASCII(s) {
		return s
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
					seq := s[i : j+1]
					if noColorEnabled() {
						seq = stripColorSGR(seq)
					}
					b.WriteString(seq)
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
	if r >= 0x20 && r < 0x7f {
		return 1
	}
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
		return 0
	}
	// Zero-width combining marks, format controls, ZWJ, and variation selectors.
	if r == 0x200D ||
		(r >= 0xFE00 && r <= 0xFE0F) ||
		(r >= 0xE0100 && r <= 0xE01EF) ||
		unicode.Is(unicode.Mn, r) ||
		unicode.Is(unicode.Me, r) ||
		unicode.Is(unicode.Cf, r) {
		return 0
	}
	// East Asian Wide/Fullwidth and Emoji_Presentation BMP/SMP symbols.
	if (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x231A && r <= 0x231B) ||
		(r >= 0x2329 && r <= 0x232A) ||
		(r >= 0x23E9 && r <= 0x23F3) ||
		(r >= 0x23F8 && r <= 0x23FA) ||
		(r >= 0x25FD && r <= 0x25FE) ||
		isBMPEmojiPresentation(r) ||
		(r >= 0x2B1B && r <= 0x2B1C) ||
		r == 0x2B50 || r == 0x2B55 ||
		(r >= 0x2E80 && r <= 0x303E) ||
		(r >= 0x3040 && r <= 0xA4CF) ||
		(r >= 0xA960 && r <= 0xA97C) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE19) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F000 && r <= 0x1FAFF) ||
		(r >= 0x20000 && r <= 0x3FFFD) {
		return 2
	}
	return 1
}

func isBMPEmojiPresentation(r rune) bool {
	if r < 0x2600 || r > 0x27BF {
		return false
	}
	switch {
	case r >= 0x2614 && r <= 0x2615,
		r >= 0x2648 && r <= 0x2653,
		r == 0x267F, r == 0x2693, r == 0x26A1,
		r >= 0x26AA && r <= 0x26AB,
		r >= 0x26BD && r <= 0x26BE,
		r >= 0x26C4 && r <= 0x26C5,
		r == 0x26CE, r == 0x26D4, r == 0x26EA,
		r >= 0x26F2 && r <= 0x26F3,
		r == 0x26F5, r == 0x26FA, r == 0x26FD,
		r == 0x2705,
		r >= 0x270A && r <= 0x270B,
		r == 0x2728, r == 0x274C, r == 0x274E,
		r >= 0x2753 && r <= 0x2755,
		r == 0x2757,
		r >= 0x2795 && r <= 0x2797,
		r == 0x27B0, r == 0x27BF:
		return true
	}
	return false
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
