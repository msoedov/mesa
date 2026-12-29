package scheduler

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/msoedov/mesa/internal/models"
)

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, text)
	}
	return text, nil
}

// rootIssue walks up to the top-level issue. Sub-issues share its worktree so that
// reviewers and dependent tasks see each other's uncommitted work.
func (s *Scheduler) rootIssue(key string) (*models.Issue, error) {
	issue, err := s.db.GetIssue(key)
	seen := map[string]bool{}
	for err == nil && issue.ParentIssueKey != nil && !seen[issue.Key] {
		seen[issue.Key] = true
		parent, perr := s.db.GetIssue(*issue.ParentIssueKey)
		if perr != nil {
			break
		}
		issue = parent
	}
	return issue, err
}

// worktreeName names an issue's worktree directory and its mesa/ branch. The issue ID
// keeps a fresh database, or another project's, from matching an old SO-1.
func worktreeName(key, id string) string {
	return fmt.Sprintf("%s-%.8s", key, id)
}

// lockWorktree blocks until no other run holds the worktree of rootKey, then holds it
// for the caller. The returned func releases it.
func (s *Scheduler) lockWorktree(rootKey string) func() {
	s.worktreeMu.Lock()
	if s.worktreeLocks == nil {
		s.worktreeLocks = map[string]*sync.Mutex{}
	}
	m := s.worktreeLocks[rootKey]
	if m == nil {
		m = &sync.Mutex{}
		s.worktreeLocks[rootKey] = m
	}
	s.worktreeMu.Unlock()
	m.Lock()
	return m.Unlock
}

// issueWorktree returns the directory to run in and the commit to diff against.
// Directories that are not git repos with at least one commit are used in place.
func (s *Scheduler) issueWorktree(workingDir, issueKey string) (dir, base string, err error) {
	base, err = git(workingDir, "rev-parse", "HEAD")
	if err != nil {
		return workingDir, "HEAD", nil
	}
	top, err := git(workingDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	prefix, err := git(workingDir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", "", err
	}
	issue, err := s.rootIssue(issueKey)
	if err != nil {
		return "", "", fmt.Errorf("load issue %s: %w", issueKey, err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}

	name := worktreeName(issue.Key, issue.ID)
	branch := "mesa/" + name
	repo := fmt.Sprintf("%s-%x", filepath.Base(top), sha256.Sum256([]byte(top)))[:len(filepath.Base(top))+9]
	path := filepath.Join(home, ".mesa", "worktrees", repo, name)

	s.worktreeMu.Lock()
	defer s.worktreeMu.Unlock()

	if _, statErr := os.Stat(path); statErr != nil {
		if _, err := git(top, "worktree", "prune"); err != nil {
			return "", "", err
		}
		args := []string{"worktree", "add", "-b", branch, path, base}
		if _, err := git(top, "rev-parse", "--verify", "refs/heads/"+branch); err == nil {
			args = []string{"worktree", "add", path, branch}
		}
		if _, err := git(top, args...); err != nil {
			return "", "", err
		}
		s.logActivity("worktree_created", "issue", issue.Key, nil, path)
	}

	if mergeBase, err := git(path, "merge-base", "HEAD", base); err == nil {
		base = mergeBase
	}
	dir = filepath.Join(path, prefix)
	// The working dir may exist only as untracked files in the main checkout.
	return dir, base, os.MkdirAll(dir, 0o755)
}

// WorktreeInfo describes a mesa-managed git worktree.
type WorktreeInfo struct {
	Path       string
	Branch     string
	Dirty      bool
	Unmerged   bool
	IssueKey   string
	IssueOpen  bool
	IssueFound bool
	Reason     string
}

// SkipReason returns why the worktree should not be pruned, or "" if it is safe to remove.
func (w WorktreeInfo) SkipReason() string {
	if w.Dirty {
		return "dirty worktree (uncommitted, untracked, or ignored files)"
	}
	if w.Unmerged {
		return "branch has unmerged commits"
	}
	if w.IssueKey == "" {
		return "cannot determine issue for worktree"
	}
	if !w.IssueFound {
		return fmt.Sprintf("no issue %s with the worktree's ID in db", w.IssueKey)
	}
	if w.IssueOpen {
		return fmt.Sprintf("issue %s is still open", w.IssueKey)
	}
	return ""
}

func parseWorktreeIssueKey(name string) string {
	name = strings.TrimSpace(name)
	if len(name) < 10 {
		return ""
	}
	suffix := name[len(name)-9:]
	if suffix[0] != '-' {
		return ""
	}
	for _, c := range suffix[1:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	key := strings.TrimSpace(name[:len(name)-9])
	if key == "" {
		return ""
	}
	return key
}

func worktreeRepoDir(path string) string {
	commonDir, err := git(path, "rev-parse", "--git-common-dir")
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(path, commonDir)
	}
	return filepath.Dir(filepath.Clean(commonDir))
}

func defaultBranch(repoDir string) string {
	if ref, err := git(repoDir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "origin/"))
		if ref != "" {
			return ref
		}
	}
	for _, name := range []string{"main", "master"} {
		if _, err := git(repoDir, "rev-parse", "--verify", "refs/heads/"+name); err == nil {
			return name
		}
	}
	if b, err := git(repoDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		b = strings.TrimSpace(b)
		if b != "" && b != "HEAD" {
			return b
		}
	}
	return ""
}

