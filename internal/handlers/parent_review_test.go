package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func TestLastSubIssueMovesParentToReview(t *testing.T) {
	for _, last := range []string{"api", "dashboard"} {
		t.Run(last, func(t *testing.T) {
			ui, hub := newTestUI(t)
			api := NewAPI(ui.db, hub, nil, nil, nil, nil)
			events := make(chan string, 16)
			hub.clients[events] = struct{}{}
			worker := addAgent(t, ui, "eng", "backend")
			parent := &models.Issue{Key: "SO-1", Title: "Release", Status: models.StatusInProgress}
			for _, issue := range []*models.Issue{
				parent,
				{Key: "SO-2", Title: "Build", ParentIssueKey: &parent.Key, Status: models.StatusInProgress, AssigneeAgentID: &worker.ID},
				{Key: "SO-3", Title: "Test", ParentIssueKey: &parent.Key, Status: models.StatusBlocked, AssigneeAgentID: &worker.ID},
			} {
				if err := ui.db.CreateIssue(issue); err != nil {
					t.Fatal(err)
				}
			}

			patch := func(key, status string) {
				t.Helper()
				req := httptest.NewRequest(http.MethodPatch, "/api/v1/issues/"+key, strings.NewReader(`{"status":"`+status+`"}`))
				req.SetPathValue("key", key)
				w := httptest.NewRecorder()
				api.UpdateIssue(w, req.WithContext(withAgent(req.Context(), worker)))
				if w.Code != http.StatusOK {
					t.Fatalf("update %s: %d %s", key, w.Code, w.Body)
				}
			}
			checkParent := func(want string) {
				t.Helper()
				got, err := ui.db.GetIssue(parent.Key)
				if err != nil {
					t.Fatal(err)
				}
				if got.Status != want {
					t.Fatalf("parent status = %s, want %s", got.Status, want)
				}
			}

			patch("SO-2", models.StatusInReview)
			checkParent(models.StatusInProgress)
			if last == "api" {
				patch("SO-3", models.StatusDone)
			} else {
				req := httptest.NewRequest(http.MethodPost, "/issues/SO-3", strings.NewReader("status=in_review"))
				req.SetPathValue("key", "SO-3")
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("HX-Request", "true")
				w := httptest.NewRecorder()
				ui.IssueDetail(w, req)
				if w.Code != http.StatusNoContent {
					t.Fatalf("dashboard update: %d %s", w.Code, w.Body)
				}
			}
			checkParent(models.StatusInReview)

			// Saving a ready child again must not undo a manual reopen.
			if err := ui.db.UpdateIssue(parent); err != nil {
				t.Fatal(err)
			}
			patch("SO-2", models.StatusInReview)
			patch("SO-2", models.StatusDone)
			checkParent(models.StatusInProgress)

			parent.Status = models.StatusBlocked
			if err := ui.db.UpdateIssue(parent); err != nil {
				t.Fatal(err)
			}
			patch("SO-3", models.StatusInProgress)
			patch("SO-3", models.StatusDone)
			checkParent(models.StatusBlocked)

			var updates int
			for len(events) > 0 {
				if event := <-events; strings.HasPrefix(event, "event: issue_updated") && strings.Contains(event, `"key":"SO-1"`) {
					updates++
				}
			}
			if updates != 1 {
				t.Fatalf("got %d parent updates, want 1", updates)
			}
		})
	}
}
