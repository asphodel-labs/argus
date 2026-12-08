// Package review prepares a local worktree for a PR review: it finds the
// clone, adds or moves the PR worktree, and removes old PR worktrees.
package review

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/model"
)

// worktreesDir is the directory inside a clone that holds the PR worktrees.
const worktreesDir = ".worktrees"

// worktreeName matches the directory name of a PR worktree.
var worktreeName = regexp.MustCompile(`^argus-pr-([0-9]+)$`)

// Worktrees finds the clones and manages the PR worktrees in them.
type Worktrees struct {
	Runner execx.Runner
	// RepoRoot is the root of the clone lookup: <RepoRoot>/<owner>/<repo>.
	RepoRoot string
	// Repos maps "owner/repo" to a clone directory. It overrides Owners and
	// RepoRoot.
	Repos map[string]string
	// Owners maps an owner to a root directory: <dir>/<repo>. It overrides
	// RepoRoot.
	Owners map[string]string
	// HTTPS true clones with `gh repo clone`, which uses the gh git
	// protocol. HTTPS false clones with git over SSH.
	HTTPS bool
	// Busy reports whether the PR worktree directory is in use, for
	// example as the work directory of an open agterm session. Cleanup
	// keeps a busy worktree, and also a worktree with a Busy error. Nil
	// means that no worktree is busy.
	Busy func(ctx context.Context, dir string) (bool, error)
	// FetchURL returns the URL that Setup fetches from with the gh
	// token. Nil means
	// https://github.com/<owner>/<repo>.git. Tests give a local repository.
	FetchURL func(repo model.Repo) string
}

// MissingClone is the error of a repository that has no local clone. The
// TUI asks the user before it calls Clone.
type MissingClone struct {
	// Repo is "owner/repo".
	Repo string
	// Dir is the directory that Clone clones into.
	Dir string
}

func (e *MissingClone) Error() string {
	return fmt.Sprintf("no clone of %s at %s", e.Repo, e.Dir)
}

// Worktree is the PR worktree that Setup prepared.
type Worktree struct {
	// Clone is the directory of the clone.
	Clone string
	// Dir is the directory of the worktree.
	Dir string
	// Remote is the remote whose remote-tracking branch of the base
	// branch Setup updated.
	Remote string
	// Dirty is true if the worktree has changes. Setup does not move a
	// dirty worktree to the new head.
	Dirty bool
	// ExcludeErr is the error of the .worktrees/ line in the info/exclude
	// file of the clone. It does not stop Setup. The caller shows it.
	ExcludeErr error
}

// cloneDir returns the clone directory of repo and whether a clone exists
// there. It tries the Repos override first, then the Owners root, then
// RepoRoot. With no clone, dir is the first of these paths that the config
// sets.
func (w *Worktrees) cloneDir(repo model.Repo) (dir string, ok bool) {
	var candidates []string
	if d := lookupFold(w.Repos, repo.FullName()); d != "" {
		candidates = append(candidates, d)
	}
	if d := lookupFold(w.Owners, repo.Owner); d != "" {
		candidates = append(candidates, filepath.Join(d, repo.Name))
	}
	candidates = append(candidates, filepath.Join(w.RepoRoot, repo.Owner, repo.Name))
	for _, d := range candidates {
		if isClone(d) {
			return d, true
		}
	}
	return candidates[0], false
}

