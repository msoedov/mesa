package scheduler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

// Sibling sub-issues share their top-level issue's worktree, so their runs must
// not execute at the same time.
func TestSiblingRunsDoNotOverlapInSharedWorktree(t *testing.T) {
	d := testDB(t)
	s := New(d, 9001)
	repo := testRepo(t)
	parent := "SO-1"
	addIssue(t, d, "SO-1", nil)
	addIssue(t, d, "SO-2", &parent)
	addIssue(t, d, "SO-3", &parent)

	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "runs.log")
	script := "#!/bin/sh\necho start $$ >> " + logPath + "\nsleep 0.3\necho end $$ >> " + logPath + "\n"
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	agent := &models.Agent{
		Name: "Codex", Slug: "codex", ArchetypeSlug: "worker",
		Runner: "codex", Model: "gpt-6.1-sol",
		WorkingDir: repo, MaxTurns: 10, TimeoutSec: 30, Active: true,
	}
	if err := d.CreateAgent(agent); err != nil {
		t.Fatal(err)
	}

	s.spawnAgent(agent, "SO-2", "task", "do sub-issue 2")
	s.spawnAgent(agent, "SO-3", "task", "do sub-issue 3")
	s.wg.Wait()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read run log: %v", err)
	}
	running := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		switch {
		case strings.HasPrefix(line, "start"):
			running++
		case strings.HasPrefix(line, "end"):
			running--
		}
		if running > 1 {
			t.Fatalf("sibling runs overlapped in one worktree: log=%q", string(data))
		}
	}
}
