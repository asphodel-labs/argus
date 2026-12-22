package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

var (
	codeStyle     = styles.Get("github-dark")
	diffAddedBg   = lipgloss.Color("#12331f")
	diffRemovedBg = lipgloss.Color("#421c1f")
)

// diffLine is one line of a diff. file is empty for a file name line.
type diffLine struct {
	text, file string
	rows       []string // the wrapped text that the pane shows
	hidden     string   // the marker for the hidden text, or empty
}

// isCode reports if the line is a context, added, or removed line.
func (l diffLine) isCode() bool {
	return l.file != "" && l.text != "" && strings.ContainsRune(" +-", rune(l.text[0]))
}

// renderDiff returns the styled rows of the lines.
func renderDiff(lines []diffLine, st Styles) []string {
	var out []string
	var lexer chroma.Lexer
	file := ""
	for i := 0; i < len(lines); {
		l := lines[i]
		if !l.isCode() {
			style := st.Muted
			if l.file == "" {
				style = lipgloss.NewStyle().Bold(true)
			}
			for _, row := range l.rows {
				out = append(out, style.Render(row))
			}
			if l.hidden != "" {
				out = append(out, st.Muted.Render(l.hidden))
			}
			i++
			continue
		}
		end := i
		for end < len(lines) && lines[end].isCode() {
			end++
		}
		if l.file != file {
			file, lexer = l.file, lexers.Match(l.file)
		}
		for j, tokens := range hunkTokens(lexer, lines[i:end]) {
			out = append(out, codeRows(lines[i+j], tokens, st)...)
		}
		i = end
	}
	return out
}

// hunkTokens returns the tokens of each line. It reads the old and the new side
// separately, so a removed line does not change the colors of the added lines.
// It reads the hidden text too, because a cut string changes the next line.
func hunkTokens(lexer chroma.Lexer, lines []diffLine) [][]chroma.Token {
	out := make([][]chroma.Token, len(lines))
	if lexer == nil {
		return out
	}
	lexer = chroma.Coalesce(lexer)
	for _, skip := range []byte{'+', '-'} {
		var code strings.Builder
		var index []int
		for i, l := range lines {
			if l.text[0] != skip {
				code.WriteString(l.text[1:] + "\n")
				index = append(index, i)
			}
		}
		it, err := lexer.Tokenise(nil, code.String())
		if err != nil {
			continue
		}
		for i, tokens := range chroma.SplitTokensIntoLines(it.Tokens()) {
			if i < len(index) {
				out[index[i]] = tokens
			}
		}
	}
	return out
}

// codeRows styles the rows of one line. Text without a token stays plain.
func codeRows(l diffLine, tokens []chroma.Token, st Styles) []string {
	base, sign := lipgloss.NewStyle(), lipgloss.NewStyle()
	switch l.text[0] {
	case '+':
		base = base.Background(diffAddedBg)
		sign = st.MarkGood.Background(diffAddedBg)
	case '-':
		base = base.Background(diffRemovedBg)
		sign = st.MarkBad.Background(diffRemovedBg)
	}
	var out []string
	for i, row := range l.rows {
		var b strings.Builder
		if i == 0 {
			b.WriteString(sign.Render(row[:1]))
			row = row[1:]
		}
		for row != "" {
			if len(tokens) == 0 {
				b.WriteString(base.Render(row))
				break
			}
			n := min(len(row), len(tokens[0].Value))
			b.WriteString(tokenStyle(base, tokens[0].Type).Render(row[:n]))
			row = row[n:]
			if tokens[0].Value = tokens[0].Value[n:]; tokens[0].Value == "" {
				tokens = tokens[1:]
			}
		}
		out = append(out, b.String())
	}
	if l.hidden != "" {
		out = append(out, st.Muted.Render(l.hidden))
	}
	return out
}

// tokenStyle adds the token color to base. Plain text and lexer errors keep the
// terminal color. A lexer error is usual, because a hunk is only a part of a file.
func tokenStyle(base lipgloss.Style, t chroma.TokenType) lipgloss.Style {
	c := codeStyle.Get(t).Colour
	if t == chroma.Error || !c.IsSet() || c == codeStyle.Get(chroma.Text).Colour {
		return base
	}
	return base.Foreground(lipgloss.Color(c.String()))
}
