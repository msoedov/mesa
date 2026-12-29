package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/msoedov/mesa/internal/models"
)

func TestIssueDetail_BoardCommentWakeHint(t *testing.T) {
	const hint = "Commenting saves your note without starting a new run. Use Ping or Restart to wake the assignee."
	cases := []struct {
		name, status       string
		assigned, wantHint bool
	}{
		{"assigned_todo", models.StatusTodo, true, true},
		{"assigned_in_progress", models.StatusInProgress, true, true},
		{"assigned_done", models.StatusDone, true, false},
		{"assigned_blocked", models.StatusBlocked, true, false},
		{"assigned_in_review", models.StatusInReview, true, false},
		{"unassigned_todo", models.StatusTodo, false, false},
		{"unassigned_in_progress", models.StatusInProgress, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := testDB(t)
			ui := testUI(t, d)
			wake := make(chan struct{}, 1)
			ui.wake = func(*models.Agent, *models.Issue) { wake <- struct{}{} }
			issue := &models.Issue{Key: "SO-1", Title: "Synthetic board note", Status: tc.status}
			if tc.assigned {
				agent := &models.Agent{Name: "Worker", Slug: "worker", ArchetypeSlug: "worker", Model: "sonnet", WorkingDir: "/tmp", MaxTurns: 50, TimeoutSec: 600, Active: true}
				if err := d.CreateAgent(agent); err != nil {
					t.Fatal(err)
				}
				issue.AssigneeAgentID = &agent.ID
			}
			if err := d.CreateIssue(issue); err != nil {
				t.Fatal(err)
			}
			render := func(location string) string {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, location, nil)
				req.SetPathValue("key", "SO-1")
				w := httptest.NewRecorder()
				ui.IssueDetail(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("GET status %d", w.Code)
				}
				return w.Body.String()
			}
			body := render("/issues/SO-1")
			if got := strings.Contains(body, hint); got != tc.wantHint {
				t.Errorf("initial wake hint present = %v, want %v", got, tc.wantHint)
			}
			if got := strings.Contains(body, `aria-describedby="comment-wake-hint"`); got != tc.wantHint {
				t.Errorf("comment description present = %v, want %v", got, tc.wantHint)
			}
			if !tc.wantHint {
				return
			}
			form := strings.NewReader("action=comment&body=Please+check+the+fixture")
			req := httptest.NewRequest(http.MethodPost, "/issues/SO-1", form)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetPathValue("key", "SO-1")
			w := httptest.NewRecorder()
			ui.IssueDetail(w, req)
			location := w.Header().Get("Location")
			redirect, err := url.Parse(location)
			if w.Code != http.StatusSeeOther || err != nil || redirect.Path != "/issues/SO-1" {
				t.Fatalf("POST returned %d, location %q", w.Code, location)
			}
			comments, err := d.ListComments("SO-1")
			if err != nil || len(comments) != 1 || comments[0].Body != "Please check the fixture" {
				t.Fatalf("comment was not stored once: %v, %v", comments, err)
			}
			got, err := d.GetIssue("SO-1")
			if err != nil || got.Status != tc.status {
				t.Fatalf("comment changed status: %v, %v", got, err)
			}
			runs, err := d.ListRunsForIssue("SO-1")
			if err != nil || len(runs) != 0 {
				t.Fatalf("unexpected runs: %v, %v", runs, err)
			}
			select {
			case <-wake:
				t.Fatal("comment unexpectedly called wake")
			case <-time.After(10 * time.Millisecond):
			}
			body = render(location)
			if !strings.Contains(body, hint) || !strings.Contains(body, "Please check the fixture") {
				t.Error("redirected page must show both the note and wake hint")
			}
		})
	}
}
