package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/msoedov/mesa/internal/discord"
	"github.com/msoedov/mesa/internal/models"
	"github.com/msoedov/mesa/internal/telegram"
)

var (
	_ Notifier = (*telegram.Bot)(nil)
	_ Notifier = (*discord.Notifier)(nil)
)

type recordingNotifier struct {
	approvals chan string
	messages  chan string
}

func newRecordingNotifier() *recordingNotifier {
	return &recordingNotifier{
		approvals: make(chan string, 4),
		messages:  make(chan string, 4),
	}
}

func (r *recordingNotifier) SendWorkBlockApproval(blockID, title, goal, transition string) error {
	r.approvals <- blockID + "|" + title + "|" + goal + "|" + transition
	return nil
}

func (r *recordingNotifier) SendMessage(text string) error {
	r.messages <- text
	return nil
}

func TestAPINotifiersFanOutAndIgnoreNil(t *testing.T) {
	d := testDB(t)
	hub := NewSSEHub()
	defer hub.Close()

	first := newRecordingNotifier()
	second := newRecordingNotifier()
	var typedNilTelegram *telegram.Bot
	var typedNilDiscord *discord.Notifier

	api := NewAPI(d, hub, nil, nil, nil, typedNilTelegram, first, typedNilDiscord, second)
	if len(api.notifiers) != 2 {
		t.Fatalf("len(api.notifiers) = %d, want 2", len(api.notifiers))
	}

	caller := &models.Agent{ID: "caller-1", Name: "Caller", Slug: "caller", ArchetypeSlug: "pm"}
	worker := &models.Agent{ID: "worker-1", Name: "Worker", Slug: "worker", ArchetypeSlug: "backend", ReviewAgentID: &caller.ID}
	for _, ag := range []*models.Agent{caller, worker} {
		if err := d.CreateAgent(ag); err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}

	// 1. CreateWorkBlock fans out "proposed" approval to every active notifier.
	wbBody, _ := json.Marshal(map[string]string{
		"title": "Unify Notifiers",
		"goal":  "Single Notifier interface",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/work-blocks", bytes.NewReader(wbBody))
	rr := httptest.NewRecorder()
	api.CreateWorkBlock(rr, req.WithContext(withAgent(req.Context(), caller)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("CreateWorkBlock status = %d, want 201: %s", rr.Code, rr.Body.String())
	}
	var wb models.WorkBlock
	if err := json.NewDecoder(rr.Body).Decode(&wb); err != nil {
		t.Fatalf("decode work block: %v", err)
	}

	wantProposed := wb.ID + "|Unify Notifiers|Single Notifier interface|proposed"
	for idx, rec := range []*recordingNotifier{first, second} {
		select {
		case got := <-rec.approvals:
			if got != wantProposed {
				t.Errorf("notifier %d approval = %q, want %q", idx, got, wantProposed)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for proposed approval on notifier %d", idx)
		}
	}

	// 2. Completing the work block's issue fans out "ready_to_ship" approval.
	if err := d.UpdateWorkBlockStatus(wb.ID, models.WBStatusActive); err != nil {
		t.Fatalf("activate work block: %v", err)
	}
	issue := &models.Issue{
		Key:             "SO-100",
		Title:           "Finish refactor",
		Status:          models.StatusInProgress,
		AssigneeAgentID: &worker.ID,
		WorkBlockID:     &wb.ID,
	}
	if err := d.CreateIssue(issue); err != nil {
		t.Fatalf("create issue: %v", err)
	}

	doneReq := httptest.NewRequest(http.MethodPatch, "/api/v1/issues/"+issue.Key, strings.NewReader(`{"status":"done"}`))
	doneReq.SetPathValue("key", issue.Key)
	doneRec := httptest.NewRecorder()
	api.UpdateIssue(doneRec, doneReq.WithContext(withAgent(doneReq.Context(), worker)))
	if doneRec.Code != http.StatusOK {
		t.Fatalf("UpdateIssue(done) status = %d: %s", doneRec.Code, doneRec.Body.String())
	}

	wantReady := wb.ID + "|Unify Notifiers|Single Notifier interface|ready_to_ship"
	for idx, rec := range []*recordingNotifier{first, second} {
		select {
		case got := <-rec.approvals:
			if got != wantReady {
				t.Errorf("notifier %d ready approval = %q, want %q", idx, got, wantReady)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for ready_to_ship approval on notifier %d", idx)
		}
	}

	// 3. Exceeding max retries fans out stuck message to every active notifier.
	stuckIssue := &models.Issue{
		Key:             "SO-101",
		Title:           "Stuck task",
		Status:          models.StatusTodo,
		AssigneeAgentID: &worker.ID,
	}
	if err := d.CreateIssue(stuckIssue); err != nil {
		t.Fatalf("create stuck issue: %v", err)
	}
	for i := 0; i < 7; i++ {
		run := &models.Run{
			ID:       fmt.Sprintf("run-stuck-%d", i),
			AgentID:  worker.ID,
			IssueKey: &stuckIssue.Key,
			Mode:     "issue",
			Status:   models.RunStatusFailed,
		}
		if err := d.CreateRun(run); err != nil {
			t.Fatalf("create run %d: %v", i, err)
		}
	}

	stuckReq := httptest.NewRequest(http.MethodPatch, "/api/v1/issues/"+stuckIssue.Key, strings.NewReader(`{"status":"in_progress"}`))
	stuckReq.SetPathValue("key", stuckIssue.Key)
	stuckRec := httptest.NewRecorder()
	api.UpdateIssue(stuckRec, stuckReq.WithContext(withAgent(stuckReq.Context(), caller)))
	if stuckRec.Code != http.StatusOK {
		t.Fatalf("UpdateIssue(in_progress) status = %d: %s", stuckRec.Code, stuckRec.Body.String())
	}

	for idx, rec := range []*recordingNotifier{first, second} {
		select {
		case msg := <-rec.messages:
			if !strings.Contains(msg, "Issue SO-101 stuck after 7 runs") {
				t.Errorf("notifier %d message = %q, want stuck message", idx, msg)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for stuck message on notifier %d", idx)
		}
	}
}