func worktreeHasUnmergedCommits(path string) bool {
	repoDir := worktreeRepoDir(path)
	if repoDir == "" {
		return true
	}
	base := defaultBranch(repoDir)
	if base == "" {
		return true
	}
	out, err := git(path, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		out, err = git(path, "rev-list", "--count", "origin/"+base+"..HEAD")
		if err != nil {
			return true
		}
	}
	return strings.TrimSpace(out) != "0"
}

func removeWorktreeDir(path, repoDir string) error {
	if repoDir == "" {
		return fmt.Errorf("cannot determine main repository for worktree %s", path)
	}
	_, err := git(repoDir, "worktree", "remove", path)
	return err
}

// ScanWorktrees lists mesa-managed worktrees under ~/.mesa/worktrees.
// issueOpen returns the ID of the issue with the given key and whether it is still open.
// The ID is empty if there is no such issue.
func ScanWorktrees(home string, issueOpen func(key string) (id string, open bool, err error)) ([]WorktreeInfo, error) {
	pattern := filepath.Join(home, ".mesa", "worktrees", "*", "*")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	out := []WorktreeInfo{}
	for _, path := range matches {
		fi, err := os.Stat(path)
		if err != nil || !fi.IsDir() {
			continue
		}
		if _, err := git(path, "rev-parse", "--git-dir"); err != nil {
			continue
		}
		info := WorktreeInfo{Path: path}
		if branch, err := git(path, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
			info.Branch = strings.TrimSpace(branch)
		}
		name := filepath.Base(path)
		info.IssueKey = parseWorktreeIssueKey(name)
		if info.IssueKey == "" && strings.HasPrefix(info.Branch, "mesa/") {
			name = strings.TrimPrefix(info.Branch, "mesa/")
			info.IssueKey = parseWorktreeIssueKey(name)
		}
		status, err := git(path, "status", "--porcelain", "--ignored")
		if err != nil {
			info.Dirty = true
		} else {
			info.Dirty = strings.TrimSpace(status) != ""
		}
		info.Unmerged = worktreeHasUnmergedCommits(path)
		if info.IssueKey != "" && issueOpen != nil {
			id, open, ierr := issueOpen(info.IssueKey)
			if ierr != nil {
				info.IssueOpen = true
			} else if name == worktreeName(info.IssueKey, id) {
				info.IssueOpen = open
				info.IssueFound = true
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// PruneWorktrees removes safe mesa-managed worktrees and reports skipped ones.
// A worktree is skipped when it is dirty, has unmerged commits, or belongs to an open/unknown issue.
func PruneWorktrees(home string, issueOpen func(key string) (id string, open bool, err error)) (pruned, skipped []WorktreeInfo, err error) {
	infos, err := ScanWorktrees(home, issueOpen)
	if err != nil {
		return nil, nil, err
	}
	repoDirs := map[string]bool{}
	for _, info := range infos {
		reason := info.SkipReason()
		if reason != "" {
			info.Reason = reason
			skipped = append(skipped, info)
			continue
		}
		repoDir := worktreeRepoDir(info.Path)
		if err := removeWorktreeDir(info.Path, repoDir); err != nil {
			info.Reason = fmt.Sprintf("remove failed: %v", err)
			skipped = append(skipped, info)
			continue
		}
		if repoDir != "" && strings.HasPrefix(info.Branch, "mesa/") {
			_, _ = git(repoDir, "branch", "-d", info.Branch)
		}
		if repoDir != "" {
			repoDirs[repoDir] = true
		}
		pruned = append(pruned, info)
	}
	for repoDir := range repoDirs {
		_, _ = git(repoDir, "worktree", "prune")
	}
	return pruned, skipped, nil
}
