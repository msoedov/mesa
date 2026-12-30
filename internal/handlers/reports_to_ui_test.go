package handlers

import (
	"net/http"
	"strings"
	"testing"
)

func TestAgentUI_ReportsTo(t *testing.T) {
	ui, _ := newTestUI(t)
	ceo, lead, eng := addAgent(t, ui, "ceo", "ceo"), addAgent(t, ui, "lead", "qa"), addAgent(t, ui, "eng", "backend")

	// With no explicit reviewer, the selected manager receives finished work
	// instead of falling back to the CEO.
	tests := []struct {
		name, form string
		code       int
		manager    string
	}{
		{"set manager", "reports_to=" + lead.ID, http.StatusSeeOther, lead.ID},
		{"unrelated edit keeps manager", "name=eng", http.StatusSeeOther, lead.ID},
		{"self rejected", "reports_to=" + eng.ID, http.StatusBadRequest, lead.ID},
		{"unknown rejected", "reports_to=nope", http.StatusBadRequest, lead.ID},
		{"clear", "reports_to=", http.StatusSeeOther, ""},
		{"set ceo", "reports_to=" + ceo.ID, http.StatusSeeOther, ceo.ID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postForm(ui.AgentDetail, "eng", tt.form)
			a, _ := ui.db.GetAgentBySlug("eng")
			if w.Code != tt.code || ptrStrOrEmpty(a.ReportsTo) != tt.manager {
				t.Errorf("got %d manager=%q, want %d manager=%q", w.Code, ptrStrOrEmpty(a.ReportsTo), tt.code, tt.manager)
			}
		})
	}

	// Configure a manager again and verify reviewer resolution without an explicit reviewer.
	if w := postForm(ui.AgentDetail, "eng", "reports_to="+lead.ID); w.Code != http.StatusSeeOther {
		t.Fatalf("set manager: status = %d", w.Code)
	}
	a, _ := ui.db.GetAgentBySlug("eng")
	if a.ReviewAgentID != nil {
		t.Fatalf("expected no explicit reviewer, got %q", *a.ReviewAgentID)
	}
	reviewer, err := ui.db.GetReviewer(a.ID)
	if err != nil || reviewer.ID != lead.ID {
		t.Errorf("GetReviewer = %v, %v; want manager %s", reviewer, err, lead.ID)
	}

	// The edit form shows the selected manager, excludes the agent itself, and the
	// config panel displays who the agent reports to.
	page := getPage(ui.AgentDetail, "eng")
	body := page.Body.String()
	if page.Code != http.StatusOK {
		t.Fatalf("agent page: status = %d", page.Code)
	}
	selected := `<option value="` + lead.ID + `" selected>lead</option>`
	if !strings.Contains(body, `<option value="">None</option>`) || !strings.Contains(body, `name="reports_to"`) || !strings.Contains(body, selected) {
		t.Errorf("edit form missing reports_to dropdown/selection")
	}
	if strings.Contains(body, `<option value="`+eng.ID+`"`) {
		t.Errorf("reports_to dropdown offers the agent itself")
	}
	if !strings.Contains(body, `>Reports to</span><span class="text-ink2 truncate">lead</span>`) {
		t.Errorf("config panel does not display the manager")
	}
}
