package scheduler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func TestCodexSessionOptions(t *testing.T) {
	tests := []struct{ name, runner, stored, model, effort, request, wantModel, wantEffort string }{
		{"agent defaults", "codex", "gpt-6.1-terra", "", "", "", "gpt-6.1-terra", "medium"},
		{"both overrides", "codex", "gpt-6.1-terra", "gpt-6-luna", "low", "", "gpt-6-luna", "low"},
		{"only effort", "codex", "default", "", "low", "", "", "low"},
		{"CLI defaults", "codex", "gpt-6.1-terra", "default", "", "", "", ""},
		{"issue takes priority", "codex", "gpt-6.1-sol", "gpt-6-luna", "low", "use model terra", "gpt-6.1-terra", "low"},
		{"other runner", "claude_code", "sonnet", "gpt-6-luna", "low", "", "sonnet", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testRepo(t)
			d := testDB(t)
			s := New(d, 9001)
			t.Cleanup(s.Stop)
			s.SetCodexOptions(tt.model, tt.effort)
			bin := t.TempDir()
			for _, name := range []string{"codex", "claude"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			agent := &models.Agent{Name: "Worker", Slug: "worker", ArchetypeSlug: "worker", Runner: tt.runner, Model: tt.stored, WorkingDir: repo, TimeoutSec: 10, Active: true}
			if err := d.CreateAgent(agent); err != nil {
				t.Fatal(err)
			}
			issue := &models.Issue{Key: "SO-61", Title: "Work " + tt.request, Status: models.StatusTodo, AssigneeAgentID: &agent.ID}
			if err := d.CreateIssue(issue); err != nil {
				t.Fatal(err)
			}
			s.WakeAgent(agent, issue)
			s.wg.Wait()
			runs, err := d.ListRunsForIssue(issue.Key)
			if err != nil || len(runs) != 1 {
				t.Fatalf("runs: %v (%v)", len(runs), err)
			}
			args := strings.Split(runs[0].Stdout, "\n")
			var model, effort string
			for i, arg := range args {
				if arg == "--model" && i+1 < len(args) {
					model = args[i+1]
				}
				if v, ok := strings.CutPrefix(arg, "model_reasoning_effort="); ok {
					effort = strings.Trim(v, `"`)
				}
			}
			if model != tt.wantModel || effort != tt.wantEffort {
				t.Errorf("model/effort = %q/%q; want %q/%q", model, effort, tt.wantModel, tt.wantEffort)
			}
			stored, err := d.GetAgentBySlug("worker")
			if err != nil || stored.Model != tt.stored {
				t.Fatalf("changed saved model: %+v (%v)", stored, err)
			}
		})
	}
}
