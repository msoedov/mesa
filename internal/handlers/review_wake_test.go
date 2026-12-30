package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/msoedov/mesa/internal/models"
)

func newReviewWakeAPI(t *testing.T) (*API, chan string, chan string) {
	t.Helper()
	d := testDB(t)
	hub := NewSSEHub()
	t.Cleanup(func() { hub.Close() })
	woken := make(chan string, 8)
	queued := make(chan string, 8)
	api := NewAPI(d, hub, nil, func(a *models.Agent, _ *models.Issue) {
		woken <- a.Slug
	}, nil, nil)
	api.SetReviewQueue(func(agentID, issueKey string) {
		queued <- agentID + "|" + issueKey
	})
	return api, woken, queued
}

func patchIssue(t *testing.T, api *API, key, apiKey, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/issues/"+key, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("key", key)
	w := httptest.NewRecorder()
	api.Auth(api.UpdateIssue)(w, req)
	return w
}

func startTaskRun(t *testing.T, api *API, agentID, issueKey string) {
	t.Helper()
	if err := api.db.CreateRun(&models.Run{
		AgentID: agentID, IssueKey: &issueKey, Mode: "task", Status: models.RunStatusRunning,
	}); err != nil {
		t.Fatalf("create run: %v", err)
	}
}

// expectNoSignal fails if the channel receives a value within 50ms.
func expectNoSignal(t *testing.T, what string, ch chan string) {
	t.Helper()
	select {
	case got := <-ch:
		t.Errorf("unexpected %s: %s", what, got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestUpdateIssue_QueuesReviewWhileAuthorRunIsActive(t *testing.T) {
	api, woken, queued := newReviewWakeAPI(t)
	worker, workerKey := createAgentWithKey(t, api.db, "Worker", "worker", "backend")
	qa, _ := createAgentWithKey(t, api.db, "QA", "qa", "qa")
	worker.ReviewAgentID = &qa.ID
	if err := api.db.UpdateAgent(worker); err != nil {
		t.Fatal(err)
	}
	issue := &models.Issue{Key: "SO-1", Title: "work", Status: models.StatusInProgress, AssigneeAgentID: &worker.ID}
	if err := api.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}
	startTaskRun(t, api, worker.ID, issue.Key)

	if w := patchIssue(t, api, issue.Key, workerKey, `{"status":"done","comment":"ready"}`); w.Code != http.StatusOK {
		t.Fatalf("PATCH done: status = %d, body = %s", w.Code, w.Body.String())
	}
	if got := <-queued; got != worker.ID+"|"+issue.Key {
		t.Fatalf("queued review = %q, want %q", got, worker.ID+"|"+issue.Key)
	}

	// Repeating the same status during the same run must not queue another review.
	if w := patchIssue(t, api, issue.Key, workerKey, `{"status":"done","comment":"again"}`); w.Code != http.StatusOK {
		t.Fatalf("repeat PATCH done: status = %d", w.Code)
	}
	expectNoSignal(t, "queued review from repeated PATCH", queued)
	expectNoSignal(t, "wake during the author's run", woken)
}

func TestUpdateIssue_SameStatusStartsNoReview(t *testing.T) {
	api, woken, queued := newReviewWakeAPI(t)
	worker, workerKey := createAgentWithKey(t, api.db, "Worker", "worker", "backend")
	qa, qaKey := createAgentWithKey(t, api.db, "QA", "qa", "qa")
	createAgentWithKey(t, api.db, "CEO", "ceo", "ceo")
	worker.ReviewAgentID = &qa.ID
	if err := api.db.UpdateAgent(worker); err != nil {
		t.Fatal(err)
	}
	issue := &models.Issue{Key: "SO-2", Title: "work", Status: models.StatusDone, AssigneeAgentID: &worker.ID}
	if err := api.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}

	// Author repeats the current status: no new review.
	if w := patchIssue(t, api, issue.Key, workerKey, `{"status":"done","comment":"repeat"}`); w.Code != http.StatusOK {
		t.Fatalf("author repeat: status = %d", w.Code)
	}
	// A reviewer repeating done with no active run is also not a new handoff.
	if w := patchIssue(t, api, issue.Key, qaKey, `{"status":"done","comment":"looks good"}`); w.Code != http.StatusOK {
		t.Fatalf("reviewer repeat: status = %d", w.Code)
	}
	expectNoSignal(t, "wake from a same-status PATCH", woken)
	expectNoSignal(t, "queued review from a same-status PATCH", queued)
}

func TestUpdateIssue_WakesReviewerAfterStatusChangeWithoutRun(t *testing.T) {
	api, woken, queued := newReviewWakeAPI(t)
	worker, workerKey := createAgentWithKey(t, api.db, "Worker", "worker", "backend")
	qa, _ := createAgentWithKey(t, api.db, "QA", "qa", "qa")
	worker.ReviewAgentID = &qa.ID
	if err := api.db.UpdateAgent(worker); err != nil {
		t.Fatal(err)
	}
	issue := &models.Issue{Key: "SO-3", Title: "work", Status: models.StatusInProgress, AssigneeAgentID: &worker.ID}
	if err := api.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}

	if w := patchIssue(t, api, issue.Key, workerKey, `{"status":"done"}`); w.Code != http.StatusOK {
		t.Fatalf("PATCH done: status = %d", w.Code)
	}
	expectNoSignal(t, "queued review without an active run", queued)
	select {
	case got := <-woken:
		if got != "qa" {
			t.Errorf("woken reviewer = %q, want qa", got)
		}
	case <-time.After(time.Second):
		t.Fatal("reviewer was not woken for the status change")
	}
}

func TestUpdateIssue_QueuesReviewerHandoffWhileReviewerRuns(t *testing.T) {
	api, woken, queued := newReviewWakeAPI(t)
	worker, _ := createAgentWithKey(t, api.db, "Worker", "worker", "backend")
	qa, qaKey := createAgentWithKey(t, api.db, "QA", "qa", "qa")
	ceo, _ := createAgentWithKey(t, api.db, "CEO", "ceo", "ceo")
	worker.ReviewAgentID = &qa.ID
	if err := api.db.UpdateAgent(worker); err != nil {
		t.Fatal(err)
	}
	qa.ReportsTo = &ceo.ID
	if err := api.db.UpdateAgent(qa); err != nil {
		t.Fatal(err)
	}
	issue := &models.Issue{Key: "SO-4", Title: "work", Status: models.StatusDone, AssigneeAgentID: &worker.ID}
	if err := api.db.CreateIssue(issue); err != nil {
		t.Fatal(err)
	}
	startTaskRun(t, api, qa.ID, issue.Key)

	if w := patchIssue(t, api, issue.Key, qaKey, `{"status":"done","comment":"passes"}`); w.Code != http.StatusOK {
		t.Fatalf("PATCH done: status = %d", w.Code)
	}
	if got := <-queued; got != qa.ID+"|"+issue.Key {
		t.Fatalf("queued handoff = %q, want %q", got, qa.ID+"|"+issue.Key)
	}
	expectNoSignal(t, "wake before the reviewer's run finished", woken)
}
