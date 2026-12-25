# argus

![argus](assets/argus.png)

argus is a terminal UI for GitHub pull requests.
It shows the open PRs that concern you and lets you act on them with vim-style keys.

The name comes from Argus Panoptes, the giant with a hundred eyes in Greek mythology.
Hera made him a guardian because some of his eyes were always open. Like him, argus watches all your PRs, and no review escapes it.

- The left pane lists the PRs in four sections: Needs my review, My PRs, one section for each configured org, and Personal. An org section does not show a PR that is in Needs my review or My PRs.
- The detail pane shows one PR: the title, the status, the CI checks, the description, and the conversation threads. It follows the list cursor.
- After a refresh, colored marks show the PRs that changed. See [Change marks](#change-marks).
- The actions are approve, merge, rerun checks, comment, reply, react, and resolve a thread.
- `v` opens revdiff for the PR in an agterm overlay. argus posts the annotations as one GitHub review.
- `p` opens a Claude session with `/pr <url>` in a new agterm session. `argus pr <url>` does the same from a shell.
- The `:` command line converts a PR to a draft, marks it ready, closes it, and runs your custom commands.
- `y` copies the PR URL.
- `<Space>C` shows the GitHub Actions runs of the default branch of a repo. See [Default-branch CI](#default-branch-ci).
- A background poller refreshes the data and sends agterm notifications.

argus uses the local `gh` authentication. It needs no separate token.

## Requirements

- `gh`, logged in with `gh auth login`.
- Go 1.27 to build argus.
- agterm with `agtermctl` for the notifications, `v`, and `p`.
- `revdiff` for `v`.
- `claude` (Claude Code) for `p`.

argus runs without agterm. Outside agterm, it sends no notifications, and `v` and `p` show a "requires agterm" message.
argus finds agterm through the `AGTERM_SESSION_ID` environment variable.

## Install

Install argus with Homebrew:

```fish
brew install asphodel-labs/tap/argus
```

Download a binary for macOS or Linux from the [releases page](https://github.com/asphodel-labs/argus/releases).

You can also install argus with Go:

```fish
go install github.com/asphodel-labs/argus/cmd/argus@latest
```

Or clone the repository and build the binary:

```fish
git clone https://github.com/asphodel-labs/argus.git
cd argus
make build
```

`make build` writes the binary to `bin/argus`. Copy it to a directory in your `PATH`.

Start argus:

```fish
argus
argus -config ~/other/config.toml
```

The `-config` flag sets the config file. The default is `~/.config/argus/config.toml`.
`argus -version` shows the version.

## Config

The config file is TOML. argus starts with the default values when the file does not exist.

```toml
orgs = ["acme"]
user = ""                 # empty: argus reads the login from `gh api user`
refresh_interval = "10m"
min_refresh_gap = "5m"
pr_poll_interval = "15s"
repo_root = "~/sources"
clone_protocol = "ssh"
bot_logins = ["renovate-bot"]
quiet_hours = "22:00-08:00"

[repos]
"acme/api" = "~/work/api"

[owners]
"globex" = "~/sources/globex"   # clones at ~/sources/globex/<repo>

[colors]
approved = "2"

[label_colors]
bug = "196"
"good first issue" = "#00aa00"   # a name with spaces needs quotes

[[commands]]
name = "checkout"
key = "C"
mode = "background"
run = "gh pr checkout {{.Number}}"
```

| Key | Default | Meaning |
|---|---|---|
| `orgs` | empty | The orgs to show. Each org gets one section. |
| `user` | the `gh` login | Your GitHub login. |
| `refresh_interval` | `10m` | The time between two scheduled full refreshes. |
| `min_refresh_gap` | `5m` | The minimum time between two full refreshes that new GitHub notifications start. |
| `pr_poll_interval` | `15s` | The time between two ETag polls of the PRs in Needs my review and My PRs. See [Refresh and rate limit](#refresh-and-rate-limit). |
| `repo_root` | `~/sources` | argus looks for a clone at `<repo_root>/<owner>/<repo>`. |
| `clone_protocol` | `ssh` | How argus clones a missing repo. `ssh` runs `git clone git@github.com:<owner>/<repo>.git`. `https` runs `gh repo clone`, which uses the `git_protocol` setting of `gh`. |
| `bot_logins` | empty | Logins that the `b` filter treats as bots. |
| `quiet_hours` | empty | A daily period with no notifications, as `HH:MM-HH:MM` in local time. See [Notifications](#notifications). |
| `[repos]` | empty | The clone path for one repo, if it is not under `repo_root`. |
| `[owners]` | empty | A root directory for all repos of one owner. argus looks for a clone at `<dir>/<repo>`. The owner name ignores case. |
| `[colors]` | ANSI colors | Color overrides. |
| `[label_colors]` | automatic | The colors of PR labels by label name. See [Label colors](#label-colors). |
| `[[commands]]` | empty | Custom commands. See [Custom commands](#custom-commands). |
| `[stats_hook]` | empty | A shell command that gets the PR counts after a refresh. See [Stats hook](#stats-hook). |

`refresh_interval`, `min_refresh_gap`, and `pr_poll_interval` use Go duration syntax, for example `90s` or `10m`. The value must be positive.
A path that starts with `~/` is relative to your home directory.

The color names are `failed`, `changes`, `reply`, `draft`, `conflict`, `pending`, `approved`, `accent`, `error`, `muted`, `selection`, `mark_new`, `mark_activity`, and `mark_commits`.
A color value is an ANSI number from 0 to 255 or `#rrggbb`. argus stops with an error for an unknown name or a bad value.

### Label colors

The Overview tab and the label filter picker (`L`) show each label name in its color.
`[label_colors]` sets the color of a label. The value is a quoted ANSI number from 0 to 255 or `#rrggbb`. Label names ignore case. Put a name with spaces in quotes.
argus stops with an error for a bad value, and for two names that differ only in case.

A label that is not in `[label_colors]` gets an automatic color: the color of a fixed palette that the fewest labels use. The label keeps this color, and it is the same in all repos.
argus saves the automatic colors in `label-colors.json` on each computer, so a label can have another color on another computer. To choose the color yourself, use `[label_colors]`.

## PR status

The list shows one status for each PR. The first rule that matches gives the status.

| Icon | Status | Rule |
|---|---|---|
| ✗ | CI failed | The check rollup is FAILURE or ERROR. |
| ✎ | Changes requested | The review decision is CHANGES_REQUESTED. |
| 💬 | Needs reply | An unresolved thread has a last comment that is not yours. |
| ◌ | Draft | The PR is a draft. |
| ⊘ | Conflict | The PR has a merge conflict. |
| ⇥ | In merge queue | GitHub has queued the PR for merging. |
| ✓ | Approved | The PR is APPROVED and CI is green. |
| ⏳ | Pending review | No other rule matches. |

## Change marks

A full refresh compares the new data with the data of the previous full refresh.
A PR row that changed gets colored `•` marks in the four columns at the start of the row.
The columns are, in order: New, Activity, Commits, and State.

| Mark | Color name | Default | Rule |
|---|---|---|---|
| New | `mark_new` | `208` (orange) | The PR is new, and GitHub created it after the previous full refresh. |
| Activity | `mark_activity` | `33` (blue) | The comment, review, or thread count went up, and the newest author is not you. Also a PR that is new in the list but older than the previous full refresh. |
| Commits | `mark_commits` | `135` (purple) | The head commit changed. |
| State | `approved` / `failed` | green / red | The check rollup changed to SUCCESS (green), or to FAILURE or ERROR (red). The review decision changed to APPROVED (green), or to CHANGES_REQUESTED (red). |

If one refresh gives a green and a red state change, the mark is red. A later refresh replaces the state color.
The marks of a PR add up across refreshes. They stay until the cursor leaves the PR row.
A folded section or repo group shows one `•` if a hidden PR has a mark.
The last line of the list pane is a legend of the mark colors. A list pane with less than three lines has no legend.
A `load more` page adds no marks.
argus keeps the marks in memory only. Each start of argus begins with no marks.

## Keys

The keys come from a keymap. You can change them in `~/.config/argus/keymap.toml`. See [Keymap](#keymap).
The tables show the default keys. `<leader>` is the leader key, `<Space>` by default.
An action works on the pane that has the focus.

Global keys:

| Key | Action | Description |
|---|---|---|
| `<C-r>` | `refresh` | Refresh now. |
| `?` | `help` | Show the help. |
| `q` | `quit` | Quit. argus asks first if a dialog has text that you did not send. |
| `<Tab>` | `focus_next` | Move the focus to the other pane. |
| `<S-Tab>` | `focus_prev` | Move the focus to the other pane. |
| `l`, `<Right>` | `next_tab` | Focus the current detail tab, then advance through Overview → Discussions → CI. Stop at CI. |
| `h`, `<Left>` | `prev_tab` | Show the previous tab. From Overview return to the list. In the list do nothing. |
| `]` | `next_pr` | Move the list cursor to the next PR and load it at once. |
| `[` | `prev_pr` | Move the list cursor to the previous PR and load it at once. |

`focus_left` and `focus_right` focus the list pane and the detail pane. They have no default key.
`next_pr` and `prev_pr` skip the section, group, and `load more` rows. They do not wrap. The tab and the focus stay.

These keys are fixed. The keymap cannot change them:

| Key | Effect |
|---|---|
| `<Esc>` | Clear the key prefix, close the help, or close the top dialog. |
| `<C-c>` | Quit. argus asks first if a dialog has text that you did not send. |

List pane:

| Key | Action | Description |
|---|---|---|
| `j`, `<Down>` | `down` | Move down. |
| `k`, `<Up>` | `up` | Move up. |
| `gg`, `<Home>` | `top` | Move to the top. |
| `G`, `<End>` | `bottom` | Move to the bottom. |
| `<C-d>` | `half_page_down` | Move a half page down. |
| `<C-u>` | `half_page_up` | Move a half page up. |
| `<PageDown>` | `page_down` | Move a page down. |
| `<PageUp>` | `page_up` | Move a page up. |
| `}` | `next_section` | Move to the next section. |
| `{` | `prev_section` | Move to the previous section. |
| `<Enter>` | `select` | Load the PR detail if it is not loaded, and move the focus to the detail pane. |
| `<leader>l` | `load` | Load the PR detail if it is not loaded. The focus stays in the list. |
| `za` | `toggle_fold` | Fold the repo group or the section. |
| `/` | `find` | Open the fuzzy finder. A PR number that matches no loaded PR offers a GitHub search. |
| `n` | `find_next` | Move the cursor to the next PR that the last finder query matches. |
| `N` | `find_prev` | Move the cursor to the previous PR that the last finder query matches. |
| `a` | `hide_approved` | Hide the approved PRs. |
| `d` | `hide_drafts` | Hide the draft PRs. |
| `b` | `bots` | Show all PRs, only bot PRs, or no bot PRs. |
| `u` | `author_filter` | Filter by author. |
| `s` | `label_sort` | Sort the PRs of each repo group by update time or by the first label. |
| `L` | `label_filter` | Filter by label. |
| `m` | `load_more` | Load 50 more PRs in an org or Personal section. |

The filter keys `a`, `d`, `b`, `u`, and `L` apply to every section except My PRs.
The sort key `s` applies to every section.
The detail pane follows the list cursor. On a section, group, or `load more` row, the pane keeps the last PR.
The status bar shows `preloading n/m` until no requests are queued or running.
`n` counts finished requests in this batch, including failures and superseded requests. `m` adds queued and running requests to that count.
argus preloads details for all PRs, including collapsed sections and newly loaded pages.
Up to two requests run at once. The focused PR gets the next free slot. Other PRs load in snapshot order.
A refresh keeps loading the selected PR even if you opened it through the finder outside the list.
Cached details appear immediately and survive full refreshes. argus reloads a PR when its update time or merge queue membership changes, after a targeted update such as a CI change, or after a successful local action.
During a reload, the pane hides outdated details and shows any load error.
Use `<Enter>` or `<leader>l` to load a PR or retry a failed request.
The list marks the PR in the detail pane with `●`.

The list shows the PRs of a GitHub stack (`gh stack`) together, in stack order.
The PR closest to the base branch comes first, and `┌`, `├`, and `└` connect the rows of the stack.
`[2/3]` after the number is the position of the PR in a stack of 3 PRs.
A PR of the stack that the list does not show leaves a gap in the positions.
The detail pane lists all PRs of the stack, marks the open PR with `›`, and shows the state of a merged or closed PR.

The fuzzy finder searches the PRs that the list shows after the filters. It also searches the folded groups and sections.
It matches the title, the number (`812` or `#812`), the repo, and the author.
`enter` moves the cursor to the PR, unfolds its group and section, and opens the PR. The focus moves to the detail pane.
The finder keeps the last query. The next `/` opens the finder with this query.
`n` and `N` move the list cursor to the next or the previous visible PR row that the last query matches. They work in both panes, and they wrap at the end of the list.
The detail pane follows the cursor. With no query or no match, the status bar shows a message.

The list loads only the newest PRs of each section, so the finder can miss an older PR.
A query can name a PR by number: `6505`, `#6505`, `repo#6505`, or `owner/repo#6505`. The repo and the owner match without case.
If no loaded PR has that number, the last row is `search GitHub for #6505`.
`enter` on that row sends one GitHub search over the configured orgs and your user. `repo#n` keeps only the PRs of that repo. `owner/repo#n` searches only that repo.
The search also finds closed and merged PRs. The row shows the state.
One match closes the finder and opens the PR. If the list does not show the PR, the list cursor stays, and the status bar shows `opened owner/repo#n (not in the list)`.
More matches replace the search row with one row for each PR. No match or an error shows a status message, and the finder stays open.
The action keys work on a PR that you open this way. `M` on a closed or merged PR shows "the PR is not open".

Detail pane:

The detail pane has three tabs. The tab bar on the first line shows `Overview  Discussions (N)  CI (N)`.

- Overview: the title, the status, the update time, the labels, the reviews, the merge state, the stack, and the description.
- Discussions: the review threads and the conversation. N is the number of threads, PR comments, and reviews with a body.
- CI: the checks. N is the number of checks.

The tab stays when you open another PR. Entering detail preserves scroll. Switching tabs keeps detail focused and starts at the top, bringing the current discussion header into view on Discussions.

| Key | Action | Description |
|---|---|---|
| `j`, `<Down>` | `down` | Scroll down one rendered line until the current item’s end is visible, then select the next item at its start. |
| `k`, `<Up>` | `up` | Scroll up one rendered line until the current item’s start is visible, then select the previous item at its end. |
| `J` | `next_item` | Jump directly to the next file or discussion header. |
| `K` | `prev_item` | Jump directly to the previous file or discussion header. |
| `gg`, `<Home>` | `top` | Scroll to the top. |
| `G`, `<End>` | `bottom` | Scroll to the bottom. |
| `<C-d>` | `half_page_down` | Scroll a half page down. |
| `<C-u>` | `half_page_up` | Scroll a half page up. |
| `<PageDown>` | `page_down` | Scroll a page down. |
| `<PageUp>` | `page_up` | Scroll a page up. |
| `}` | `next_section` | Move the list cursor to the next section. |
| `{` | `prev_section` | Move the list cursor to the previous section. |
| `w` | `toggle_diff_wrap` | Toggle full diff wrapping in focused Overview. |
| `za` | `toggle_fold` | Fold or open the current file, thread, comment, or review. |
| `<Enter>` | `select` | Fold or open the current file, thread, comment, or review. |
| `<leader>l` | `load` | Load the detail of the shown PR if it is not loaded. |
| `/` | `find` | Open the fuzzy finder. |
| `n` | `find_next` | Move the list cursor to the next PR of the last finder query. |
| `N` | `find_prev` | Move the list cursor to the previous PR of the last finder query. |

PR actions work in both panes. They act on the PR in the detail pane. The pane header shows the ref of that PR.
This PR is the PR under the cursor, or the last PR when the cursor is on a section, group, or `load more` row.
With no PR in the detail pane, the actions show "move the cursor to a PR".

| Key | Action | Description |
|---|---|---|
| `A` | `approve` | Approve. |
| `M` | `merge` | Merge. The dialog keeps the last merge method for each repo. If branch protection blocks the merge and the checks are pending, the dialog enables auto-merge. |
| `<leader>U` | `update_branch` | Update the branch. Merge the base branch into the head branch, or rebase the head branch on the base branch. |
| `<leader>R` | `request_review` | Request a review. Type to filter the users, `space` checks a user, and `enter` sends. These are dialog keys, so `space` is not the leader key here. The requested teams and bots stay. |
| `<leader>@` | `assign` | Assign users. The user list works as for `request_review`. |
| `<leader>f` | `rerun_failed` | Rerun the failed checks. |
| `<leader>F` | `rerun_all` | Rerun all checks. |
| `c` | `comment` | Comment. |
| `r` | `reply` | Reply to a thread. On a PR comment or a review, start a PR comment that quotes it. |
| `<leader>r` | `quote_reply` | Reply to a thread and quote its last comment. On a PR comment or a review, the same as `r`. |
| `+` | `reaction` | Add a reaction. |
| `x` | `resolve` | Resolve a thread. |
| `o` | `open` | Open the PR in the browser. |
| `y` | `copy_url` | Copy the PR URL to the clipboard. |
| `:` | `command` | Open the command line. |
| `p` | `claude` | Open a Claude `/pr` session. |
| `v` | `review` | Review with revdiff. |
| `<leader>C` | `ci_runs` | Show the CI runs of the default branch. The repo comes from the list cursor, not from the PR in the detail pane. See [Default-branch CI](#default-branch-ci). |

The plain keys `U`, `R`, `@`, `f`, `F`, and `C` have no binding.

In Discussions, each thread, PR comment and review is one item. In Overview, each diff file is one item, including both header rows when folded. When several items fit, `j` and `k` move the `›` marker one item at a time without scrolling. Navigation keeps folds unchanged and stops at either end. Outside the items, including in CI, these keys scroll one line at a time.

When the full diff fits, Overview starts with every file expanded. Press `J` to select the first file. The `›` marker follows the selection as you scroll. Press `za` or `Enter`, or click either the `---` or `+++` header, to switch between expanded (`▾`) and folded (`▸`). Both headers stay in the diff. Argus remembers fold choices for each file across resizes.

Each session starts with diff wrapping off. Overview shows one row per diff line and ends overflowing rows with `…`. Press `w` to wrap every line in full, including file headers, or press it again to truncate. The setting applies across PRs and to files opened from stats.

The fully expanded diff can fill up to 20 screens of detail content, excluding the tab bar. Argus counts each logical line once, including both file headers, regardless of wrapping or folds. Larger or incomplete diffs show collapsed file stats with an explanation. Select a file with `j`/`k` or `J`/`K` and press `Enter` or `za`, or click its header, to open the full patch regardless of size. If the patch is missing or incomplete, Argus fetches the file from GitHub at the merge base and PR head and computes the diff locally. No clone is needed. Binary files show a notice. If loading fails, fold and reopen the file to retry. Resizing recalculates the limit using cached data and keeps your fold choices.

The detail pane folds each thread, PR comment, and review to one line:

```
›▸ internal/gh/detail.go:93  ● · 3 comments · alice 2h ago: Use originalLine here
 ▸ cmd/argus/main.go:40 · outdated  ✓ Resolved · 1 comment · bob 3d ago: Done.
 ▸ carol commented · 1d ago: Looks good.
```

- A thread line shows the location, the state, the comment count, and the author, the age, and the first line of the last comment. `●` is an unresolved thread. `●` has the `reply` color when the last comment is not yours.
- An outdated thread shows the line where it started and `outdated`.
- Unresolved threads come first. Resolved threads show `✓ Resolved` with a muted header and muted author names.
- An open thread shows the last 4 lines of its diff hunk, then its comments.
- `Threads (100 of 134)` means that argus loaded only the first 100 threads.
- `›` marks the current item. `J` and `K` select items without wrapping. After a page scroll, if the current header leaves the screen, selection follows the top of the viewport.

`c`, `r`, and a quote reply show the Discussions tab. With no current item, item actions show the configured keys for opening Discussions or selecting an item. If only one item key is bound, the hint uses it. If a required step has no binding, the hint omits the key sequence. Empty Discussions show “No discussion items”.
A reply opens a text box under the last comment of the thread, so the thread stays on the screen. A PR comment (`c`) and a quote reply of a PR comment or a review open the box at the end of the Conversation list. The pane scrolls so the box stays on the screen. If the detail of the PR is not loaded, the box opens as a dialog.
While the box is open and the detail pane has the focus, all keys go to the box. `esc` closes it. An open box with text stays open: `r` or `c` on another item shows "send or close the open reply first".

The text box and the approve dialog:

- `enter` adds a new line, `ctrl+s` or `cmd+enter` sends, and `esc` cancels. The arrow keys, `home`, and `end` move the cursor.
- `cmd+enter` works when your terminal forwards Command as the Super modifier with Enter. If it sends plain Enter or intercepts the shortcut, use `ctrl+s`.
- `ctrl+e` opens the text in `$VISUAL`, `$EDITOR`, or `vi`. After you save and quit, the dialog shows the text read-only. Check it, then press `ctrl+s` or `cmd+enter` to send it or `ctrl+e` to edit it again. A failed editor keeps the text and shows the error.
- The dialog changes a typed or pasted tab to 4 spaces. To keep the tabs, for example in a `suggestion` block, write the text with `ctrl+e`.

`y` writes the URL to the clipboard with OSC 52. On macOS, `y` also runs `pbcopy`, because some terminals block OSC 52.

The mouse also works in the panes:

- A click focuses the pane.
- In the list, a click on a PR moves the cursor to it and loads its detail. A click on a section or a repo row folds it. A click on the `load more` row loads more PRs.
- In the detail pane, a click on the header of a thread, a comment, or a review folds it.
- The wheel scrolls the pane under the pointer. In the list, the cursor stays in the view.
- The mouse does nothing while a dialog or the help is open.

argus captures the mouse, so a plain drag does not select text.
To select text, hold `shift` while you drag. In iTerm2, hold `option`.

## Keymap

argus reads the keymap file `~/.config/argus/keymap.toml` at the start. A missing file gives the default keys.
The defaults are in [`internal/keymap/default.toml`](internal/keymap/default.toml). Its header lists each action and the fixed keys.
The file has the same format: an optional top-level `leader`, and one table `[normal]` with the bindings.

```toml
leader = ","

[normal]
"<C-a>" = "approve"
"<leader>u" = "update_branch"
"gp" = "claude"
```

- A key is a printable character (`g`, `G`, `+`), or a name in angle brackets: `<Space>`, `<Enter>`, `<Tab>`, `<S-Tab>`, `<BS>`, `<Up>`, `<Down>`, `<Left>`, `<Right>`, `<Home>`, `<End>`, `<PageUp>`, `<PageDown>`, `<lt>` (the `<` character), `<C-x>`, and `<A-x>`. `<leader>` is the leader key.
- A sequence of keys, for example `gg` or `<leader>U`, is one binding. A key that starts a longer sequence waits for the next key.
- A user binding replaces each default binding that has the same keys, that starts with the user keys, or that the user keys start with. For example, `"g" = "top"` replaces `gg`, and `gp` replaces nothing.
- Two user bindings must not conflict by this rule.
- `leader` moves all `<leader>` bindings, the defaults and yours, to the new key.
- `<Esc>` and `<C-c>` are fixed keys. A binding cannot use them.
- A dialog gets each key first, and its keys are fixed. The keymap and the key prefix work only when no dialog is open. One exception: a one-key `quit` binding quits from a dialog that does not use the key.

After a key that starts a sequence (for example `<Space>`, `g`, or `z`), argus waits 500 ms and then shows the which-key popup at the bottom of the screen.
The popup lists the next keys and their actions, with the custom commands behind the leader.
A key that completes no sequence clears the prefix and does nothing. `<Esc>` clears the prefix.
The `?` help builds its lines from the live keymap, so it shows your keys.

A bad keymap file stops the start with `keymap: <path>:<line>: <message>`.
The errors are a TOML syntax error, an unknown action, an unknown table, a bad key name, and a conflict between two user bindings.

## Default-branch CI

`<leader>C` (`<Space>C` by default) opens a dialog with the last 20 GitHub Actions runs of the default branch (for example, `main` or `master`).
The repo is the repo of the PR row or the repo group row under the list cursor. A folded group row also works.
On a section row or a `load more` row, `<leader>C` shows "move the cursor to a PR or a repo".

The dialog title is `CI · owner/name@<branch>`. Each row shows the status, the run number, the workflow, the title, the event, and the age.
argus drops a run from a fork branch with the same name, so the dialog can show fewer than 20 runs.
The dialog loads the runs when it opens. It does not refresh them by itself.
If the runs do not fit in the terminal, the dialog shows the runs around the cursor and the line `runs <first>-<last> of <count>`.

| Key | Action |
|---|---|
| `j` / `k`, `↓` / `↑` | Select a run. |
| `f` | Rerun the failed jobs of the run. |
| `F` | Rerun all jobs of the run. |
| `L` | Show the failed log in an agterm overlay. argus writes the output of `gh run view <id> --log-failed` to a temporary file and shows the file in `less -R`. The overlay shows the exit code of `gh`. |
| `o` | Open the run in the browser. |
| `ctrl+r` | Load the runs again. |
| `esc` | Close the dialog. |

`f` and `L` need a run with a failed conclusion: `failure`, `timed_out`, or `startup_failure`. For another run, the dialog shows "run #N has no failed jobs".
After a rerun, the status bar shows `<action>: done`, and the dialog loads the runs again. The new attempt shows as queued.
A second `f` or `F` while a rerun request runs does nothing.
An error shows in the dialog, and the runs stay. Outside agterm, `L` shows "log view requires agterm".

## Command line

`:` opens the command line in place of the status bar. The line lists matches for the current word
and shows a dim suggestion after the cursor. Press `Tab` to complete one word without adding a space.
Press `Tab` again to cycle through the matches. After the last match, the first one returns.

For example, `:r<Tab> cl<Tab> q<Tab>` gives `:review claude quick`.
Type the spaces yourself to move to the next word. Argus previews it as soon as the preceding word is complete.
`Enter` runs only the text you typed or accepted with `Tab`. The dim suggestion stays out of the command and history.
`Esc` closes the line.

`Up` recalls commands from this session, newest first. `Down` moves toward newer commands
until you reach the newest entry. Press `Down` once more to restore the exact text you had before the first `Up`.
You can edit a recalled command before pressing `Enter` to run it. History clears when Argus exits.

A command other than `:q` and `:queue` acts on the PR in the detail pane. The PR detail must be loaded.

| Command | Action |
|---|---|
| `:draft` | Convert the PR to a draft. A draft PR shows "already a draft". |
| `:ready` | Mark the draft PR ready for review. A PR that is not a draft shows "already ready". |
| `:close` | Close the PR without a merge. A PR that is not open shows "the PR is not open". |
| `:review <agent> <mode>` | Review the opened PR with `claude`, `pi` or `codex` in `full`, `quick` or `interactive` mode. |
| `:merge force` | Merge the PR and override the branch protection requirements (BLOCKED or BEHIND). The dialog shows a warning and never enables auto-merge. GitHub allows the merge only if you can bypass the requirements. |
| `:queue` | Show [merge queues](#merge-queues). Scroll with `j`/`k` or the arrow keys and press `esc` to return to the selected PR. |
| `:q` | Quit argus. If a dialog has unsent text, argus asks before it quits. |
| `:<name>` | Run the custom command with this name. |

An unknown name shows "unknown command: <name>".
The status bar shows the result of the command. After a success, the PR detail loads again, and argus starts a full refresh of the list.

## Merge queues

`:queue` lists queued PRs in position order for each repository and base branch represented in the loaded sections. A pair counts once even when several sections contain it. The read-only dialog includes queued PRs outside the list and updates while open.

argus reads all queue pages after a full refresh, a batch with at least one successful single-PR refresh, or loading more PRs. The status bar and agterm notifications show the same total, including `Queue 0` for empty queues. Queue changes alone send no notifications. If a read fails or a rate limit pause prevents completion, argus keeps the PR updates and shows `Queue unavailable` until a complete refresh succeeds.

## Custom commands

A `[[commands]]` table in the config adds one custom command.
The command runs a shell template in the local clone of the PR repository.

| Key | Default | Meaning |
|---|---|---|
| `name` | required | The name for the command line, `:<name>`. It must be unique, must have no space, and must not be `draft`, `ready`, `close`, `queue`, or `q`. |
| `key` | empty | An optional key sequence that runs the command, in the [keymap](#keymap) form: `"X"`, `"<C-t>"`, or `"<leader>x"`. It must not conflict with a keymap binding or with the key of another command: one must not start with the other. A Bubble Tea name such as `"ctrl+t"` is an error. Use `"<C-t>"`. The help shows the key under the PR actions, and the which-key popup shows a key behind the leader. |
| `mode` | `background` | `background` or `overlay`. |
| `run` | required | The shell template. |

The `run` template uses the Go `text/template` syntax with these fields:

| Field | Value |
|---|---|
| `{{.Owner}}` | The repo owner. |
| `{{.Repo}}` | The repo name. |
| `{{.Number}}` | The PR number. |
| `{{.URL}}` | The PR URL. |
| `{{.Branch}}` | The head branch. |
| `{{.Base}}` | The base branch. |
| `{{.Title}}` | The PR title. |

argus quotes each field as one shell word. Do not put quotes around a field.
argus stops with an error at the start if the template has a syntax error or an unknown field.

The modes:

- `background` runs `sh -c` with the template. The command gets no input, and argus keeps its output only for the status bar.
- `overlay` runs the template in an agterm overlay, and argus waits until the overlay closes. Use it for a command that needs input. After the command exits, the overlay shows the exit code and stays open until you press enter. The overlay uses the `PATH` of argus, so `gh` and `git` resolve as in your shell. Outside agterm, an overlay command shows "overlay commands require agterm".

On success, the status bar shows `<name>: done`. On a non-zero exit, it shows the last line of stderr, else the last line of stdout, else the exit code.

argus finds the clone as in the [review flow](#review-flow). If a worktree of the clone has the PR head branch checked out, the command runs in that worktree. Git does not check out a branch that another worktree has checked out. If no clone exists, argus asks before it clones the repo. Run the command again after the clone.

For example, this command checks out the stack of a `gh stack` PR and syncs it:

```toml
[[commands]]
name = "stack-sync"
mode = "overlay"
run = "gh stack checkout {{.Number}} && gh stack sync"
```

`gh stack sync` rebases and pushes the branches of the stack. It can ask for input, so the example uses `overlay`.

## Refresh and rate limit

The poller works in this sequence:

1. Every 60 seconds, or the `X-Poll-Interval` value, argus sends `GET /notifications` with `If-Modified-Since`. A `304` reply costs no rate limit.
2. A thread of a `200` reply is new if its `updated_at` is after the `Last-Modified` value of the previous reply. An older thread starts nothing, also if it is unread.
3. A new thread of a PR in the list reads that PR again at once (a single-PR refresh). This does not apply to the reasons `review_requested` and `assign`.
4. Any other new thread starts a full refresh. This refresh waits until `min_refresh_gap` passed since the start of the last full refresh.
5. Every `pr_poll_interval` (15 seconds), argus sends `GET repos/{owner}/{repo}/pulls/{number}` with `If-None-Match` for each PR in Needs my review and My PRs. While the check rollup of a PR is pending or expected, argus also sends `GET .../commits/{sha}/check-runs` and `GET .../commits/{sha}/status` with `If-None-Match`. A `304` reply costs no rate limit. A `200` reply runs a single-PR refresh of that PR.
6. A single-PR refresh costs one GraphQL query. It replaces the PR in each section, or removes a merged or closed PR. It keeps the "refreshed" time of the status bar.
7. After a `403` or `429` reply to an ETag poll, argus doubles the time to the next poll, up to `refresh_interval`. A poll with no error sets it back to `pr_poll_interval`. A failed poll does not change the backoff of the full refresh.
8. The `refresh_interval` timer and `ctrl+r` start a full refresh. `ctrl+r` does not wait for `min_refresh_gap` or for the backoff.
9. After a failed refresh, argus keeps the last data. It tries again after 1, 2, 4, 8, and then 10 minutes.
10. If fewer than 200 GraphQL points remain, argus stops the full refresh and the single-PR refresh until the rate limit resets. This also applies to `ctrl+r` and to a retry after a failed refresh.
11. `m` loads one more page of one section at once. It does not start a full refresh.

One search page of 20 PRs costs 11 GraphQL points. One page of 100 PRs costs 54 points.
These numbers come from a measurement on 2026-11-16 with the `rateLimit { cost }` field. Thus argus reads pages of 20.
The Needs my review and My PRs sections load all pages. An org section and the Personal section load 20 PRs, and `m` loads 20 more.
A refresh loads the same number of PRs that you loaded.

## Notifications

argus sends an agterm notification for these events:

| Event | Rule |
|---|---|
| Review requested | A PR is new in the review-requested scope or in the assignee scope. |
| Activity on my PR | The comment, review, or thread count went up, and the newest author is not you. |
| CI result on my PR | The check rollup changed from PENDING to SUCCESS, FAILURE, or ERROR. |

argus sends at most 5 notifications for each refresh. If there are more events, the fifth notification is one summary line.
On the first run, argus records the state and sends no notifications.

The `quiet_hours` key sets a daily period with no notifications, for example `"22:00-08:00"`.
The period starts at the first time and stops at the second time. If the second time is earlier, the period goes past midnight.
In the quiet period, argus records the state and drops the events. It does not send them after the period.
The two times must be different.

## Stats hook

The `[stats_hook]` table runs a shell command with four PR counts after each refresh.
Without the table, or with an empty `run`, argus runs no hook.

For example, this hook shows the counts in the agterm sidebar, on the line under the session row:

```toml
[stats_hook]
run = 'agtermctl session info --markdown "**{{.Review}}** review · {{.Waiting}} waiting · ^[{{.Ready}} ready](color: \"green\")" --target "$AGTERM_SESSION_ID"'
```

The `run` template uses the Go `text/template` syntax with these fields:

| Field | Value |
|---|---|
| `{{.Review}}` | The number of all PRs in the Needs my review section. |
| `{{.BotReview}}` | The number of PRs by bots in the Needs my review section. `Review` includes them. |
| `{{.Waiting}}` | The number of your PRs with the status pending review. |
| `{{.Ready}}` | The number of your PRs with the status approved. |

The fields are integers, so they need no shell quotes.
argus stops with an error at the start if the template has a syntax error or an unknown field.

The count rules:

- `Review` and `BotReview` count the PRs of the Needs my review section. The status of the PR has no effect.
- A PR author is a bot if GitHub gives the author type `Bot`, or if the login is in `bot_logins`. The bot filter uses the same rule.
- `Waiting` and `Ready` count the PRs of the My PRs section. The status comes from the rules in [PR status](#pr-status).
- A PR of the My PRs section with CI failed, changes requested, needs reply, a conflict, draft status, or in the merge queue counts as neither `Waiting` nor `Ready`.
- A PR of the My PRs section that matches no status rule, for example an approved PR with pending CI, counts as `Waiting`.

argus runs `sh -c` with the template. The command inherits the environment of argus, so `$AGTERM_SESSION_ID` is available.
argus runs the command on the first refresh and then only when a count changes.
After a non-zero exit, the status bar shows the exit code and stderr, and argus runs the command again on the next refresh.
argus stops the command after 30 seconds and shows the timeout as a failure.
The timeout stops only `sh`. A child process of a compound command, for example `a && b`, keeps running after the timeout.
argus also waits for a background child that keeps the output of the command open, for at most 30 seconds.
To start a background process from the hook, send its output to `/dev/null`.

## Review flow

`v` and `p` need a local clone of the repository.

1. argus finds the clone. It uses the `[repos]` path first, then the `[owners]` path `<dir>/<repo>`, then `<repo_root>/<owner>/<repo>`.
2. If no clone exists, argus asks before it clones the repo. The `clone_protocol` key selects `git clone` over SSH or `gh repo clone`. The clone goes to the first of these paths that the config sets.
3. argus fetches the PR head and the base branch. If `gh auth token` gives a token for github.com, the fetch uses `https://github.com/<owner>/<repo>.git` with that token (`gh auth git-credential`), so it does not need the SSH key. Without a `gh` token, argus fetches from the remote with its own URL. The base branch goes to the remote-tracking branch of the remote whose URL points at `github.com/<owner>/<repo>`. origin wins if more than one remote matches. If no remote matches, argus uses origin.
4. argus makes a detached worktree at `<clone>/.worktrees/argus-pr-<n>`. It moves an existing worktree to the new head only if the tree is clean. If the tree has changes, argus keeps the old commit and shows a warning.
5. Before the first worktree, argus adds `.worktrees/` to the `info/exclude` file of the clone. An error there shows a warning only.

The PR author controls the files of the worktree. So argus runs each git command with no git hooks and no fsmonitor.

`v` then opens revdiff in an agterm overlay on the diff from the merge base to the PR head:

- If you write annotations, argus opens the review dialog. Select Comment, Approve, or Request changes, and add a review body. Press `ctrl+s` or `cmd+enter` to submit.
- If you close revdiff with no annotations, argus asks: `No comments. Approve owner/repo#n?`. Add an optional body and press `ctrl+s` or `cmd+enter` to approve. The approval is for the commit that revdiff showed. If the PR head moved after the checkout, the dialog shows a warning. `esc` sends nothing.
- On your own PR, argus does not ask for approval, because GitHub refuses it. The status bar shows `no annotations`.
- If you have a pending review on the PR, GitHub refuses the approval. The dialog shows the error. Submit or delete the pending review on GitHub first.
- argus posts each annotation as one review thread. It supports line, line range, removed-line, and file-level annotations.
- A line comment outside every diff hunk goes into the review body as `path:L — text`. The dialog marks these comments.
- If the PR head moved after the checkout, the dialog shows a warning.
- If the submit fails, argus keeps the annotation file. The next `v` loads it into revdiff again.
- A retry reuses your pending review on GitHub and does not add a thread two times. If you edit or delete an annotation before the retry, argus deletes the old draft comment that it added. argus deletes a draft only if its text on GitHub is still the text that argus sent.
- If your pending review has a draft comment that argus did not add, or a draft that you changed on github.com, argus does not submit. Delete that draft or submit the pending review on GitHub first.
- argus never posts a second review automatically. If an earlier submit reached GitHub but its reply did not come back, the next submission posts nothing. If that review has the same commit, event, body, and comments, argus shows a success. Otherwise argus shows the review URL and keeps your annotations. Check that review on GitHub.
- `ctrl+x` in the review dialog asks for a confirmation, then discards the local annotations and the review file. It does not change GitHub.
- `esc` does not close the review dialog while the submit runs.

`p` opens a new agterm session in the `reviews` workspace. The session runs `claude --setting-sources user --strict-mcp-config '/pr <url>'` in the worktree through your login shell. `/pr` asks for the review mode.

- If an agterm session already works in the worktree, argus stops before the fetch and shows `a session is open already`.
- argus trusts a mise config file of the worktree (`mise.toml`, `mise.*.toml`, `.tool-versions`) only if the PR does not change it. argus compares the file with the merge base of the base branch and the PR head. It removes the trust from a changed file. argus skips this step if mise is not installed.
- claude loads only your user settings and starts no MCP server, so the `.claude/settings.json` and `.mcp.json` of the PR do not apply. The `CLAUDE.md` and the `.claude/commands` of the PR still reach claude.

`:review <agent> <mode>` uses the same worktree and session checks as `p`. Both arguments are required. For example, `:review codex quick` starts Codex with the single prompt `/pr <url> quick`. The chosen agent must be on your PATH. A custom command named `review` still runs with bare `:review`.

`argus pr [-agent claude|pi|codex] [-mode <mode>] <url>` opens a review from a shell or script.

- The default is `-agent claude`. Use `-agent pi` or `-agent codex` to start Pi or Codex interactively with a plain-language request to review the PR URL. Install the selected executable on your PATH. Pi and Codex receive only the prompt.
- The link must be `https://github.com/<owner>/<repo>/pull/<n>`. argus refuses any other text.
- `-mode` adds the review mode to the prompt. For example, `-mode interactive` sends Claude `/pr <url> interactive` or asks Pi or Codex for an interactive review. Without `-mode`, Claude's `/pr` asks for a mode and Pi and Codex receive no mode. Use only letters, digits, underscores and hyphens for the mode.
- The command does not need to run in agterm. The new session does not take the focus.
- If a session for the PR is open already, the command prints a message and exits with code 0.
- If the repository has no clone, the command stops with an error. Open argus and press `p` to clone it.

The built-in `p` always uses Claude. To bind Shift+P to Pi for the selected PR, add this [custom command](#custom-commands) to your config. Replace `pi` with `codex` to use Codex instead.

```toml
[[commands]]
name = "review-pi"
key = "P"
mode = "background"
run = "argus pr -agent pi {{.URL}}"
```

At the start, and then at each `refresh_interval`, argus removes each `argus-pr-*` worktree that has a clean tree and a merged or closed PR. argus never removes a worktree with changes. It also keeps a worktree that is the work directory of an open agterm session, so a review session stays usable if the author merges the PR during the review.

## State files

argus keeps its state in `~/.local/state/argus/`:

| File | Content |
|---|---|
| `seen.json` | The PR state of the last refresh. The notifications compare against it. |
| `merge-methods.json` | The last merge method for each repo. |
| `label-colors.json` | The automatic color of each label, by lowercase name. See [Label colors](#label-colors). |
| `pr-<owner>+<repo>+<n>.md` | The revdiff annotations of a review that is not submitted. |
| `pr-<owner>+<repo>+<n>.body.md` | The PR body for revdiff. |
| `pr-<owner>+<repo>+<n>.review.json` | The pending review of a submit, and the id, path, lines, and text of each draft comment that argus added to it. |

argus deletes the annotation file, the body file, and the review file after a successful submit and after `ctrl+x` in the review dialog.

## Open manual checks

These checks need real GitHub and agterm. Nobody did them yet.

- Run argus against real GitHub. Check the sections, the statuses, the filters, and load more.
- Merge a test PR with each allowed method and with auto-merge.
- Run `v` on a real PR. Add line, range, removed-line, and file-level annotations. Check the posted review on github.com.
- Run `v` with a state directory or a worktree path that has a space or a single quote. Check the revdiff arguments in the overlay.
- Run `p`. Check that Claude starts in the worktree with `/pr <url>` and finds `gh` and `git` with the fish login shell.
- Press `<Space>C` on a repo with a failed run on the default branch. Check the rows, `L`, `f`, and a repo with `master` as the default branch.
- Keep argus open for one hour. Check the notifications and the rate-limit use.

## Development

See [CLAUDE.md](CLAUDE.md) for the build, test, and lint commands.

The CI workflow runs the lint, the tests, and the build on each pull request and on each push to `main`.

To make a release, push a version tag on a commit of `main`:

```fish
git tag v0.1.0 origin/main
git push origin v0.1.0
```

The release workflow builds the binaries with GoReleaser and publishes the release.
The tag publishes the release at once, so push a tag only for a commit that you want to ship.
GoReleaser also writes the Homebrew cask to [asphodel-labs/homebrew-tap](https://github.com/asphodel-labs/homebrew-tap).
It pushes the cask over SSH with a deploy key that has write access to the tap repository.
The private key is the secret `HOMEBREW_TAP_SSH_KEY` in the `release` environment of this repository.

## Disclaimer

argus is provided "as is", without warranty of any kind. See the [LICENSE](LICENSE) for the full terms.

argus acts on GitHub with your `gh` login. Approve, merge, update branch, review requests, and the posted reviews change real pull requests. argus asks before it merges or submits a review, but you are responsible for each action that you confirm. argus is not affiliated with GitHub.

## License

argus is released under the [MIT License](LICENSE).
