package tui

import (
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/model"
)

func layoutEvent(en, ru rune, russian, physical bool) tea.KeyPressMsg {
	ch := en
	if russian {
		ch = ru
	}
	msg := key(string(ch))
	if physical {
		msg.Code = unicode.ToLower(ch)
		msg.BaseCode = unicode.ToLower(en)
		if unicode.IsUpper(ch) || en == '{' || en == '}' {
			msg.Mod = tea.ModShift
		}
		if en == '{' {
			msg.BaseCode = '['
		}
		if en == '}' {
			msg.BaseCode = ']'
		}
	}
	return msg
}

func TestLayoutNavigation(t *testing.T) {
	t.Run("LeaderModifiers", testLayoutLeaderModifiers)
	t.Run("Period", testLayoutPeriod)

	for _, tc := range []struct {
		name              string
		russian, physical bool
	}{
		{"English", false, false},
		{"English enhanced", false, true},
		{"Russian", true, false},
		{"Russian enhanced", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := func(en, ru rune) tea.KeyPressMsg { return layoutEvent(en, ru, tc.russian, tc.physical) }
			pr, det := overviewFixture()
			pr.Threads = longThreadPR().Threads
			pr.Threads[1].Comments[0].Body = strings.Repeat("body\n", 20)
			pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(2)}
			patch := "@@ -0,0 +1,20 @@\n" + strings.Repeat("+code\n", 20)
			det.files[1] = []model.ChangedFile{
				{Filename: "first", Patch: patch},
				{Filename: "second", Patch: patch},
			}
			b := testPR("B", "acme/api", 2, "Second", "alice")
			det.prs[pr.ID], det.prs[b.ID] = pr, b
			m := newDetailModel(t, det, fixedNow, detailSnapshot(pr, b))
			m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
			enh := m.View().KeyboardEnhancements
			if !enh.ReportAlternateKeys || !enh.ReportAllKeysAsEscapeCodes || !enh.ReportAssociatedText {
				t.Fatal(enh)
			}
			send := func(en, ru rune) {
				_, cmd := m.Update(event(en, ru))
				if len(m.keys.Pending()) == 0 {
					run(m, cmd)
				}
			}
			press(m, "j", "j")
			for _, step := range []struct {
				en, ru rune
				id     string
			}{
				{'j', 'о', "B"},
				{'k', 'л', "A"},
				{']', 'ъ', "B"},
				{'[', 'х', "A"},
			} {
				send(step.en, step.ru)
				if got := selectedID(t, m); got != step.id {
					t.Fatalf("%c selected %s", step.en, got)
				}
			}
			m.focus = FocusDetail
			d := &m.detail
			for _, tab := range []detailTab{tabDiscussions, tabOverview} {
				if tab == tabDiscussions {
					send('l', 'д')
				} else {
					send('h', 'р')
				}
				if d.tab != tab {
					t.Fatalf("tab %v want %v", d.tab, tab)
				}
				openAll(m)
				if len(d.items) < 2 {
					t.Fatal(detailText(m))
				}
				check := func(en, ru rune, index, delta int) {
					t.Helper()
					send(en, ru)
					if *d.itemCursor() != index || d.offset != d.items[index].line+delta {
						t.Fatalf("%v %c cursor %d offset %d want %d at %d", tab, en, *d.itemCursor(), d.offset, index, d.items[index].line+delta)
					}
				}
				check('J', 'О', 0, 0)
				check('j', 'о', 0, 1)
				check('k', 'л', 0, 0)
				check('J', 'О', 1, 0)
				check('K', 'Л', 0, 0)
			}
			for _, test := range []struct {
				english, russian string
				want             keymap.Action
			}{
				{"{", "Х", keymap.ActPrevSection},
				{"}", "Ъ", keymap.ActNextSection},
				{"gg", "пп", keymap.ActTop},
				{"G", "П", keymap.ActBottom},
				{"za", "яф", keymap.ActToggleFold},
				{"/", ".", keymap.ActFind},
				{"n", "т", keymap.ActFindNext},
				{"N", "Т", keymap.ActFindPrev},
				{"M", "Ь", keymap.ActMerge},
				{"A", "Ф", keymap.ActApprove},
				{"q", "й", keymap.ActQuit},
			} {
				want := test.want
				if tc.russian && (want == keymap.ActMerge || want == keymap.ActApprove || want == keymap.ActQuit) {
					want = ""
				}
				var result keymap.Result
				for i, en := range test.english {
					result = feedNavigation(&m.keys, event(en, []rune(test.russian)[i]))
				}
				if result.Action != want || result.Pending {
					t.Errorf("%s got %+v want %s", test.english, result, want)
				}
			}
			for _, test := range []struct {
				en, ru rune
				want   keymap.Action
			}{
				{'d', 'в', keymap.ActHalfPageDown},
				{'u', 'г', keymap.ActHalfPageUp},
			} {
				msg := event(test.en, test.ru)
				msg.Mod = tea.ModCtrl
				msg.Text = ""
				if got := feedNavigation(&m.keys, msg).Action; got != test.want {
					t.Error(msg, got)
				}
			}
		})
	}
	m := mustNew(t, Options{Styles: testStyles(t)})
	for _, msg := range []tea.KeyPressMsg{
		{Code: 'с', BaseCode: 'c', Mod: tea.ModCtrl},
		{Code: 'й', BaseCode: 'q'},
		{Code: 'ь', BaseCode: 'm', Text: "Ь", Mod: tea.ModShift},
		{Code: 'ф', BaseCode: 'a', Text: "Ф", Mod: tea.ModShift},
	} {
		if _, cmd := m.Update(msg); cmd != nil || m.Dialogs() != 0 {
			t.Fatalf("unexpected action for %+v", tea.Key(msg))
		}
	}
	km, err := keymap.Parse("layout", []byte(`[normal]
"x" = "down"
"j" = "up"
"gq" = "quit"
"w" = "merge"
"<A-x>" = "next_tab"
`))
	if err != nil {
		t.Fatal(err)
	}
	keys := keymap.NewEngine(km)
	for _, test := range []struct {
		msg  tea.KeyPressMsg
		want keymap.Action
	}{
		{key("down"), keymap.ActDown},
		{key("up"), keymap.ActUp},
		{key("right"), keymap.ActNextTab},
		{key("left"), keymap.ActPrevTab},
		{tea.KeyPressMsg{Code: 'j', Mod: tea.ModShift}, keymap.ActNextItem},
		{key("ч"), keymap.ActDown},
		{tea.KeyPressMsg{Code: 'ч', Text: "ч", Mod: tea.ModAlt}, keymap.ActNextTab},
		{key("о"), keymap.ActUp},
		{tea.KeyPressMsg{Code: 'あ', Text: "あ", BaseCode: 'x'}, keymap.ActDown},
		{tea.KeyPressMsg{Code: 'о', Text: "о", BaseCode: 'x'}, keymap.ActDown},
		{tea.KeyPressMsg{Code: 'о', Text: "о", BaseCode: 'w'}, ""},
		{tea.KeyPressMsg{Code: 'о', Text: "о", Mod: tea.ModAlt}, ""},
		{tea.KeyPressMsg{Code: 'о', BaseCode: 'j', Mod: tea.ModCtrl | tea.ModShift}, ""},
		{key("п"), ""},
		{key("q"), ""},
	} {
		if got := feedNavigation(&keys, test.msg).Action; got != test.want {
			t.Errorf("%+v got %s want %s", tea.Key(test.msg), got, test.want)
		}
	}
}

