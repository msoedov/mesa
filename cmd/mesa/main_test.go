package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/archetypes"
	"github.com/msoedov/mesa/internal/db"
	"github.com/msoedov/mesa/internal/models"
)

func TestApplyStartupTemplateUsesDefaultAgentTimeout(t *testing.T) {
	database, err := db.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name()))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	applyStartupTemplate(database, "startup", "claude", "")

	agents, err := database.ListAgents()
	if err != nil {
		t.Fatalf("list agents: %v", err)
	}
	if len(agents) == 0 {
		t.Fatal("expected seeded agents")
	}
	for _, agent := range agents {
		if agent.TimeoutSec != models.DefaultAgentTimeoutSec {
			t.Fatalf("agent %s timeout = %d, want %d", agent.Slug, agent.TimeoutSec, models.DefaultAgentTimeoutSec)
		}
	}
}

func TestSMMAndMediaTemplatesSeed(t *testing.T) {
	cases := []struct {
		template      string
		requiredSlugs map[string]string // agent slug -> archetype slug
	}{
		{
			template: "smm",
			requiredSlugs: map[string]string{
				"social-lead":       "social-media",
				"community-manager": "social-media",
				"copywriter":        "marketing",
			},
		},
		{
			template: "media",
			requiredSlugs: map[string]string{
				"pr-lead":               "pr",
				"communications-writer": "pr",
				"media-relations":       "pr",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.template, func(t *testing.T) {
			database, err := db.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name()))
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			t.Cleanup(func() { database.Close() })

			applyStartupTemplate(database, tc.template, "claude", "")

			agents, err := database.ListAgents()
			if err != nil {
				t.Fatalf("list agents: %v", err)
			}
			bySlug := map[string]*models.Agent{}
			for i := range agents {
				bySlug[agents[i].Slug] = &agents[i]
			}

			for slug, archetype := range tc.requiredSlugs {
				a, ok := bySlug[slug]
				if !ok {
					t.Fatalf("template %q missing agent %q", tc.template, slug)
				}
				if a.ArchetypeSlug != archetype {
					t.Fatalf("agent %q archetype = %q, want %q", slug, a.ArchetypeSlug, archetype)
				}
				if !archetypes.Exists(archetype) {
					t.Fatalf("archetype %q not embedded", archetype)
				}
			}
		})
	}
}

func TestTemplateReviewers(t *testing.T) {
	for _, tt := range []struct{ template, engineer string }{
		{"startup", "founding-engineer"},
		{"dev-team", "backend-engineer"},
		{"agency", "fullstack-engineer"},
		{"enterprise", "frontend-engineer"},
	} {
		t.Run(tt.template, func(t *testing.T) {
			database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { database.Close() })
			applyStartupTemplate(database, tt.template, "opencode", "")
			agent, err := database.GetAgentBySlug(tt.engineer)
			if err != nil {
				t.Fatal(err)
			}
			reviewer, err := database.GetReviewer(agent.ID)
			if err != nil || reviewer.Slug != "qa-engineer" {
				t.Errorf("reviewer = %+v, %v", reviewer, err)
			}
			if agent.Model != "" {
				t.Errorf("opencode model = %q, want OpenCode default", agent.Model)
			}
		})
	}
}

func TestProjectDatabaseCommands(t *testing.T) {
	// Run the real CLI in a subprocess: both commands use os.Exit.
	if os.Getenv("MESA_TEST_PROJECT_COMMAND") == "1" {
		os.Args = append([]string{"mesa"}, os.Args[3:]...)
		main()
		return
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"worktrees"}, "No worktrees found."},
		{[]string{"worktrees", "prune"}, "No worktrees found."},
		{[]string{"wiki-search", "example"}, "No results found."},
	} {
		t.Run(strings.Join(tc.args, "-"), func(t *testing.T) {
			dir := t.TempDir()
			run := func() (string, error) {
				cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestProjectDatabaseCommands$", "--"}, tc.args...)...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "MESA_TEST_PROJECT_COMMAND=1", "DB=so.db", "HOME="+dir, "USERPROFILE="+dir)
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			out, err := run()
			if err == nil || !strings.Contains(out, "so.db") {
				t.Fatalf("without a database: got %q (%v), want error naming so.db", out, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("expected the empty directory to be untouched, got %v (%v)", entries, err)
			}

			// Opening the server database still initializes a new project.
			database, err := db.Open(filepath.Join(dir, "so.db"))
			if err != nil {
				t.Fatal(err)
			}
			if err := database.Close(); err != nil {
				t.Fatal(err)
			}
			if out, err := run(); err != nil || !strings.Contains(out, tc.want) {
				t.Fatalf("with an existing database: got %q (%v), want %q", out, err, tc.want)
			}
		})
	}
}

func TestCodexStartupFlags(t *testing.T) {
	if os.Getenv("MESA_TEST_CODEX_FLAGS") == "1" {
		os.Args = append([]string{"mesa"}, os.Args[3:]...)
		main()
		return
	}
	for _, tc := range []struct {
		name    string
		args    []string
		good    bool
		message string
	}{
		{"both", []string{"--codex-model", "gpt-6-luna", "--codex-effort", "low"}, true, "--codex-effort"},
		{"empty model", []string{"--codex-model", ""}, false, "--codex-model"},
		{"missing effort", []string{"--codex-effort"}, false, "--codex-effort"},
		{"multiple words", []string{"--codex-effort", "two words"}, false, "--codex-effort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// --help exits without starting a server even if a future parser ignores the flags.
			args := append([]string{"-test.run=^TestCodexStartupFlags$", "--"}, tc.args...)
			cmd := exec.CommandContext(t.Context(), os.Args[0], append(args, "--help")...)
			dir := t.TempDir()
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "MESA_TEST_CODEX_FLAGS=1", "DB="+filepath.Join(dir, "test.db"))
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.good || !strings.Contains(string(out), tc.message) {
				t.Errorf("got %v: %s", err, out)
			}
		})
	}
}
