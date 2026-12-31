package scheduler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func TestTaskRunWithNoNewProgress(t *testing.T) {
	d := testDB(t)
	s := New(d, 9001)
	t.Cleanup(s.Stop)
	repo := testRepo(t)
	bin := t.TempDir()
	// Exit successfully with a normal runner summary: that alone is not progress.
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho '{\"type\":\"turn.completed\",\"usage\":{\"output_tokens\":1}}'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	worker := &models.Agent{Name: "Worker", Slug: "worker", ArchetypeSlug: "worker", Runner: models.RunnerCodex, Model: "test-model", WorkingDir: repo, TimeoutSec: 10, Active: true}
	if err := d.CreateAgent(worker); err != nil {
		t.Fatal(err)
	}
	issue := &models.Issue{Key: "SO-71", Title: "Investigate", Status: models.StatusInProgress, AssigneeAgentID: &worker.ID}
	if err := d.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}
	// The issue worktree and discussion can contain progress from an earlier run.
	dir, _, err := s.issueWorktree(repo, issue.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "earlier.txt"), []byte("previous work\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateComment(&models.Comment{IssueKey: issue.Key, AgentID: &worker.ID, Author: worker.Name, Body: "previous update"}); err != nil {
		t.Fatal(err)
	}
	s.WakeAgent(worker, issue)
	s.wg.Wait()

	runs, err := d.ListRunsForIssue(issue.Key)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != models.RunStatusFailed || !strings.Contains(runs[0].FailureReason, "no progress") {
		t.Fatalf("wanted one unfinished run with an explanation, got %+v", runs)
	}
	comments, err := d.ListComments(issue.Key)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 || !strings.Contains(comments[1].Body, runs[0].ID) {
		t.Fatalf("expected one escalation naming the run, got %+v", comments)
	}
}

func TestTaskProgressUsesAssignedWorkerAndOpenIssue(t *testing.T) {
	s, f := newReviewFixture(t)
	i := &models.Issue{Key: "SO-2", Title: "Inspect", Status: models.StatusTodo, AssigneeAgentID: &f.worker.ID}
	if err := f.db.CreateIssue(i); err != nil {
		t.Fatal(err)
	}
	start, ok := s.taskProgress(i.Key, f.worker.ID)
	if !ok {
		t.Fatal("missing open task")
	}
	if _, ok := s.taskProgress(i.Key, f.reviewer.ID); ok {
		t.Fatal("tracked a review as assigned work")
	}
	add := func(a *models.Agent) {
		t.Helper()
		if err := f.db.CreateComment(&models.Comment{IssueKey: i.Key, AgentID: &a.ID, Author: a.Name, Body: "update"}); err != nil {
			t.Fatal(err)
		}
	}
	add(f.reviewer)
	if next, ok := s.taskProgress(i.Key, f.worker.ID); !ok || next != start {
		t.Fatal("counted someone else's comment")
	}
	add(f.worker)
	withComment, ok := s.taskProgress(i.Key, f.worker.ID)
	if !ok || withComment == start {
		t.Fatal("missed own comment")
	}
	i.Status = models.StatusInProgress
	if err := f.db.UpdateIssue(i); err != nil {
		t.Fatal(err)
	}
	if next, ok := s.taskProgress(i.Key, f.worker.ID); !ok || next == withComment {
		t.Fatal("missed status change")
	}
	i.Status = models.StatusInReview
	if err := f.db.UpdateIssue(i); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.taskProgress(i.Key, f.worker.ID); ok {
		t.Fatal("tracked a completed handoff")
	}
}
