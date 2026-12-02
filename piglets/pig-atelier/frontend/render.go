package frontend

import (
	"fmt"
	"strings"
	"unicode/utf8"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

var (
	codePanelBg  = rgb{28, 32, 38}
	diffAddBg    = rgb{22, 46, 34}
	diffDelBg    = rgb{52, 24, 28}
	cursorFg     = rgb{18, 22, 26}
	cursorBg     = rgb{120, 174, 255}
	modalBg      = rgb{24, 28, 34}
	modalSelBg   = rgb{40, 48, 60}
	codeKeywords = map[string]struct{}{
		"func": {}, "return": {}, "if": {}, "else": {}, "for": {}, "range": {},
		"switch": {}, "case": {}, "default": {}, "type": {}, "struct": {}, "interface": {},
		"package": {}, "import": {}, "var": {}, "const": {}, "defer": {}, "go": {}, "select": {},
		"function": {}, "let": {}, "async": {}, "await": {}, "export": {}, "from": {},
		"class": {}, "new": {}, "try": {}, "catch": {}, "throw": {},
		"def": {}, "elif": {}, "while": {}, "with": {}, "as": {}, "in": {}, "not": {},
		"and": {}, "or": {}, "True": {}, "False": {}, "None": {}, "true": {}, "false": {}, "null": {}, "nil": {},
	}
)

// renderMarkdownBody renders assistant Markdown with syntax-highlighted fenced code blocks,
// ATX headings, lists, blockquotes, horizontal rules, and inline bold/code styling.
func renderMarkdownBody(text string, width int) []string {
	if width < 8 {
		width = 8
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(rawLines))
	inFence := false
	fenceLang := ""
	var codeBuf []string

	flushCode := func() {
		innerW := width - 2
		if innerW < 4 {
			innerW = 4
		}
		bar := paintFgBg(paletteRGB[roleDim], codePanelBg, "┃")
		padSpace := paintBg(codePanelBg.r, codePanelBg.g, codePanelBg.b, " ")
		if fenceLang != "" {
			hdr := paintFgBg(paletteRGB[roleMuted], codePanelBg, truncatePlain(fenceLang, innerW))
			out = append(out, bar+padSpace+padRightBg(hdr, codePanelBg, innerW))
		}
		for _, cl := range codeBuf {
			clean := SanitizeTerminalText(cl)
			styled := highlightCodeLine(clean, codePanelBg)
			out = append(out, bar+padSpace+padRightBg(styled, codePanelBg, innerW))
		}
		codeBuf = codeBuf[:0]
	}

	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") {
			if !inFence {
				inFence = true
				fenceLang = SanitizeTerminalText(strings.TrimSpace(strings.TrimPrefix(trimmed, "```")))
				codeBuf = codeBuf[:0]
			} else {
				flushCode()
				inFence = false
				fenceLang = ""
			}
			continue
		}
		if inFence {
			codeBuf = append(codeBuf, raw)
			continue
		}
		clean := SanitizeTerminalText(raw)
		cleanTrim := strings.TrimSpace(clean)
		if cleanTrim == "" {
			out = append(out, "")
			continue
		}
		if cleanTrim == "---" || cleanTrim == "***" || cleanTrim == "___" {
			ruleW := width
			if ruleW > 60 {
				ruleW = 60
			}
			out = append(out, paintTint(roleDim, strings.Repeat("─", ruleW), 0.5))
			continue
		}
		if strings.HasPrefix(cleanTrim, "### ") {
			h := strings.TrimPrefix(cleanTrim, "### ")
			for _, wl := range wrapPlain(h, width) {
				out = append(out, paintBold(rolePrimary, wl))
			}
			continue
		}
		if strings.HasPrefix(cleanTrim, "## ") {
			h := strings.TrimPrefix(cleanTrim, "## ")
			for _, wl := range wrapPlain(h, width) {
				out = append(out, paintBold(roleAccent, wl))
			}
			continue
		}
		if strings.HasPrefix(cleanTrim, "# ") {
			h := strings.TrimPrefix(cleanTrim, "# ")
			for _, wl := range wrapPlain(h, width) {
				out = append(out, paintBold(roleReady, wl))
			}
			continue
		}
		if strings.HasPrefix(cleanTrim, "> ") {
			q := strings.TrimPrefix(cleanTrim, "> ")
			for _, wl := range wrapPlain(q, max(4, width-2)) {
				out = append(out, paint(roleDim, "│ ")+paint(roleMuted, wl))
			}
			continue
		}
		if strings.HasPrefix(cleanTrim, "- ") || strings.HasPrefix(cleanTrim, "* ") {
			item := cleanTrim[2:]
			wrapped := wrapPlain(item, max(4, width-2))
			for idx, wl := range wrapped {
				if idx == 0 {
					out = append(out, paint(roleAccent, "• ")+styleInlineMarkdown(wl))
				} else {
					out = append(out, "  "+styleInlineMarkdown(wl))
				}
			}
			continue
		}
		for _, wl := range wrapPlain(clean, width) {
			out = append(out, styleInlineMarkdown(wl))
		}
	}
	if inFence && len(codeBuf) > 0 {
		flushCode()
	}
	return out
}

