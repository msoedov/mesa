package scheduler

import (
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func TestRequestedModel(t *testing.T) {
	d := testDB(t)
	s := New(d, 9001)
	parent := "SO-1"
	for _, issue := range []*models.Issue{
		{Key: "SO-1", Title: "parent", Description: "Fix it, use model luna.", Status: "todo"},
		{Key: "SO-2", Title: "child", Status: "todo", ParentIssueKey: &parent},
		{Key: "SO-3", Title: "Use model gpt-6.1-terra", Status: "todo", ParentIssueKey: &parent},
		{Key: "SO-4", Title: "use model nonsense", Status: "todo"},
	} {
		if err := d.CreateIssue(issue); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct{ key, runner, want string }{
		{"SO-1", "codex", "gpt-6-luna"},
		{"SO-2", "codex", "gpt-6-luna"},
		{"SO-3", "codex", "gpt-6.1-terra"},
		{"SO-1", "claude_code", ""},
		{"SO-4", "codex", ""},
		{"", "codex", ""},
	} {
		if got := s.requestedModel(tt.key, tt.runner); got != tt.want {
			t.Errorf("requestedModel(%q, %q) = %q, want %q", tt.key, tt.runner, got, tt.want)
		}
	}
}
