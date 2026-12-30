package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func postForm(h http.HandlerFunc, slug, form string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("slug", slug)
	req.SetPathValue("id", slug)
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func addAgent(t *testing.T, ui *UI, slug, archetype string) *models.Agent {
	t.Helper()
	a := &models.Agent{Name: slug, Slug: slug, ArchetypeSlug: archetype, Runner: "claude_code", Model: "opus",
		WorkingDir: ".", MaxTurns: 1, TimeoutSec: 1, Active: true}
	if err := ui.db.CreateAgent(a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOpenCodeModels(t *testing.T) {
	ui, _ := newTestUI(t)
	tests := []struct {
		name, script, body string
		code               int
	}{
		{"custom models", "#!/bin/sh\necho openai/gpt-4o\necho mine/custom\n", `["openai/gpt-4o","mine/custom"]`, 200},
		{"cli fails", "#!/bin/sh\nexit 1\n", `{"error":"opencode models: exit status 1"}`, 502},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "opencode"), []byte(tt.script), 0o755)
			t.Setenv("PATH", dir)
			w := httptest.NewRecorder()
			ui.OpenCodeModels(w, httptest.NewRequest("GET", "/", nil))
			if body := strings.TrimSpace(w.Body.String()); w.Code != tt.code || body != tt.body {
				t.Errorf("got %d %s, want %d %s", w.Code, body, tt.code, tt.body)
			}
		})
	}
}

func TestAgentUI_ReviewerAndOpenCodeModel(t *testing.T) {
	ui, _ := newTestUI(t)
	eng, qa := addAgent(t, ui, "eng", "backend"), addAgent(t, ui, "qa", "qa")
	// Cases run in order; rejected or absent values leave the agent alone.
	tests := []struct {
		name, form      string
		code            int
		reviewer, model string
	}{
		{"set reviewer", "review_agent_id=" + qa.ID, 303, qa.ID, "opus"},
		{"absent", "name=eng", 303, qa.ID, "opus"},
		{"self", "review_agent_id=" + eng.ID, 400, qa.ID, "opus"},
		{"unknown", "review_agent_id=nope", 400, qa.ID, "opus"},
		{"clear", "review_agent_id=", 303, "", "opus"},
		{"custom opencode model", "runner=opencode&model=mine/custom", 303, "", "mine/custom"},
		{"opencode default", "runner=opencode&model=", 303, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postForm(ui.AgentDetail, "eng", tt.form)
			a, _ := ui.db.GetAgentBySlug("eng")
			if w.Code != tt.code || ptrStrOrEmpty(a.ReviewAgentID) != tt.reviewer || a.Model != tt.model {
				t.Errorf("got %d reviewer=%q model=%q", w.Code, ptrStrOrEmpty(a.ReviewAgentID), a.Model)
			}
		})
	}
}

func TestAgentUI_CreateDryRunAgent(t *testing.T) {
	ui, _ := newTestUI(t)
	w := postForm(ui.ListAgents, "", "name=Dry+Bot&runner=dry_run&model=dry_run&archetype_slug=fullstack")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("create dry_run agent: status = %d, body = %s", w.Code, w.Body.String())
	}
	a, err := ui.db.GetAgentBySlug("dry-bot")
	if err != nil {
		t.Fatalf("GetAgentBySlug: %v", err)
	}
	if a.Runner != models.RunnerDryRun || a.Model != "dry_run" {
		t.Errorf("runner/model = %s/%s, want dry_run/dry_run", a.Runner, a.Model)
	}
}

