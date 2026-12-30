package scheduler

import (
	"testing"
	"time"

	"github.com/msoedov/mesa/internal/db"
	"github.com/msoedov/mesa/internal/models"
)

func noopAgent(name, slug string) *models.Agent {
	return &models.Agent{
		Name: name, Slug: slug, ArchetypeSlug: "worker", Runner: models.RunnerNoop, Model: "noop",
		WorkingDir: ".", MaxTurns: 1, TimeoutSec: 10, Active: true,
	}
}

type reviewFixtureDB struct {
	db       *db.DB
	reviewer *models.Agent
	worker   *models.Agent
}

func newReviewFixture(t *testing.T) (*Scheduler, *reviewFixtureDB) {
	t.Helper()
	d := testDB(t)
	s := New(d, 9001)
	t.Cleanup(s.Stop)

	reviewer := noopAgent("Reviewer", "reviewer")
	reviewer.ArchetypeSlug = "ceo"
	if err := d.CreateAgent(reviewer); err != nil {
		t.Fatal(err)
	}
	worker := noopAgent("Worker", "worker")
	worker.ReportsTo = &reviewer.ID
	if err := d.CreateAgent(worker); err != nil {
		t.Fatal(err)
	}
	return s, &reviewFixtureDB{db: d, reviewer: reviewer, worker: worker}
}

func TestQueuedReviewWakesReviewerAfterTaskRun(t *testing.T) {
	s, f := newReviewFixture(t)
	issue := &models.Issue{Key: "SO-1", Title: "done work", Status: models.StatusDone, AssigneeAgentID: &f.worker.ID}
	if err := f.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}

	s.QueueReview(f.worker.ID, issue.Key)
	s.wakeReviewerAfterRun(f.worker.ID, issue.Key, "task")

	runs, err := f.db.ListRunsForAgent(f.reviewer.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("reviewer runs = %d, want 1", len(runs))
	}
	if runs[0].IssueKey == nil || *runs[0].IssueKey != issue.Key {
		t.Errorf("reviewer run issue = %v, want %s", runs[0].IssueKey, issue.Key)
	}

	// The queued request is consumed, so releasing it again starts no second review.
	s.wakeReviewerAfterRun(f.worker.ID, issue.Key, "task")
	runs, _ = f.db.ListRunsForAgent(f.reviewer.ID, 10)
	if len(runs) != 1 {
		t.Errorf("reviewer runs after duplicate release = %d, want 1", len(runs))
	}
}

func TestQueuedReviewIgnoredWhenIssueLeftReview(t *testing.T) {
	s, f := newReviewFixture(t)
	issue := &models.Issue{Key: "SO-2", Title: "still working", Status: models.StatusInProgress, AssigneeAgentID: &f.worker.ID}
	if err := f.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}

	s.QueueReview(f.worker.ID, issue.Key)
	s.wakeReviewerAfterRun(f.worker.ID, issue.Key, "task")

	runs, _ := f.db.ListRunsForAgent(f.reviewer.ID, 10)
	if len(runs) != 0 {
		t.Errorf("reviewer runs = %d, want 0 when the issue is not in review", len(runs))
	}
	s.reviewMu.Lock()
	pending := len(s.pendingReviews)
	s.reviewMu.Unlock()
	if pending != 0 {
		t.Errorf("pending reviews = %d, want 0 after the run consumed it", pending)
	}
}

func TestQueuedReviewOnlyReleasedForTaskRuns(t *testing.T) {
	s, f := newReviewFixture(t)
	issue := &models.Issue{Key: "SO-3", Title: "done work", Status: models.StatusDone, AssigneeAgentID: &f.worker.ID}
	if err := f.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}

	s.QueueReview(f.worker.ID, issue.Key)
	s.wakeReviewerAfterRun(f.worker.ID, issue.Key, "heartbeat")

	runs, _ := f.db.ListRunsForAgent(f.reviewer.ID, 10)
	if len(runs) != 0 {
		t.Fatalf("heartbeat run released a queued review")
	}
	s.wakeReviewerAfterRun(f.worker.ID, issue.Key, "task")
	runs, _ = f.db.ListRunsForAgent(f.reviewer.ID, 10)
	if len(runs) != 1 {
		t.Errorf("task run did not release the queued review: runs = %d", len(runs))
	}
}

func TestFinishedTaskRunReleasesQueuedReview(t *testing.T) {
	s, f := newReviewFixture(t)
	issue := &models.Issue{Key: "SO-4", Title: "done work", Status: models.StatusDone, AssigneeAgentID: &f.worker.ID}
	if err := f.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}

	s.QueueReview(f.worker.ID, issue.Key)
	runID := s.spawnAgent(f.worker, issue.Key, "task", "prompt")

	deadline := time.Now().Add(5 * time.Second)
	for {
		runs, _ := f.db.ListRunsForAgent(f.reviewer.ID, 10)
		if len(runs) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker run %s finished but reviewer was not woken", runID)
		}
		time.Sleep(10 * time.Millisecond)
	}
	run, err := f.db.GetRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != models.RunStatusCompleted {
		t.Fatalf("worker run status = %s, want completed", run.Status)
	}
}
