package tui

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/launch"
	"github.com/asphodel-labs/argus/internal/review"
)

func TestReviewToast(t *testing.T) {
	const (
		claude = "done Claude review · #7"
		custom = "done inspect · #7"
	)
	inspect := customCommand("inspect", "P")
	setup := func(t *testing.T) (*actionEnv, *fakeLauncher, *fakeCommander) {
		t.Helper()
		l, c := &fakeLauncher{}, &fakeCommander{}
		env := newCommandModel(t, []config.Command{customCommand("other", "S"), inspect}, c)
		env.m.launcher = l
		return env, l, c
	}
	noToast := func(t *testing.T, m *Model) {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		if m.toast.confirmation != nil || strings.Contains(view, " · #7") {
			t.Fatalf("unexpected confirmation %+v", m.toast.confirmation)
		}
	}
	assertBanner := func(t *testing.T, m *Model, want string) {
		t.Helper()
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, want) {
			t.Fatalf("want %q in view\n%s", want, view)
		}
	}
	running := map[string]string{"p": "running Claude review · #7", "P": "running inspect · #7"}
	// Hold the launch command across navigation. The p batch also
	// contains the timer for the initial "claude: start" status.
	start := func(t *testing.T, m *Model, k string) tea.Cmd {
		t.Helper()
		focus := m.Focus()
		_, cmd := m.Update(key(k))
		if m.Focus() != focus || m.Dialogs() != 0 {
			t.Fatal("launch changed focus")
		}

		if cmd == nil {
			t.Fatalf("%s returned no command", k)
		}
		if k == "p" {
			batch := cmd().(tea.BatchMsg)
			if len(batch) != 2 {
				t.Fatalf("unexpected launch batch size %d", len(batch))
			}
			return batch[1]
		}
		return cmd
	}
	for _, tc := range []struct{ key, want string }{{"p", claude}, {"P", custom}} {
		t.Run(tc.key+" with finder open", func(t *testing.T) {
			env, _, _ := setup(t)
			m := env.m
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 9})
			run := start(t, m, tc.key)
			assertBanner(t, m, running[tc.key])
			env.press("/", "a")
			dialog := m.topDialog()
			assertBanner(t, m, running[tc.key])
			m.Update(run())
			view := ansi.Strip(m.View().Content)
			if !strings.Contains(view, tc.want) || !strings.Contains(view, "Find PR") || !strings.Contains(view, "/ a█") {
				t.Fatalf("first render after success:\n%s", view)
			}
			env.press("p")
			if m.topDialog() != dialog || !strings.Contains(ansi.Strip(m.View().Content), "/ ap█") {
				t.Fatal("finder lost focus or input while confirmation was visible")
			}
			m.Update(clearReviewToastMsg{id: m.toast.id})
			noToast(t, m)
			if m.topDialog() != dialog || !strings.Contains(ansi.Strip(m.View().Content), "/ ap█") {
				t.Fatal("expiry changed the finder")
			}
		})

		t.Run(tc.key+" after navigation", func(t *testing.T) {
			env, l, c := setup(t)
			m := env.m
			poller := newFakePoller()
			m.poller = poller
			m.Update(tea.WindowSizeMsg{Width: 97, Height: 16})
			first, _ := m.Selected()
			second := testPR("PR_2", "acme/api", 123, "Next change", "alice")
			env.det.prs[second.ID] = second
			m.list.setSnapshot(detailSnapshot(first, second))
			m.status.Filters = strings.Repeat("crowded ", 30)
			run := start(t, m, tc.key)
			assertBanner(t, m, running[tc.key])
			env.press("]")
			if pr, _ := m.Opened(); pr.ID != second.ID {
				t.Fatalf("navigation opened %s", pr.ID)
			}
			done := run()
			assertBanner(t, m, running[tc.key])
			before := strings.Split(m.View().Content, "\n")
			loads := env.det.callCount()
			_, cmd := m.Update(done)
			after := strings.Split(m.View().Content, "\n")
			if len(after) != len(before) || len(after) != m.height {
				t.Fatalf("height %d -> %d", len(before), len(after))
			}
			for i, line := range after {
				if lipgloss.Width(line) != lipgloss.Width(before[i]) || (i != 1 && ansi.Strip(line) != ansi.Strip(before[i])) {
					t.Fatalf("row %d changed geometry or content\n%q\n%q", i, before[i], line)
				}
			}
			row := ansi.Strip(after[1])
			left, right, found := strings.Cut(row, tc.want)
			if diff := lipgloss.Width(right) - lipgloss.Width(left); !found || diff < 0 || diff > 1 {
				t.Fatalf("missing or off-center confirmation in %q", row)
			}
			style := m.styles.ReviewToast
			rendered := lipgloss.NewCanvas(m.width, 1).Compose(lipgloss.NewLayer(after[1]))
			banner := lipgloss.NewCanvas(m.width, 1).Compose(lipgloss.NewLayer(style.Render(tc.want)))
			if !style.GetReverse() || !style.GetBold() || !rendered.CellAt(lipgloss.Width(left), 0).Style.Equal(&banner.CellAt(1, 0).Style) {
				t.Fatalf("missing highlight in %q", after[1])
			}
			if pr, _ := m.Selected(); pr.ID != second.ID || m.Focus() != FocusDetail || m.Dialogs() != 0 {
				t.Fatalf("selected %s, focus %v, dialogs %d", pr.ID, m.Focus(), m.Dialogs())
			}
			cmds, prs := c.runs()
			if tc.key == "P" {
				if len(cmds) != 1 || cmds[0] != inspect || prs[0].ID != first.ID || len(l.prs) != 0 {
					t.Fatalf("custom runs %v, PRs %v, launches %v", cmds, prs, l.prs)
				}
				if m.status.Message() != "inspect: done" || poller.refreshCount() != 1 {
					t.Fatalf("status %q, refreshes %d", m.status.Message(), poller.refreshCount())
				}
				drive(m, cmd)
				if env.det.callCount() != loads+1 || env.det.calls[loads] != first.ID {
					t.Fatalf("detail loads %v", env.det.calls)
				}
			} else if len(l.prs) != 1 || l.prs[0].ID != first.ID || len(cmds) != 0 || poller.refreshCount() != 0 {
				t.Fatalf("launches %v, custom runs %v, refreshes %d", l.prs, cmds, poller.refreshCount())
			}
			env.press("tab", "k")
			if pr, _ := m.Opened(); pr.ID != first.ID || m.Focus() != FocusList || !strings.Contains(ansi.Strip(m.View().Content), tc.want) {
				t.Fatalf("navigation with confirmation opened %s, focus %v, toast %+v", pr.ID, m.Focus(), m.toast.confirmation)
			}
		})
	}

	t.Run("long command in 40 columns", func(t *testing.T) {
		command := customCommand("start-interactive-review-session", "P")
		env := newCommandModel(t, []config.Command{command}, &fakeCommander{})
		m := env.m
		first, _ := m.Selected()
		second := testPR("PR_2", "acme/api", 123, "Next change", "alice")
		env.det.prs[second.ID] = second
		m.list.setSnapshot(detailSnapshot(first, second))
		env.press("]")
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 16})
		run := start(t, m, "P")
		env.press("[")
		assertBanner(t, m, "running start-interactive-re… · #123")
		m.Update(run())
		row := strings.Split(ansi.Strip(m.View().Content), "\n")[1]
		if lipgloss.Width(row) != 40 || !strings.Contains(row, "done start-interactive-revie… · #123") {
			t.Fatalf("narrow confirmation %q", row)
		}
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
		if !strings.Contains(ansi.Strip(m.View().Content), "done start-interactive-review-session · #123") {
			t.Fatal("widening the terminal did not restore the full command")
		}
	})

	t.Run("replacement and independent timers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env, _, _ := setup(t)
			m := env.m
			// Run the actual timer commands in virtual time and deliver
			// their expiry messages separately from the status timers.
			finish := func(k string) tea.BatchMsg {
				_, cmd := m.Update(start(t, m, k)())
				return cmd().(tea.BatchMsg)
			}
			expiry := func(batch tea.BatchMsg, since time.Time) clearReviewToastMsg {
				t.Helper()
				for _, cmd := range batch {
					if msg, ok := cmd().(clearReviewToastMsg); ok {
						if elapsed := time.Since(since); elapsed != MessageTimeout {
							t.Fatalf("timeout %v", elapsed)
						}
						return msg
					}
				}
				t.Fatal("no confirmation timer")
				return clearReviewToastMsg{}
			}
			first := time.Now()
			old := finish("p")
			time.Sleep(time.Second)
			second := time.Now()
			current := finish("P")
			m.Update(clearMessageMsg{id: m.status.messageID})
			m.Update(expiry(old, first))
			view := ansi.Strip(m.View().Content)
			if !strings.Contains(view, custom) || strings.Contains(view, claude) || m.status.Message() != "" {
				t.Fatalf("old timer changed replacement or status: %+v, %q", m.toast.confirmation, m.status.Message())
			}
			m.status.SetMessage("later status")
			m.Update(expiry(current, second))
			noToast(t, m)
			if m.status.Message() != "later status" {
				t.Fatal("confirmation expiry cleared the status")
			}
		})
	})

	t.Run("worktree warnings", func(t *testing.T) {
		env, l, _ := setup(t)
		l.wt = review.Worktree{Dirty: true, ExcludeErr: errors.New("permission denied")}
		env.m.Update(start(t, env.m, "p")())
		status := env.m.status.Message()
		if !strings.Contains(status, "session started; warning: the worktree has local changes") ||
			!strings.Contains(status, "warning: permission denied") || !strings.Contains(ansi.Strip(env.m.View().Content), claude) {
			t.Fatalf("status %q, confirmation %+v", status, env.m.toast.confirmation)
		}
	})

	missing := &review.MissingClone{Repo: "acme/api", Dir: "/src/acme/api"}
	for _, tc := range []struct {
		name, key string
		err       error
		status    string
	}{
		{"launch failure", "p", errors.New("failed"), "claude acme/api#7 failed: failed"},
		{"already open", "p", launch.ErrSessionOpen, "claude acme/api#7: a session is open already"},
		{"no agterm", "p", launch.ErrNoAgterm, "Claude launch requires agterm"},
		{"custom failure", "P", errors.New("denied"), "inspect failed: denied"},
		{"missing clone", "p", missing, ""},
		{"custom missing clone", "P", missing, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, l, c := setup(t)
			l.err, c.err = tc.err, tc.err
			_, cmd := env.m.Update(start(t, env.m, tc.key)())
			if tc.err == missing {
				noToast(t, env.m)
				drive(env.m, cmd)
				if _, ok := env.m.topDialog().(*cloneDialog); !ok {
					t.Fatalf("expected clone prompt, got %T", env.m.topDialog())
				}
				noToast(t, env.m)
				return
			}
			if got := env.m.status.Message(); got != tc.status {
				t.Fatalf("status %q, want %q", got, tc.status)
			}
			assertBanner(t, env.m, strings.Replace(running[tc.key], "running", "failed", 1))
		})
	}

	t.Run("failure timer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			for _, k := range []string{"p", "P"} {
				env, l, c := setup(t)
				l.err, c.err = launch.ErrNoAgterm, errors.New("denied")
				run := start(t, env.m, k)
				time.Sleep(2 * MessageTimeout)
				assertBanner(t, env.m, running[k])
				since := time.Now()
				_, cmd := env.m.Update(run())
				for _, timer := range cmd().(tea.BatchMsg) {
					if msg, ok := timer().(clearReviewToastMsg); ok {
						if time.Since(since) != 4*time.Second {
							t.Fatal("wrong failure timeout")
						}
						env.m.Update(msg)
					}
				}
				noToast(t, env.m)
			}
		})
	})

	for _, k := range []string{"p", "P"} {
		t.Run(k+" overlapping launches", func(t *testing.T) {
			for _, err := range []error{nil, errors.New("late"), missing} {
				env, l, c := setup(t)
				m := env.m
				l.err, c.err = err, err
				old := start(t, m, k)()
				id := m.toast.id
				l.err, c.err = nil, nil
				current := start(t, m, k)
				if id == m.toast.id {
					t.Fatal("reused launch ID")
				}
				_, late := m.Update(old)
				if err == missing {
					drive(m, late)
				}
				m.Update(clearReviewToastMsg{id: id})
				assertBanner(t, m, running[k])
				m.Update(current())
				assertBanner(t, m, strings.Replace(running[k], "running", "done", 1))
			}
		})
		t.Run(k+" guards", func(t *testing.T) {
			for _, guard := range []struct {
				prepare func(*Model)
				want    string
			}{
				{func(m *Model) { m.detail.hasSel = false }, "move the cursor to a PR"},
				{func(m *Model) { delete(m.detail.cache, m.detail.sel.ID) }, "the PR detail is not loaded yet"},
				{func(m *Model) { m.launcher = nil; m.commander = nil }, map[string]string{"p": "Claude launch is not available", "P": "custom commands are not available"}[k]},
			} {
				env, _, _ := setup(t)
				guard.prepare(env.m)
				env.m.Update(key(k))
				if got := env.m.status.Message(); got != guard.want {
					t.Fatalf("got %q want %q", got, guard.want)
				}
				noToast(t, env.m)
			}
		})
	}

	t.Run("unbound Shift+P", func(t *testing.T) {
		l, c := &fakeLauncher{}, &fakeCommander{}
		env := newCommandModel(t, []config.Command{customCommand("inspect", "")}, c)
		env.m.launcher = l
		_, cmd := env.m.Update(key("P"))
		if cmds, _ := c.runs(); cmd != nil || len(cmds) != 0 || len(l.prs) != 0 || env.m.keys.Keymap().Action("P") != "" {
			t.Fatal("Shift+P acquired a default binding")
		}
		noToast(t, env.m)
	})

	t.Run("physical keys only translate navigation", func(t *testing.T) {
		env, l, c := setup(t)
		for _, physical := range []bool{false, true} {
			env.send(layoutEvent('p', 'з', true, physical))
			env.send(layoutEvent('P', 'З', true, physical))
		}
		if cmds, _ := c.runs(); len(cmds) != 0 || len(l.prs) != 0 {
			t.Fatal("physical p or Shift+P launched a command for a different literal key")
		}
		noToast(t, env.m)
		env.send(layoutEvent('P', 'З', false, true))
		if cmds, _ := c.runs(); len(cmds) != 1 || cmds[0] != inspect || !strings.Contains(ansi.Strip(env.m.View().Content), custom) {
			t.Fatalf("enhanced Shift+P ran %v, confirmation %+v", cmds, env.m.toast.confirmation)
		}
		env.send(layoutEvent('p', 'з', false, true))
		if len(l.prs) != 1 || !strings.Contains(ansi.Strip(env.m.View().Content), claude) {
			t.Fatalf("enhanced p launched %v, confirmation %+v", l.prs, env.m.toast.confirmation)
		}
	})

	t.Run("command line and unrelated bindings", func(t *testing.T) {
		env, l, c := setup(t)
		env.runLine(inspect.Name)
		noToast(t, env.m)
		env.press("S")
		noToast(t, env.m)
		if cmds, _ := c.runs(); len(cmds) != 2 || cmds[0] != inspect || cmds[1].Name != "other" || len(l.prs) != 0 {
			t.Fatalf("commands %v, launches %v", cmds, l.prs)
		}
		env = newCommandModel(t, []config.Command{customCommand("prefix", "<leader>P")}, c)
		env.press("space", "P")
		if cmds, _ := c.runs(); len(cmds) != 3 || cmds[2].Name != "prefix" {
			t.Fatalf("commands %v", cmds)
		}
		noToast(t, env.m)
		env = newCommandModel(t, []config.Command{customCommand("modified", "<A-p>")}, c)
		env.send(tea.KeyPressMsg{Code: 'p', Text: "P", BaseCode: 'p', Mod: tea.ModAlt})
		if cmds, _ := c.runs(); len(cmds) != 4 || cmds[3].Name != "modified" {
			t.Fatalf("commands %v", cmds)
		}
		noToast(t, env.m)
		km, err := keymap.Parse("keymap.toml", []byte("[normal]\n\"S\" = \"claude\"\n"))
		if err != nil {
			t.Fatal(err)
		}
		env.m.keys = keymap.NewEngine(km)
		env.m.launcher = l
		env.press("S")
		if len(l.prs) != 1 {
			t.Fatal("remapped claude did not launch")
		}
		noToast(t, env.m)
	})

	t.Run("v", func(t *testing.T) {
		r := &fakeReviewer{}
		env := newReviewEnv(t, reviewPR(), r)
		env.press("v")
		wantCalls(t, r.Calls(), `Prepare PR_1 abc123 main "PR body"`, "Open PR_1 mb1")
		noToast(t, env.m)
	})
}