func getPage(h http.HandlerFunc, slug string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("slug", slug)
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func TestAgentUI_FormsOfferDryRun(t *testing.T) {
	ui, _ := newTestUI(t)
	addAgent(t, ui, "eng", "backend")
	dry := addAgent(t, ui, "dry", "backend")
	dry.Runner, dry.Model = models.RunnerDryRun, "dry_run"
	if err := ui.db.UpdateAgent(dry); err != nil {
		t.Fatal(err)
	}
	option := `<option value="dry_run"`

	create := getPage(ui.ListAgents, "")
	if create.Code != http.StatusOK || !strings.Contains(create.Body.String(), option) {
		t.Errorf("create form: status = %d, dry_run option present = %v",
			create.Code, strings.Contains(create.Body.String(), option))
	}

	edit := getPage(ui.AgentDetail, "eng")
	if edit.Code != http.StatusOK || !strings.Contains(edit.Body.String(), option) {
		t.Errorf("edit form: status = %d, dry_run option present = %v",
			edit.Code, strings.Contains(edit.Body.String(), option))
	}
	if strings.Contains(edit.Body.String(), option+" selected") {
		t.Error("edit form of a claude_code agent preselects dry_run")
	}

	// The option is the one that is selected for an agent that uses it.
	edit = getPage(ui.AgentDetail, "dry")
	if !strings.Contains(edit.Body.String(), option+" selected") {
		t.Error("edit form of a dry_run agent does not preselect dry_run")
	}
}

func TestAgentUI_DisallowedToolsRunnerScope(t *testing.T) {
	const hint = "Only Claude Code enforces Disallowed Tools. Other runners ignore this setting."
	ui, _ := newTestUI(t)
	agent := addAgent(t, ui, "eng", "backend")
	agent.Runner = models.RunnerCodex
	agent.DisallowedTools = []string{"Bash", "Write"}
	if err := ui.db.UpdateAgent(agent); err != nil {
		t.Fatal(err)
	}

	w := getPage(ui.AgentDetail, agent.Slug)
	if w.Code != http.StatusOK {
		t.Fatalf("agent detail: status = %d", w.Code)
	}
	display, edit, ok := strings.Cut(w.Body.String(), "Edit Config")
	if !ok {
		t.Fatal("missing Edit Config section")
	}
	edit, _, _ = strings.Cut(edit, "</form>")
	for _, tc := range []struct{ name, section, value string }{
		{"config display", display, "Bash, Write"},
		{"edit form", edit, `value="Bash,Write"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, field, ok := strings.Cut(tc.section, "Disallowed Tools")
			if !ok || !strings.Contains(field, tc.value) {
				t.Fatalf("missing Disallowed Tools setting with %q", tc.value)
			}
			if !strings.Contains(field, hint) {
				t.Errorf("missing runner scope hint %q", hint)
			}
		})
	}
}

func TestWakeReviewerForIssue(t *testing.T) {
	ui, sse := newTestUI(t)
	ceo, eng := addAgent(t, ui, "ceo", "ceo"), addAgent(t, ui, "eng", "backend")
	ui.db.CreateIssue(&models.Issue{Key: "SO-1", Title: "t", Status: "done"})
	tests := []struct {
		name, agentID, want string
	}{
		{"engineer goes to CEO", eng.ID, "ceo"},
		{"CEO does not review itself", ceo.ID, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			woken := ""
			api := NewAPI(ui.db, sse, ui.tmpl, func(a *models.Agent, _ *models.Issue) { woken = a.Slug }, nil, nil)
			api.wakeReviewerForIssue(tt.agentID, "SO-1")
			if woken != tt.want {
				t.Errorf("woken = %q, want %q", woken, tt.want)
			}
		})
	}
}

func TestCronUI_Frequency(t *testing.T) {
	ui, _ := newTestUI(t)
	a := addAgent(t, ui, "eng", "backend")
	base := "agent_id=" + a.ID + "&task=x&frequency="
	if w := postForm(ui.ListCrons, "", base+"hourly"); !strings.Contains(w.Header().Get("Location"), "error=invalid") {
		t.Errorf("invalid frequency redirected to %q", w.Header().Get("Location"))
	}
	postForm(ui.ListCrons, "", base+"45m")
	jobs, _ := ui.db.ListCronJobs()
	if len(jobs) != 1 || jobs[0].Frequency != "45m" {
		t.Fatalf("jobs = %+v", jobs)
	}
	for _, tt := range []struct{ in, want string }{{"bad", "45m"}, {"3d", "3d"}} {
		postForm(ui.CronAction, jobs[0].ID, "action=update&frequency="+tt.in)
		if job, _ := ui.db.GetCronJob(jobs[0].ID); job.Frequency != tt.want {
			t.Errorf("after update %q: frequency = %q, want %q", tt.in, job.Frequency, tt.want)
		}
	}
}

func TestCanUpdateIssue(t *testing.T) {
	ui, sse := newTestUI(t)
	api := NewAPI(ui.db, sse, ui.tmpl, nil, nil, nil)
	ceo, qa, eng, other := addAgent(t, ui, "ceo", "ceo"), addAgent(t, ui, "qa", "qa"), addAgent(t, ui, "eng", "backend"), addAgent(t, ui, "other", "backend")
	eng.ReviewAgentID = &qa.ID
	if err := ui.db.UpdateAgent(eng); err != nil {
		t.Fatal(err)
	}
	assigned, unassigned := &models.Issue{AssigneeAgentID: &eng.ID}, &models.Issue{}
	for _, tt := range []struct {
		agent *models.Agent
		issue *models.Issue
		want  bool
	}{
		{eng, assigned, true}, {qa, assigned, true}, {ceo, assigned, true}, {other, assigned, false},
		{qa, unassigned, false}, {ceo, unassigned, true},
	} {
		if got := api.canUpdateIssue(tt.agent, tt.issue); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.agent.Slug, got, tt.want)
		}
	}
}
