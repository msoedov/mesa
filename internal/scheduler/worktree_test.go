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
	if diff := captureGitDiff(dir, base); !strings.Contains(diff, "+two") {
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

	diff := captureGitDiff(filepath.Join(repo, "sub"), "HEAD")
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

func TestCaptureGitDiffCapsUntrackedOutput(t *testing.T) {
	repo := testRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "large.txt"), []byte(strings.Repeat("added line\n", 12000)), 0o644); err != nil {
		t.Fatal(err)
	}
	diff := captureGitDiff(repo, "HEAD")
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