func styleInlineMarkdown(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				code := s[i+1 : i+1+end]
				b.WriteString(paint(roleCache, code))
				i += end + 2
				continue
			}
		}
		if i+1 < len(s) && s[i] == '*' && s[i+1] == '*' {
			if end := strings.Index(s[i+2:], "**"); end >= 0 {
				bold := s[i+2 : i+2+end]
				b.WriteString(paintBold(rolePrimary, bold))
				i += end + 4
				continue
			}
		}
		next := i + 1
		for next < len(s) && s[next] != '`' && !(next+1 < len(s) && s[next] == '*' && s[next+1] == '*') {
			next++
		}
		b.WriteString(paint(rolePrimary, s[i:next]))
		i = next
	}
	return b.String()
}

func highlightCodeLine(line string, bg rgb) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "--") {
		return paintFgBg(paletteRGB[roleDim], bg, line)
	}
	var b strings.Builder
	baseSeq := fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm",
		paletteRGB[rolePrimary].r, paletteRGB[rolePrimary].g, paletteRGB[rolePrimary].b,
		bg.r, bg.g, bg.b)
	b.WriteString(baseSeq)
	for i := 0; i < len(line); {
		ch := line[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			quote := ch
			j := i + 1
			for j < len(line) {
				if line[j] == '\\' && j+1 < len(line) {
					j += 2
					continue
				}
				if line[j] == quote {
					j++
					break
				}
				j++
			}
			b.WriteString(paintFgBg(paletteRGB[roleSuccess], bg, line[i:j]))
			b.WriteString(baseSeq)
			i = j
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			j := i + 1
			for j < len(line) && ((line[j] >= 'a' && line[j] <= 'z') || (line[j] >= 'A' && line[j] <= 'Z') || (line[j] >= '0' && line[j] <= '9') || line[j] == '_') {
				j++
			}
			word := line[i:j]
			if _, ok := codeKeywords[word]; ok {
				b.WriteString(paintFgBg(paletteRGB[roleAccent], bg, word))
				b.WriteString(baseSeq)
			} else {
				b.WriteString(word)
			}
			i = j
			continue
		}
		b.WriteByte(ch)
		i++
	}
	b.WriteString("\x1b[0m")
	return b.String()
}

func padRightBg(s string, bg rgb, width int) string {
	clipped := truncateANSI(s, width)
	w := visibleWidth(clipped)
	if w >= width {
		return clipped
	}
	return clipped + paintBg(bg.r, bg.g, bg.b, strings.Repeat(" ", width-w))
}

func wrapPlain(text string, width int) []string {
	if width <= 1 || visibleWidth(text) <= width {
		return []string{text}
	}
	var out []string
	var cur strings.Builder
	curW := 0
	for _, r := range text {
		rw := runeCellWidth(r)
		if curW+rw > width && curW > 0 {
			out = append(out, cur.String())
			cur.Reset()
			curW = 0
		}
		cur.WriteRune(r)
		curW += rw
	}
	if cur.Len() > 0 || len(out) == 0 {
		out = append(out, cur.String())
	}
	return out
}

func renderToolDiff(diff *fe.Diff, width int, expanded bool) []string {
	innerW := max(8, width-4)
	bar := paintFgBg(paletteRGB[roleDim], codePanelBg, "┃")
	padSpace := paintBg(codePanelBg.r, codePanelBg.g, codePanelBg.b, " ")
	row := func(fg rgb, bg rgb, text string) string {
		return "  " + bar + padSpace + padRightBg(paintFgBg(fg, bg, truncatePlain(text, innerW)), bg, innerW)
	}
	var out []string
	if diff.Path != "" {
		out = append(out, row(paletteRGB[roleMuted], codePanelBg, SanitizeTerminalText(diff.Path)))
	}
	rawLines := strings.Split(strings.TrimRight(strings.ReplaceAll(diff.Text, "\r\n", "\n"), "\n"), "\n")
	limit := 14
	if expanded {
		limit = len(rawLines)
	}
	for i, raw := range rawLines {
		if i >= limit {
			out = append(out, "  "+paint(roleDim, fmt.Sprintf("… (%d more diff lines, Ctrl+E to expand)", len(rawLines)-limit)))
			break
		}
		clean := SanitizeTerminalText(raw)
		switch {
		case strings.HasPrefix(clean, "@@"):
			out = append(out, row(paletteRGB[roleReady], codePanelBg, clean))
		case strings.HasPrefix(clean, "+") && !strings.HasPrefix(clean, "+++"):
			out = append(out, row(paletteRGB[roleSuccess], diffAddBg, clean))
		case strings.HasPrefix(clean, "-") && !strings.HasPrefix(clean, "---"):
			out = append(out, row(paletteRGB[roleError], diffDelBg, clean))
		default:
			out = append(out, row(paletteRGB[roleMuted], codePanelBg, clean))
		}
	}
	return out
}

