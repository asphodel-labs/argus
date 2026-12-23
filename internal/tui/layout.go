package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/asphodel-labs/argus/internal/keymap"
)

// Bubble Tea uses BaseCode in String when Text is empty. Global shortcuts
// such as Ctrl+C must still use the original code.
func literalKey(msg tea.KeyPressMsg) string {
	msg.BaseCode = 0
	return msg.String()
}

// Only normal mode calls this. Keep the original associated text for
// dialogs and composers, and for bindings outside navigation.
func feedNavigation(keys *keymap.Engine, msg tea.KeyPressMsg) keymap.Result {
	// ReportAllKeysAsEscapeCodes sends modifiers as separate presses.
	// Keep the pending sequence and its timer until the next real key.
	switch msg.Code {
	case tea.KeyLeftShift, tea.KeyRightShift, tea.KeyLeftCtrl, tea.KeyRightCtrl,
		tea.KeyLeftAlt, tea.KeyRightAlt, tea.KeyLeftMeta, tea.KeyRightMeta,
		tea.KeyLeftSuper, tea.KeyRightSuper, tea.KeyLeftHyper, tea.KeyRightHyper,
		tea.KeyIsoLevel3Shift, tea.KeyIsoLevel5Shift, tea.KeyCapsLock, tea.KeyNumLock, tea.KeyScrollLock:
		return keymap.Result{}
	}
	base := msg.BaseCode
	msg.BaseCode = 0
	modified := msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper|tea.ModHyper) != 0
	if modified {
		msg.Text = ""
	}
	literal := msg.String()
	ch := msg.Code
	if utf8.RuneCountInString(msg.Text) == 1 {
		ch, _ = utf8.DecodeRuneInString(msg.Text)
	}
	if base == 0 {
		// A period can also be the Russian slash key. Prefer a bound
		// literal when the terminal gives us no physical position.
		if ch == '.' && keys.HasBinding(literal) {
			return keys.FeedLayout(literal, literal)
		}
		base = russianBase[unicode.ToLower(ch)]
		if base == 0 && msg.Text == "" && msg.Mod&tea.ModShift != 0 && ch >= '!' && ch <= '~' {
			base = ch
		}
	}
	if base == 0 {
		return keys.FeedLayout(literal, literal)
	}

	shift := msg.Mod&tea.ModShift != 0 || unicode.IsUpper(ch)
	msg.Code = unicode.ToLower(base)
	msg.Text = ""
	if shift && !modified {
		msg.Mod &^= tea.ModShift
		const plain = "`1234567890-=[]\\;'/.,"
		const shifted = "~!@#$%^&*()_+{}|:\"?><"
		if i := strings.IndexRune(plain, msg.Code); i >= 0 {
			msg.Code = rune(shifted[i])
		} else {
			msg.Code = unicode.ToUpper(msg.Code)
		}
	}
	return keys.FeedLayout(literal, msg.String())
}

// Standard Russian ЙЦУКЕН positions on a US keyboard.
var russianBase = map[rune]rune{
	'ё': '`',
	'й': 'q', 'ц': 'w', 'у': 'e', 'к': 'r', 'е': 't', 'н': 'y', 'г': 'u', 'ш': 'i', 'щ': 'o', 'з': 'p', 'х': '[', 'ъ': ']',
	'ф': 'a', 'ы': 's', 'в': 'd', 'а': 'f', 'п': 'g', 'р': 'h', 'о': 'j', 'л': 'k', 'д': 'l', 'ж': ';', 'э': '\'',
	'я': 'z', 'ч': 'x', 'с': 'c', 'м': 'v', 'и': 'b', 'т': 'n', 'ь': 'm', 'б': ',', 'ю': '.', '.': '/',
}

func (f *finder) paste(text string) {
	f.query += text
	f.match()
}

func (c *commandLine) paste(text string) {
	c.cycle = nil
	c.text = append(c.text, []rune(text)...)
}
