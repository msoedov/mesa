package scheduler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/db"
	"github.com/msoedov/mesa/internal/models"
)

func testRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	os.Mkdir(filepath.Join(repo, "sub"), 0o755)
	os.WriteFile(filepath.Join(repo, "sub", "a.txt"), []byte("one\n"), 0o644)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "t"},
		{"config", "user.email", "t@localhost"},
		{"add", "."},
		{"commit", "-qm", "init"},
	} {
		if _, err := git(repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

func addIssue(t *testing.T, d *db.DB, key string, parent *string) {
	t.Helper()
	if err := d.CreateIssue(&models.Issue{Key: key, Title: key, Status: "todo", ParentIssueKey: parent}); err != nil {
		t.Fatal(err)
	}
}

func TestIssueWorktree(t *testing.T) {
	d := testDB(t)
	s := New(d, 9001)
	repo := testRepo(t)
	parent := "SO-1"
	addIssue(t, d, "SO-1", nil)
	addIssue(t, d, "SO-2", &parent)
	addIssue(t, d, "SO-3", nil)

	first, _, err := s.issueWorktree(repo, "SO-1")
	if err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()

	tests := []struct {
		name, workingDir, key, want string
		wantErr                     bool
	}{
		{"reused on rerun", repo, "SO-1", first, false},
		{"shared with sub-issue", repo, "SO-2", first, false},
		{"keeps subdirectory", filepath.Join(repo, "sub"), "SO-1", filepath.Join(first, "sub"), false},
		{"non-git dir used in place", plain, "SO-1", plain, false},
		{"unknown issue", repo, "SO-99", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := s.issueWorktree(tt.workingDir, tt.key)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("got %q, %v; want %q, wantErr %v", got, err, tt.want, tt.wantErr)
			}
		})
	}

	if other, _, _ := s.issueWorktree(repo, "SO-3"); other == first || other == "" {
		t.Errorf("unrelated issue got %q", other)
	}

	// Committed work shows in the diff and survives the directory being removed.
	os.WriteFile(filepath.Join(first, "sub", "a.txt"), []byte("two\n"), 0o644)
	if _, err := git(first, "commit", "-qam", "change"); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(first)
	dir, base, err := s.issueWorktree(repo, "SO-1")
	if err != nil {
		t.Fatal(err)
	}
	if diff := captureGitDiff(dir, base, nil); !strings.Contains(diff, "+two") {
		t.Errorf("diff = %q, want committed change", diff)
	}
	if status, _ := git(repo, "status", "--porcelain"); status != "" {
		t.Errorf("main checkout changed: %s", status)
	}
}

func TestCaptureGitDiffIncludesUntrackedFiles(t *testing.T) {
	repo := testRepo(t)
	for name, contents := range map[string]string{
		".gitignore":      "ignored.txt\n",
		"sub/a.txt":       "changed tracked file\n",
		"new file.txt":    "new root file\n",
		"sub/new.txt":     "new nested file\n",
		"sub/ignored.txt": "ignored contents\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := git(repo, "add", ".gitignore"); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(repo, ".git", "index")
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	diff := captureGitDiff(filepath.Join(repo, "sub"), "HEAD", nil)
	for _, line := range []string{"+changed tracked file", "+new root file", "+new nested file"} {
		if !strings.Contains(diff, line) {
			t.Errorf("diff does not include %q: %s", line, diff)
		}
	}
	if strings.Contains(diff, "ignored contents") {
		t.Errorf("diff includes ignored file: %s", diff)
	}
	after, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("capture changed the git index")
	}
}