// lookupFold returns m[key]. If m has no exact key, it returns the value of
// the first key that equals key without case. GitHub names ignore case.
func lookupFold(m map[string]string, key string) string {
	if v := m[key]; v != "" {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// isClone reports whether dir holds a .git directory or file.
func isClone(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// FindClone returns the clone directory of repo, or a *MissingClone error.
func (w *Worktrees) FindClone(repo model.Repo) (string, error) {
	dir, ok := w.cloneDir(repo)
	if !ok {
		return "", &MissingClone{Repo: repo.FullName(), Dir: dir}
	}
	return dir, nil
}

// Clone clones the missing repository. It runs `git clone` with the SSH
// URL, or `gh repo clone` if HTTPS is true.
func (w *Worktrees) Clone(ctx context.Context, c *MissingClone) error {
	if w.HTTPS {
		_, err := w.run(ctx, "gh", "repo", "clone", c.Repo, c.Dir)
		return err
	}
	_, err := w.run(ctx, "git", "clone", "git@github.com:"+c.Repo+".git", c.Dir)
	return err
}

// Dir returns the PR worktree directory <clone>/.worktrees/argus-pr-<n>.
// The directory can be missing. Dir returns a *MissingClone error if the
// repository has no clone.
func (w *Worktrees) Dir(pr model.PR) (string, error) {
	clone, err := w.FindClone(pr.Repo)
	if err != nil {
		return "", err
	}
	return filepath.Join(clone, worktreesDir, "argus-pr-"+strconv.Itoa(pr.Number)), nil
}

// Setup fetches the PR head and the base branch, then adds the PR worktree
// at <clone>/.worktrees/argus-pr-<n> in detached HEAD state. An existing
// worktree moves to the PR head only if its tree is clean. Setup returns a
// *MissingClone error if the repository has no clone.
func (w *Worktrees) Setup(ctx context.Context, pr model.PR) (Worktree, error) {
	if pr.HeadSHA == "" || pr.BaseRef == "" {
		return Worktree{}, errors.New("the PR has no head SHA or base branch")
	}
	dir, err := w.Dir(pr)
	if err != nil {
		return Worktree{}, err
	}
	clone := filepath.Dir(filepath.Dir(dir))
	remote, err := w.remote(ctx, clone, pr.Repo)
	if err != nil {
		return Worktree{}, err
	}
	refspecs := []string{
		"refs/pull/" + strconv.Itoa(pr.Number) + "/head",
		"+refs/heads/" + pr.BaseRef + ":refs/remotes/" + remote + "/" + pr.BaseRef,
	}
	// With a gh token, the fetch uses HTTPS with that token, not the URL
	// of the remote. An SSH key in a locked agent stops a fetch that has
	// no terminal, for example the fetch of `argus pr` from a styx hook.
	// The empty credential.helper removes the helpers of the user config.
	// Without a gh token, the fetch uses the remote.
	fetch := append([]string{"fetch", remote}, refspecs...)
	if w.ghToken(ctx) {
		fetch = append([]string{"-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential",
			"fetch", w.fetchURL(pr.Repo)}, refspecs...)
	}
	if _, err := w.git(ctx, clone, fetch...); err != nil {
		return Worktree{}, err
	}

	wt := Worktree{Clone: clone, Dir: dir, Remote: remote}
	_, err = os.Stat(wt.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := w.excludeWorktrees(ctx, clone); err != nil {
			wt.ExcludeErr = fmt.Errorf("add %s/ to info/exclude: %w", worktreesDir, err)
		}
		_, err = w.git(ctx, clone, "worktree", "add", "--detach", wt.Dir, pr.HeadSHA)
		return wt, err
	}
	if err != nil {
		return Worktree{}, err
	}

	// The directory is inside the clone. Without this check, git in a
	// directory that is not a worktree acts on the clone itself.
	listed, err := w.listWorktrees(ctx, clone)
	if err != nil {
		return Worktree{}, err
	}
	if !slices.ContainsFunc(listed, func(p string) bool { return samePath(p, wt.Dir) }) {
		return Worktree{}, fmt.Errorf("%s exists but is not a worktree of %s", wt.Dir, clone)
	}
	clean, err := w.isClean(ctx, wt.Dir)
	if err != nil {
		return Worktree{}, err
	}
	if !clean {
		wt.Dirty = true
		return wt, nil
	}
	_, err = w.git(ctx, wt.Dir, "checkout", "--detach", pr.HeadSHA)
	return wt, err
}

// ghToken reports whether gh has a token for github.com. It is false if
// gh is not installed or not logged in.
func (w *Worktrees) ghToken(ctx context.Context) bool {
	_, _, code, err := w.Runner.Run(ctx, "gh", "auth", "token", "--hostname", "github.com")
	return err == nil && code == 0
}

// fetchURL returns the URL that Setup fetches from with the gh token.
func (w *Worktrees) fetchURL(repo model.Repo) string {
	if w.FetchURL != nil {
		return w.FetchURL(repo)
	}
	return "https://github.com/" + repo.FullName() + ".git"
}

// remoteURL matches a remote URL of a GitHub repository, for example
// git@github.com:acme/api.git or https://github.com/acme/api.
var remoteURL = regexp.MustCompile(`(?:^|[@/])github\.com[:/]([^/]+)/([^/]+?)(?:\.git)?/?$`)

// remote returns the remote of the clone whose URL points at
// github.com/<owner>/<repo>. After `gh repo fork`, origin is the fork and
// the base repository is another remote. origin wins if more than one
// remote matches. remote returns "origin" if no remote matches, for
// example for a URL with an SSH host alias.
func (w *Worktrees) remote(ctx context.Context, clone string, repo model.Repo) (string, error) {
	stdout, _, code, err := w.Runner.Run(ctx, "git", append(safeGit(clone), "config", "--get-regexp", `^remote\..*\.url$`)...)
	if err != nil {
		return "", fmt.Errorf("run git config: %w", err)
	}
	// git config exits with code 1 if no key matches.
	if code != 0 && code != 1 {
		return "", fmt.Errorf("git config --get-regexp exited with code %d", code)
	}
	found := ""
	for line := range strings.SplitSeq(stdout, "\n") {
		key, url, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		m := remoteURL.FindStringSubmatch(url)
		if m == nil || !strings.EqualFold(m[1], repo.Owner) || !strings.EqualFold(m[2], repo.Name) {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
		if found == "" || name == "origin" {
			found = name
		}
	}
	if found == "" {
		return "origin", nil
	}
	return found, nil
}

// miseFiles are the git pathspecs of the mise config files.
var miseFiles = []string{"*mise.toml", "*mise.*.toml", "*.tool-versions"}

// TrustMise sets the mise trust of each mise config file of the worktree.
// mise asks to trust each config file of a new worktree. The PR author
// controls these files, and mise runs their env templates and hooks. So
// TrustMise trusts a file only if the PR does not change it: the file in
// the worktree is the same as the file at the merge base of the base
// branch and the PR head. It removes the trust from a changed file, so
// that a trust from an older commit goes. TrustMise does nothing if mise
// cannot start. It ignores a failed mise command.
func (w *Worktrees) TrustMise(ctx context.Context, wt Worktree, pr model.PR) error {
	out, err := w.git(ctx, wt.Dir, append([]string{"ls-files", "-z", "--"}, miseFiles...)...)
	if err != nil || out == "" {
		return err
	}
	base, err := w.MergeBase(ctx, wt.Dir, wt.Remote, pr.BaseRef, pr.HeadSHA)
	if err != nil {
		return err
	}
	// The diff against the work tree also shows local changes of a dirty
	// worktree.
	diff, err := w.git(ctx, wt.Dir, append([]string{"diff", "--name-only", "-z", base, "--"}, miseFiles...)...)
	if err != nil {
		return err
	}
	changed := strings.Split(diff, "\x00")
	for f := range strings.SplitSeq(out, "\x00") {
		if f == "" {
			continue
		}
		path := filepath.Join(wt.Dir, f)
		args := []string{"trust", "--quiet", path}
		if slices.Contains(changed, f) {
			args = []string{"trust", "--untrust", "--quiet", path}
		}
		if _, _, _, err := w.Runner.Run(ctx, "mise", args...); err != nil {
			return nil // mise is not installed.
		}
	}
	return nil
}

// excludeWorktrees appends the line ".worktrees/" to the info/exclude file
// of the clone, so that git status in the clone does not show the PR
// worktrees. It does nothing if a line already equals ".worktrees/" or
// "/.worktrees/". It makes the info directory and the file when they are
// missing, and it does not change the existing lines. `git rev-parse
// --git-path` finds the file also for a clone with a .git file.
func (w *Worktrees) excludeWorktrees(ctx context.Context, clone string) error {
	out, err := w.git(ctx, clone, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	path := strings.TrimSpace(out)
	if path == "" {
		return errors.New("git rev-parse --git-path info/exclude returned no path")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(clone, path)
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	line := worktreesDir + "/"
	for l := range strings.SplitSeq(string(data), "\n") {
		if l = strings.TrimRight(l, " \t\r"); l == line || l == "/"+line {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		line = "\n" + line
	}
	_, err = f.WriteString(line + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// MergeBase returns the merge base of <remote>/<base> and headSha.
func (w *Worktrees) MergeBase(ctx context.Context, worktree, remote, base, headSha string) (string, error) {
	out, err := w.git(ctx, worktree, "merge-base", remote+"/"+base, headSha)
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("git merge-base %s/%s %s returned no commit", remote, base, headSha)
	}
	return sha, nil
}

// StateFetcher gets the state of PRs. gh.Client implements it.
type StateFetcher interface {
	PRStates(ctx context.Context, refs []gh.PRRef) (map[gh.PRRef]gh.PRState, error)
}

// CleanupResult lists what Cleanup did.
type CleanupResult struct {
	// Removed are the worktree directories that Cleanup removed.
	Removed []string
	// Dirty are the worktrees of merged or closed PRs that have changes.
	// Cleanup keeps them.
	Dirty []string
	// Errs are the errors of single clones or worktrees. Cleanup goes on
	// after such an error.
	Errs []error
}

// prWorktree is one argus-pr-* worktree found by Cleanup.
type prWorktree struct {
	clone string
	dir   string
	ref   gh.PRRef
}

// Cleanup removes the argus-pr-* worktrees whose PR is merged or closed and
// whose tree is clean. It never removes a worktree with changes, and it
// uses `git worktree remove` without --force. ctx stops the state query.
// The git commands run to the end, so that a remove does not stop halfway.
func (w *Worktrees) Cleanup(ctx context.Context, states StateFetcher) (CleanupResult, error) {
	var res CleanupResult
	gitCtx := context.WithoutCancel(ctx)
	var found []prWorktree
	for _, c := range w.clonesWithWorktrees() {
		wts, err := w.prWorktrees(gitCtx, c.dir, c.repo)
		if err != nil {
			res.Errs = append(res.Errs, err)
			continue
		}
		found = append(found, wts...)
	}
	if len(found) == 0 {
		return res, nil
	}

	refs := make([]gh.PRRef, len(found))
	for i, wt := range found {
		refs[i] = wt.ref
	}
	got, err := states.PRStates(ctx, refs)
	if err != nil {
		return res, fmt.Errorf("get PR states: %w", err)
	}
	for _, wt := range found {
		if s := got[wt.ref]; s != gh.PRStateMerged && s != gh.PRStateClosed {
			continue
		}
		clean, err := w.isClean(gitCtx, wt.dir)
		if err != nil {
			res.Errs = append(res.Errs, err)
			continue
		}
		if !clean {
			res.Dirty = append(res.Dirty, wt.dir)
			continue
		}
		if w.Busy != nil {
			busy, err := w.Busy(ctx, wt.dir)
			if err != nil {
				res.Errs = append(res.Errs, err)
				continue
			}
			if busy {
				continue
			}
		}
		if _, err := w.git(gitCtx, wt.clone, "worktree", "remove", wt.dir); err != nil {
			res.Errs = append(res.Errs, err)
			continue
		}
		res.Removed = append(res.Removed, wt.dir)
	}
	return res, nil
}

// CleanupLoop runs Cleanup at once and then after each interval every,
// until ctx stops. It drops the results: nothing shows them.
func (w *Worktrees) CleanupLoop(ctx context.Context, states StateFetcher, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	// select picks at random if a tick and the stop are both ready, so
	// the loop also checks ctx before each run.
	for ctx.Err() == nil {
		_, _ = w.Cleanup(ctx, states)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// cloneRef is a clone directory and its repository.
type cloneRef struct {
	dir  string
	repo model.Repo
}

// clonesWithWorktrees returns the clones from Repos, from <Owners dir>/<repo>
// and from <RepoRoot>/<owner>/<repo> that have a .worktrees directory.
func (w *Worktrees) clonesWithWorktrees() []cloneRef {
	var out []cloneRef
	seen := map[string]bool{}
	add := func(dir string, repo model.Repo) {
		key := resolve(dir)
		if seen[key] {
			return
		}
		if info, err := os.Stat(filepath.Join(dir, worktreesDir)); err != nil || !info.IsDir() {
			return
		}
		seen[key] = true
		out = append(out, cloneRef{dir: dir, repo: repo})
	}
	for name, dir := range w.Repos {
		owner, repo, ok := strings.Cut(name, "/")
		if ok && owner != "" && repo != "" {
			add(dir, model.Repo{Owner: owner, Name: repo})
		}
	}
	for owner, root := range w.Owners {
		if owner == "" || root == "" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(root, "*", worktreesDir))
		for _, m := range matches {
			dir := filepath.Dir(m)
			add(dir, model.Repo{Owner: owner, Name: filepath.Base(dir)})
		}
	}
	if w.RepoRoot != "" {
		matches, _ := filepath.Glob(filepath.Join(w.RepoRoot, "*", "*", worktreesDir))
		for _, m := range matches {
			dir := filepath.Dir(m)
			add(dir, model.Repo{Owner: filepath.Base(filepath.Dir(dir)), Name: filepath.Base(dir)})
		}
	}
	return out
}

// prWorktrees returns the registered worktrees of the clone whose
// directory is <clone>/.worktrees/argus-pr-<n>.
func (w *Worktrees) prWorktrees(ctx context.Context, clone string, repo model.Repo) ([]prWorktree, error) {
	listed, err := w.listWorktrees(ctx, clone)
	if err != nil {
		return nil, err
	}
	parent := filepath.Join(clone, worktreesDir)
	var out []prWorktree
	for _, path := range listed {
		m := worktreeName.FindStringSubmatch(filepath.Base(path))
		if m == nil || !samePath(filepath.Dir(path), parent) {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		out = append(out, prWorktree{
			clone: clone,
			dir:   path,
			ref:   gh.PRRef{Owner: repo.Owner, Repo: repo.Name, Number: n},
		})
	}
	return out, nil
}

// listWorktrees returns the worktree paths of the clone from
// `git worktree list --porcelain`, in the order that git prints them.
func (w *Worktrees) listWorktrees(ctx context.Context, clone string) ([]string, error) {
	out, err := w.git(ctx, clone, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var paths []string
	for line := range strings.SplitSeq(out, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// isClean reports whether the worktree has no modified, staged, or
// untracked files. The flag overrides a status.showUntrackedFiles config.
func (w *Worktrees) isClean(ctx context.Context, dir string) (bool, error) {
	out, err := w.git(ctx, dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "", nil
}

// git runs git in dir with safeGit.
func (w *Worktrees) git(ctx context.Context, dir string, args ...string) (string, error) {
	return w.run(ctx, "git", append(safeGit(dir), args...)...)
}

// safeGit returns the first git arguments for a command in dir. The PR
// author controls the files of a PR worktree. A relative core.hooksPath
// (for example .githooks) or core.fsmonitor of the clone resolves in the
// worktree. So each git command runs with no hooks and no fsmonitor.
func safeGit(dir string) []string {
	return []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-C", dir}
}

// run runs the command and turns a non-zero exit code into an error.
func (w *Worktrees) run(ctx context.Context, name string, args ...string) (string, error) {
	stdout, stderr, code, err := w.Runner.Run(ctx, name, args...)
	cmd := name + " " + strings.Join(args, " ")
	if err != nil {
		return "", fmt.Errorf("run %s: %w", cmd, err)
	}
	if code != 0 {
		return "", fmt.Errorf("%s exited with code %d: %s", cmd, code, strings.TrimSpace(stderr))
	}
	return stdout, nil
}

// samePath reports whether the paths a and b name the same file. If both
// exist, it compares the files. So it also matches two paths that differ
// only in the letter case on a case-insensitive file system, for example
// a clone at backend that git lists as Backend. If a path does not exist,
// samePath compares the resolved paths.
func samePath(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	return resolve(a) == resolve(b)
}

// resolve returns the absolute path with the symbolic links resolved. It
// returns the cleaned path if the path does not exist.
func resolve(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}