// renderEditorWithCursor soft-wraps multiline text to width, sanitizes tabs/controls,
// and draws a real inverse/accent block cursor at the UTF-16 offset.
func renderEditorWithCursor(text string, cursorUTF16, width, maxRows int) []string {
	if width < 4 {
		width = 4
	}
	if maxRows < 1 {
		maxRows = 6
	}
	byteOff := utf16OffsetToByteOffset(text, cursorUTF16)

	type cell struct {
		ch     string
		cursor bool
	}
	var rows [][]cell
	curRow := make([]cell, 0, width)
	curW := 0
	cursorRow := 0
	placedCursor := false

	flush := func() {
		rows = append(rows, curRow)
		curRow = make([]cell, 0, width)
		curW = 0
	}

	for i := 0; i < len(text); {
		r, sz := utf8.DecodeRuneInString(text[i:])
		isCur := i == byteOff
		if r == '\n' {
			if isCur {
				if curW+1 > width && curW > 0 {
					flush()
				}
				curRow = append(curRow, cell{ch: " ", cursor: true})
				cursorRow = len(rows)
				placedCursor = true
			}
			flush()
			i += sz
			continue
		}
		if r == '\r' {
			i += sz
			continue
		}
		disp := string(r)
		if r == '\t' {
			disp = "    "
		} else if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			disp = fmt.Sprintf("\\x%02x", r)
		}
		rw := visibleWidth(disp)
		if rw <= 0 {
			rw = 1
		}
		if curW+rw > width && curW > 0 {
			flush()
		}
		if isCur {
			cursorRow = len(rows)
			placedCursor = true
		}
		curRow = append(curRow, cell{ch: disp, cursor: isCur})
		curW += rw
		i += sz
	}
	if !placedCursor {
		if curW+1 > width && curW > 0 {
			flush()
		}
		curRow = append(curRow, cell{ch: " ", cursor: true})
		cursorRow = len(rows)
	}
	rows = append(rows, curRow)

	if len(rows) > maxRows {
		start := cursorRow - maxRows + 1
		if start < 0 {
			start = 0
		}
		if start+maxRows > len(rows) {
			start = len(rows) - maxRows
		}
		rows = rows[start : start+maxRows]
	}

	out := make([]string, 0, len(rows))
	for _, rc := range rows {
		var b strings.Builder
		for _, c := range rc {
			if c.cursor {
				b.WriteString(paintFgBg(cursorFg, cursorBg, c.ch))
			} else {
				b.WriteString(paint(rolePrimary, c.ch))
			}
		}
		out = append(out, b.String())
	}
	if len(out) == 0 {
		out = append(out, paintFgBg(cursorFg, cursorBg, " "))
	}
	return out
}

func utf16OffsetToByteOffset(s string, u16 int) int {
	if u16 <= 0 {
		return 0
	}
	units := 0
	for i, r := range s {
		if units >= u16 {
			return i
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
	}
	return len(s)
}

func renderFramedModal(title string, body []string, width int) []string {
	if width < 24 {
		width = 24
	}
	innerW := width - 2
	border := func(s string) string { return paintBold(roleAccent, s) }
	topTitle := ""
	if title != "" {
		topTitle = " " + SanitizeTerminalText(title) + " "
	}
	rem := innerW - visibleWidth(topTitle)
	if rem < 0 {
		topTitle = truncatePlain(topTitle, innerW)
		rem = innerW - visibleWidth(topTitle)
	}
	leftBar := 2
	if rem < leftBar {
		leftBar = rem
	}
	rightBar := rem - leftBar
	out := make([]string, 0, len(body)+2)
	out = append(out, border("┏"+strings.Repeat("━", leftBar))+paintBold(rolePrimary, topTitle)+border(strings.Repeat("━", rightBar)+"┓"))
	for _, ln := range body {
		out = append(out, border("┃")+padRightBg(ln, modalBg, innerW)+border("┃"))
	}
	out = append(out, border("┗"+strings.Repeat("━", innerW)+"┛"))
	return out
}