func TestCaptureGitDiffSkipsPreexistingUntrackedFiles(t *testing.T) {
	repo := testRepo(t)
	write := func(name, contents string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("local-creds.txt", "secret\n")
	before := untrackedFiles(filepath.Join(repo, "sub"))
	write("local-creds.txt", "secret, edited\n")
	write("added.txt", "from the run\n")

	diff := captureGitDiff(repo, "HEAD", before)
	if !strings.Contains(diff, "+from the run") || strings.Contains(diff, "secret") {
		t.Errorf("diff = %s", diff)
	}
}

func TestCaptureGitDiffCapsUntrackedOutput(t *testing.T) {
	repo := testRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "large.txt"), []byte(strings.Repeat("added line\n", 12000)), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, complete := inspectGitDiff(repo, "HEAD", nil)
	if complete {
		t.Fatal("a truncated diff cannot be used as a complete progress snapshot")
	}
	const marker = "\n... (truncated at 100KB)"
	if len(diff) != 100*1024+len(marker) || !strings.HasSuffix(diff, marker) {
		t.Errorf("diff length = %d, missing expected 100KB truncated diff", len(diff))
	}
}

func TestCodexRunBudgetAndIsolation(t *testing.T) {
	d := testDB(t)
	s := New(d, 9001)
	repo := testRepo(t)
	addIssue(t, d, "SO-1", nil)
	issue, _ := d.GetIssue("SO-1")

	binDir := t.TempDir()
	os.WriteFile(filepath.Join(binDir, "codex"), []byte(`#!/bin/sh
echo changed > sub/a.txt
echo '{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":60,"output_tokens":5}}'
`), 0o755)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	agent := &models.Agent{
		Name: "Codex", Slug: "codex", ArchetypeSlug: "worker", Runner: "codex", Model: "gpt-6-luna",
		WorkingDir: repo, MaxTurns: 10, TimeoutSec: 10, Active: true,
	}
	d.CreateAgent(agent)
	if err := d.SetBudget(agent.ID, 1000, 0); err != nil {
		t.Fatal(err)
	}

	s.WakeAgent(agent, issue)
	s.wg.Wait()
	if tokens, _, _, _, _ := d.GetAgentUsage(agent.ID); tokens != 45 {
		t.Errorf("tokens = %d, want 45", tokens)
	}
	runs, _ := d.ListRunsForIssue("SO-1")
	if len(runs) != 1 || runs[0].Status != models.RunStatusCompleted || !strings.Contains(runs[0].Diff, "+changed") {
		t.Fatalf("runs = %+v", runs)
	}
	if status, _ := git(repo, "status", "--porcelain"); status != "" {
		t.Errorf("main checkout changed: %s", status)
	}

	if err := d.SetBudget(agent.ID, 45, 0); err != nil {
		t.Fatal(err)
	}
	s.WakeAgent(agent, issue)
	s.WakeAgentHeartbeat(agent)
	s.wg.Wait()
	if runs, _ := d.ListRunsForAgent(agent.ID, 10); len(runs) != 1 {
		t.Errorf("over-budget agent ran: %d runs, want 1", len(runs))
	}
}

func TestRunnerOverrideKeepsMatchingModel(t *testing.T) {
	tests := []struct{ runner, model, want string }{
		{"codex", "gpt-6-luna", "gpt-6-luna"},
		{"claude_code", "opus", models.RunnerModels["codex"][0]},
	}
	for _, tt := range tests {
		t.Run(tt.runner, func(t *testing.T) {
			d := testDB(t)
			s := New(d, 9001)
			s.SetOverrideModel("codex", models.RunnerModels["codex"][0])
			binDir := t.TempDir()
			makeStub(t, binDir, "codex")
			t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
			agent := &models.Agent{
				Name: "A", Slug: "a", ArchetypeSlug: "worker", Runner: tt.runner, Model: tt.model,
				WorkingDir: t.TempDir(), MaxTurns: 10, TimeoutSec: 10, Active: true,
			}
			d.CreateAgent(agent)
			s.WakeAgentHeartbeat(agent)
			s.wg.Wait()
			runs, _ := d.ListRunsForAgent(agent.ID, 1)
			if len(runs) != 1 || !strings.Contains(runs[0].Stdout, "--model "+tt.want+" ") {
				t.Errorf("runs = %+v, want model %s", runs, tt.want)
			}
		})
	}
}

