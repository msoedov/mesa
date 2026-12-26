package scheduler

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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

	// The issue ID keeps a fresh database from reusing branches of an old SO-1.
	name := fmt.Sprintf("%s-%.8s", issue.Key, issue.ID)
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
