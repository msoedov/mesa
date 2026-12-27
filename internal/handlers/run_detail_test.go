package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/msoedov/mesa/internal/models"
)

func TestRunDetail_Breadcrumb(t *testing.T) {
	d := testDB(t)
	ui := testUI(t, d)

	// 1. Create Agent
	agent := &models.Agent{
		ID:   uuid.New().String(),
		Name: "Test Agent",
		Slug: "test-agent",
	}
	d.CreateAgent(agent)

	// 2. Create Parent Issue
	parent := &models.Issue{
		ID:    uuid.New().String(),
		Key:   "SO-100",
		Title: "Parent Issue",
	}
	d.CreateIssue(parent)

	// 3. Create Child Issue
	child := &models.Issue{
		ID:             uuid.New().String(),
		Key:            "SO-101",
		Title:          "Child Issue",
		ParentIssueKey: ptr("SO-100"),
	}
	d.CreateIssue(child)

	// 4. Create Run for Child Issue
	run := &models.Run{
		ID:       uuid.New().String(),
		AgentID:  agent.ID,
		IssueKey: ptr("SO-101"),
		Status:   "completed",
	}
	d.CreateRun(run)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	req.SetPathValue("id", run.ID)
	w := httptest.NewRecorder()

	ui.RunDetail(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	body := w.Body.String()

	// Verify Agent link
	if !strings.Contains(body, "/agents/test-agent") {
		t.Error("body missing agent link")
	}
	if !strings.Contains(body, "Test Agent") {
		t.Error("body missing agent name")
	}

	// Verify Parent Issue link
	if !strings.Contains(body, "/issues/SO-100") {
		t.Error("body missing parent issue link /issues/SO-100")
	}
	if !strings.Contains(body, "SO-100") {
		t.Error("body missing parent issue key SO-100")
	}

	// Verify Child Issue link
	if !strings.Contains(body, "/issues/SO-101") {
		t.Error("body missing child issue link /issues/SO-101")
	}
	if !strings.Contains(body, "SO-101") {
		t.Error("body missing child issue key SO-101")
	}

	// Verify Run text
	if !strings.Contains(body, "Run") {
		t.Error("body missing 'Run' text")
	}
	if !strings.Contains(body, run.ID[:8]) {
		t.Errorf("body missing run ID %s", run.ID[:8])
	}
}

func TestRunDetail_Breadcrumb_NoParent(t *testing.T) {
	d := testDB(t)
	ui := testUI(t, d)

	// 1. Create Agent
	agent := &models.Agent{
		ID:   uuid.New().String(),
		Name: "Test Agent",
		Slug: "test-agent",
	}
	d.CreateAgent(agent)

	// 2. Create Issue with NO parent
	issue := &models.Issue{
		ID:    uuid.New().String(),
		Key:   "SO-200",
		Title: "Independent Issue",
	}
	d.CreateIssue(issue)

	// 3. Create Run for Issue
	run := &models.Run{
		ID:       uuid.New().String(),
		AgentID:  agent.ID,
		IssueKey: ptr("SO-200"),
		Status:   "completed",
	}
	d.CreateRun(run)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	req.SetPathValue("id", run.ID)
	w := httptest.NewRecorder()

	ui.RunDetail(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	body := w.Body.String()

	// Verify Agent link
	if !strings.Contains(body, "/agents/test-agent") {
		t.Error("body missing agent link")
	}

	// Verify Issue link
	if !strings.Contains(body, "/issues/SO-200") {
		t.Error("body missing issue link /issues/SO-200")
	}

	// Verify Parent Issue link is NOT present
	// We expect only one /issues/ link in this case (the one for SO-200)
	// Actually, there's also a link in the H1 tag, so we should be careful.
	// But /issues/SO-200 should be there.
	// Let's count how many times SO-200 appears or something.

	// Better: check that no other issue keys are present.
	if strings.Contains(body, "SO-100") || strings.Contains(body, "SO-101") {
		t.Error("body contains unrelated issue keys")
	}
}

func TestRunDetail_Breadcrumb_NoIssue(t *testing.T) {
	d := testDB(t)
	ui := testUI(t, d)

	// 1. Create Agent
	agent := &models.Agent{
		ID:   uuid.New().String(),
		Name: "Test Agent",
		Slug: "test-agent",
	}
	d.CreateAgent(agent)

	// 2. Create Run with NO issue key
	run := &models.Run{
		ID:      uuid.New().String(),
		AgentID: agent.ID,
		Status:  "completed",
	}
	d.CreateRun(run)

	req := httptest.NewRequest("GET", "/runs/"+run.ID, nil)
	req.SetPathValue("id", run.ID)
	w := httptest.NewRecorder()

	ui.RunDetail(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	body := w.Body.String()

	// Verify Agent link
	if !strings.Contains(body, "/agents/test-agent") {
		t.Error("body missing agent link")
	}

	// Verify NO Issue link is present in the main content area (breadcrumbs or header)
	// Sidebar has a link to "/issues", so we look for "/issues/" followed by something
	if strings.Contains(body, "text-ink3/50 hover:text-ink2 transition-colors\">SO-") {
		t.Error("body should NOT contain issue links in breadcrumbs")
	}

	// Verify Run text
	if !strings.Contains(body, "Run") {
		t.Error("body missing 'Run' text")
	}
}

func TestRunDetail_CodexOutput(t *testing.T) {
	d := testDB(t)
	ui := testUI(t, d)
	agent := &models.Agent{Name: "Codex", Slug: "codex", Runner: "codex"}
	if err := d.CreateAgent(agent); err != nil {
		t.Fatal(err)
	}

	const stdout = `CLI warning
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"go test ./... && go vet ./..."}}
{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"go test ./... && go vet ./...","aggregated_output":"verbose output","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"Checked <main>."}}
{"type":"item.completed","item":{"id":"item_3","type":"file_change","changes":[{"path":"src/<file>.go","kind":"add"},{"path":"README.md","kind":"update"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"item_4","type":"command_execution","command":"go test -run failing","exit_code":7,"status":"failed"}}
{"type":"turn.failed","error":{"message":"model <failed>"}}
{"type":"error","message":"stream interrupted & retry"}`
	run := &models.Run{AgentID: agent.ID, Status: models.RunStatusCompleted, Stdout: stdout}
	if err := d.CreateRun(run); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/runs/"+run.ID, nil)
	req.SetPathValue("id", run.ID)
	w := httptest.NewRecorder()
	ui.RunDetail(w, req)

	body := w.Body.String()
	for _, want := range []string{"CLI warning", "go test ./... &amp;&amp; go vet ./...", "Checked &lt;main&gt;.", "src/&lt;file&gt;.go", "README.md", "Exit code: 7", "model &lt;failed&gt;", "stream interrupted &amp; retry"} {
		if n := strings.Count(body, want); n != 1 {
			t.Errorf("found %q %d times in run output, want once", want, n)
		}
	}
	if strings.Contains(body, "Exit code: 0") {
		t.Error("successful command should not display an error")
	}
	if strings.Contains(body, "verbose output") {
		t.Error("unexpected command output in formatted view")
	}
}