func TestPruneWorktrees(t *testing.T) {
	d := testDB(t)
	s := New(d, 9001)
	repo := testRepo(t)

	addIssue(t, d, "SO-1", nil) // open (todo)
	addIssue(t, d, "SO-2", nil)
	addIssue(t, d, "SO-3", nil)
	addIssue(t, d, "SO-4", nil)
	// Mark SO-2,SO-3,SO-4 as done so they are eligible for prune by issue status.
	for _, key := range []string{"SO-2", "SO-3", "SO-4"} {
		iss, err := d.GetIssue(key)
		if err != nil {
			t.Fatal(err)
		}
		iss.Status = models.StatusDone
		if err := d.UpdateIssue(iss); err != nil {
			t.Fatal(err)
		}
	}

	openPath, _, err := s.issueWorktree(repo, "SO-1")
	if err != nil {
		t.Fatal(err)
	}
	cleanPath, _, err := s.issueWorktree(repo, "SO-2")
	if err != nil {
		t.Fatal(err)
	}
	dirtyPath, _, err := s.issueWorktree(repo, "SO-3")
	if err != nil {
		t.Fatal(err)
	}
	unmergedPath, _, err := s.issueWorktree(repo, "SO-4")
	if err != nil {
		t.Fatal(err)
	}

	// Make SO-3 dirty (untracked file).
	if err := os.WriteFile(filepath.Join(dirtyPath, "scratch.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Make SO-4 have an unmerged commit.
	if err := os.WriteFile(filepath.Join(unmergedPath, "sub", "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := git(unmergedPath, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := git(unmergedPath, "-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-qm", "unmerged"); err != nil {
		t.Fatal(err)
	}

	home := os.Getenv("HOME")
	issueOpen := func(key string) (string, bool, error) {
		iss, err := d.GetIssue(key)
		if err != nil {
			if err.Error() == "sql: no rows in result set" {
				return "", false, nil
			}
			return "", false, err
		}
		switch iss.Status {
		case models.StatusDone, models.StatusCancelled, models.StatusWontDo:
			return iss.ID, false, nil
		default:
			return iss.ID, true, nil
		}
	}

	infos, err := ScanWorktrees(home, issueOpen)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 4 {
		t.Fatalf("got %d worktrees, want 4", len(infos))
	}
	byPath := map[string]WorktreeInfo{}
	for _, info := range infos {
		byPath[info.Path] = info
	}
	if !byPath[dirtyPath].Dirty {
		t.Fatalf("expected dirty worktree to be reported dirty")
	}
	if byPath[cleanPath].Dirty {
		t.Fatalf("expected clean worktree to be reported clean")
	}
	if !byPath[unmergedPath].Unmerged {
		t.Fatalf("expected worktree with unmerged commit to be reported unmerged")
	}

	pruned, skipped, err := PruneWorktrees(home, issueOpen)
	if err != nil {
		t.Fatal(err)
	}

	prunedPaths := map[string]bool{}
	for _, wt := range pruned {
		prunedPaths[wt.Path] = true
	}
	skippedReasons := map[string]string{}
	for _, wt := range skipped {
		skippedReasons[wt.Path] = wt.Reason
	}

	if !prunedPaths[cleanPath] {
		t.Fatalf("clean closed worktree was not pruned: skipped=%v", skippedReasons)
	}
	if _, err := os.Stat(cleanPath); !os.IsNotExist(err) {
		t.Fatalf("clean worktree still exists, stat err=%v", err)
	}

	if prunedPaths[dirtyPath] {
		t.Fatal("dirty worktree was pruned")
	}
	if skippedReasons[dirtyPath] == "" {
		t.Fatal("dirty worktree missing skip reason")
	}
	if _, err := os.Stat(dirtyPath); err != nil {
		t.Fatalf("dirty worktree should remain: %v", err)
	}

	if prunedPaths[unmergedPath] {
		t.Fatal("unmerged worktree was pruned")
	}
	if skippedReasons[unmergedPath] == "" {
		t.Fatal("unmerged worktree missing skip reason")
	}
	if _, err := os.Stat(unmergedPath); err != nil {
		t.Fatalf("unmerged worktree should remain: %v", err)
	}

	if prunedPaths[openPath] {
		t.Fatal("open-issue worktree was pruned")
	}
	if skippedReasons[openPath] == "" {
		t.Fatal("open-issue worktree missing skip reason")
	}
	if _, err := os.Stat(openPath); err != nil {
		t.Fatalf("open-issue worktree should remain: %v", err)
	}
}

// closedIssues looks up issues in d and reports all of them as closed.
func closedIssues(d *db.DB) func(key string) (string, bool, error) {
	return func(key string) (string, bool, error) {
		iss, err := d.GetIssue(key)
		if err != nil {
			return "", false, nil
		}
		return iss.ID, false, nil
	}
}

func TestPruneWorktreesKeepsOtherProjects(t *testing.T) {
	repo := testRepo(t)
	d := testDB(t)
	other, err := db.Open(filepath.Join(t.TempDir(), "other.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	// Both projects have an SO-1. Only the one in d is closed.
	addIssue(t, d, "SO-1", nil)
	addIssue(t, other, "SO-1", nil)
	own, _, err := New(d, 9001).issueWorktree(repo, "SO-1")
	if err != nil {
		t.Fatal(err)
	}
	theirs, _, err := New(other, 9001).issueWorktree(repo, "SO-1")
	if err != nil {
		t.Fatal(err)
	}

	pruned, skipped, err := PruneWorktrees(os.Getenv("HOME"), closedIssues(d))
	if err != nil {
		t.Fatal(err)
	}
	if len(pruned) != 1 || pruned[0].Path != own {
		t.Errorf("pruned = %+v, want only %s", pruned, own)
	}
	if len(skipped) != 1 || skipped[0].Path != theirs {
		t.Errorf("skipped = %+v, want only %s", skipped, theirs)
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Errorf("worktree of the other project is gone: %v", err)
	}
}

func TestPruneWorktreesMatchesIssueID(t *testing.T) {
	tests := []struct {
		name, dir, branch string
		want              bool
	}{
		{"same issue", "SO-1-0a1b2c3d", "mesa/SO-1-0a1b2c3d", true},
		{"key with more dashes", "MY-APP-1-4e5f6071", "mesa/MY-APP-1-4e5f6071", true},
		{"another ID", "SO-1-99999999", "mesa/SO-1-99999999", false},
		{"another key's ID", "SO-1-4e5f6071", "mesa/SO-1-4e5f6071", false},
		{"uppercase ID", "SO-1-0A1B2C3D", "mesa/SO-1-0A1B2C3D", false},
		{"lowercase key", "so-1-0a1b2c3d", "mesa/so-1-0a1b2c3d", false},
		{"no ID", "SO-1", "mesa/SO-1", false},
		{"short ID", "SO-1-0a1b2c3", "mesa/SO-1-0a1b2c3", false},
		{"long ID", "SO-1-0a1b2c3d4", "mesa/SO-1-0a1b2c3d4", false},
		{"ID only in the branch", "moved", "mesa/SO-1-0a1b2c3d", true},
		{"another ID in the branch", "moved", "mesa/SO-1-99999999", false},
		{"another ID, matching branch", "SO-1-99999999", "mesa/SO-1-0a1b2c3d", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testRepo(t)
			d := testDB(t)
			for key, id := range map[string]string{
				"SO-1":     "0a1b2c3d-0000-4000-8000-000000000000",
				"MY-APP-1": "4e5f6071-0000-4000-8000-000000000000",
			} {
				if err := d.CreateIssue(&models.Issue{ID: id, Key: key, Title: key, Status: "done"}); err != nil {
					t.Fatal(err)
				}
			}
			home := os.Getenv("HOME")
			path := filepath.Join(home, ".mesa", "worktrees", "repo", tt.dir)
			if _, err := git(repo, "worktree", "add", "-b", tt.branch, path); err != nil {
				t.Fatal(err)
			}

			pruned, skipped, err := PruneWorktrees(home, closedIssues(d))
			if err != nil {
				t.Fatal(err)
			}
			if got := len(pruned) == 1; got != tt.want || len(pruned)+len(skipped) != 1 {
				t.Errorf("pruned = %+v, skipped = %+v, want pruned %v", pruned, skipped, tt.want)
			}
			if _, err := os.Stat(path); os.IsNotExist(err) != tt.want {
				t.Errorf("stat = %v, want removed %v", err, tt.want)
			}
		})
	}
}