func TestLayoutTextInput(t *testing.T) {
	t.Run("ComposeQuit", testLayoutComposeQuit)

	for _, name := range []string{"reply", "search", "command"} {
		t.Run(name, func(t *testing.T) {
			env := newActionModel(t, actionPR())
			m := env.m
			var value func() string
			switch name {
			case "reply":
				env.press("l", "J", "r")
				value = m.detail.compose.d.value
			case "search":
				env.press("/")
				value = func() string { return m.topDialog().(*finder).query }
			case "command":
				env.press(":")
				value = func() string { return string(m.topDialog().(*commandLine).text) }
			}
			env.send(layoutEvent('j', 'о', true, true))
			env.send(layoutEvent('K', 'Л', true, true))
			env.send(key("х"))
			m.Update(tea.PasteMsg{Content: "ъйя"})
			env.press("backspace")
			if got := value(); got != "оЛхъй" {
				t.Fatalf("edited text %q", got)
			}
		})
	}
}

func testLayoutLeaderModifiers(t *testing.T) {
	for _, shift := range []rune{tea.KeyLeftShift, tea.KeyRightShift} {
		env := newActionModel(t, actionPR())
		env.press("space")
		env.send(tea.KeyPressMsg{Code: shift, Mod: tea.ModShift})
		env.send(tea.KeyPressMsg{Code: 'u', BaseCode: 'u', Mod: tea.ModShift, Text: "U"})
		if _, ok := env.m.topDialog().(*updateDialog); !ok {
			t.Fatalf("shift %d opened %T", shift, env.m.topDialog())
		}
	}
	km, err := keymap.Parse("layout", []byte("[normal]\n\"g<C-d>\" = \"help\""))
	if err != nil {
		t.Fatal(err)
	}
	m := mustNew(t, Options{Styles: testStyles(t)})
	m.keys = keymap.NewEngine(km)
	m.Update(key("g"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyRightCtrl, Mod: tea.ModCtrl})
	m.Update(key("ctrl+d"))
	if !m.help {
		t.Fatal("configured sequence lost its prefix")
	}
}

func testLayoutPeriod(t *testing.T) {
	for _, seq := range []string{".", ".x", "g."} {
		km, err := keymap.Parse("layout", []byte(`[normal]
"`+seq+`" = "down"`))
		if err != nil {
			t.Fatal(err)
		}
		keys := keymap.NewEngine(km)
		var got keymap.Result
		for _, ch := range seq {
			got = feedNavigation(&keys, key(string(ch)))
		}
		if got.Action != keymap.ActDown {
			t.Errorf("%s got %+v", seq, got)
		}
		if got := feedNavigation(&keys, layoutEvent('/', '.', true, true)); got.Action != keymap.ActFind {
			t.Errorf("physical slash got %+v", got)
		}
	}
}

func testLayoutComposeQuit(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	m := env.m
	translated := tea.KeyPressMsg{Code: 'с', BaseCode: 'c', Mod: tea.ModCtrl}
	for _, draft := range []string{"", "я"} {
		if draft != "" {
			env.press(draft)
		}
		if _, cmd := m.Update(translated); cmd != nil || m.Dialogs() != 0 || !m.composeActive() || m.detail.compose.d.value() != draft {
			t.Fatalf("translated Ctrl+C affected reply %q", draft)
		}
	}
	m.Update(key("ctrl+c"))
	if _, ok := m.topDialog().(*confirmQuitDialog); !ok {
		t.Fatal("literal Ctrl+C should confirm quit")
	}
	if _, cmd := m.Update(translated); cmd != nil || m.Dialogs() != 1 {
		t.Fatal("translated Ctrl+C confirmed quit")
	}
	_, cmd := m.Update(key("ctrl+c"))
	if cmd == nil {
		t.Fatal("missing quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("literal Ctrl+C did not quit")
	}
}
