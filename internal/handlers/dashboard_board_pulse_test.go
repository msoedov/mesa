package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

// Exercise the real dashboard handler, database queries and embedded templates.
func TestDashboard_BoardPulseTracksCEORuns(t *testing.T) {
	d := testDB(t)
	ui := testUI(t, d)

	check := func(step, want string, pulsing bool) {
		t.Helper()
		w := httptest.NewRecorder()
		ui.Dashboard(w, httptest.NewRequest("GET", "/dashboard", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200: %s", step, w.Code, w.Body)
		}
		body := w.Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("%s: dashboard missing %q", step, want)
		}
		for _, other := range []string{"No CEO agent is configured.", "The CEO agent is idle.", "The CEO agent has a run in progress."} {
			if other != want && strings.Contains(body, other) {
				t.Errorf("%s: unexpected pulse text %q", step, other)
			}
		}
		const id = `id="dashboard-board-pulse"`
		start := strings.Index(body, id)
		if start < 0 {
			t.Errorf("%s: Board Pulse has no independent refresh region", step)
			return
		}
		end := strings.Index(body[start:], `id="dashboard-stats"`)
		if end < 0 {
			t.Fatalf("%s: could not find end of Board Pulse section", step)
		}
		region := body[start : start+end]
		for _, attr := range []string{
			`hx-get="/dashboard"`,
			`hx-select="#dashboard-board-pulse"`,
			`hx-target="#dashboard-board-pulse"`,
			`hx-swap="outerHTML"`,
			"run-started from:body",
			"run-complete from:body",
			"agent-changed from:body",
		} {
			if !strings.Contains(region, attr) {
				t.Errorf("%s: pulse region missing %s", step, attr)
			}
		}
		if got := strings.Contains(region, "animate-ping"); got != pulsing {
			t.Errorf("%s: animation=%v, want %v", step, got, pulsing)
		}
	}

	check("empty organization", "No CEO agent is configured.", false)

	eng := &models.Agent{Name: "Engineer", Slug: "eng", ArchetypeSlug: "engineering", Runner: "dry_run", Active: true}
	if err := d.CreateAgent(eng); err != nil {
		t.Fatal(err)
	}
	engRun := &models.Run{AgentID: eng.ID, Status: models.RunStatusRunning, Mode: "heartbeat"}
	if err := d.CreateRun(engRun); err != nil {
		t.Fatal(err)
	}
	check("non-CEO running without CEO", "No CEO agent is configured.", false)

	// Use a different slug/name to make the archetype check explicit.
	ceo := &models.Agent{Name: "Chief", Slug: "chief", ArchetypeSlug: "ceo", Runner: "dry_run", Active: true}
	if err := d.CreateAgent(ceo); err != nil {
		t.Fatal(err)
	}
	check("CEO idle while engineer runs", "The CEO agent is idle.", false)

	ceoRun := &models.Run{AgentID: ceo.ID, Status: models.RunStatusRunning, Mode: "heartbeat"}
	if err := d.CreateRun(ceoRun); err != nil {
		t.Fatal(err)
	}
	check("CEO run starts", "The CEO agent has a run in progress.", true)

	if err := d.CompleteRun(ceoRun.ID, models.RunStatusCompleted, "", "", models.Run{}); err != nil {
		t.Fatal(err)
	}
	check("CEO completes while engineer still runs", "The CEO agent is idle.", false)

	if err := d.CompleteRun(engRun.ID, models.RunStatusCompleted, "", "", models.Run{}); err != nil {
		t.Fatal(err)
	}
	check("CEO configured with zero running agents", "The CEO agent is idle.", false)
}
