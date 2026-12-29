package handlers

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func TestAgentUI_Budget(t *testing.T) {
	ui, _ := newTestUI(t)
	agent := &models.Agent{Name: "B", Slug: "b", ArchetypeSlug: "other", Runner: "codex", Model: "gpt-6-luna",
		WorkingDir: ".", MaxTurns: 1, TimeoutSec: 1, Active: true}
	if err := ui.db.CreateAgent(agent); err != nil {
		t.Fatal(err)
	}
	// Cases run in order: rejected or absent limits must leave the stored budget alone.
	tests := []struct {
		name, form string
		code       int
		tokens     int64
		cost       float64
	}{
		{"set", "daily_token_limit=5000&daily_cost_limit=1.5", 303, 5000, 1.5},
		{"update", "daily_token_limit=7000&daily_cost_limit=2", 303, 7000, 2},
		{"absent", "name=B", 303, 7000, 2},
		{"negative", "daily_token_limit=-1&daily_cost_limit=0", 400, 7000, 2},
		{"not a number", "daily_token_limit=1&daily_cost_limit=NaN", 400, 7000, 2},
		{"infinite cost", "daily_token_limit=1&daily_cost_limit=Inf", 400, 7000, 2},
		{"infinite cost spelled out", "daily_token_limit=1&daily_cost_limit=Infinity", 400, 7000, 2},
		{"unlimited", "daily_token_limit=0&daily_cost_limit=0", 303, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/agents/b", strings.NewReader(tt.form))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetPathValue("slug", "b")
			w := httptest.NewRecorder()
			ui.AgentDetail(w, req)
			b, err := ui.db.GetBudgetPolicy(agent.ID)
			if err != nil {
				t.Fatal(err)
			}
			if w.Code != tt.code || b.DailyTokenLimit != tt.tokens || b.DailyCostLimit != tt.cost {
				t.Errorf("code %d, budget %d/%v; want %d, %d/%v", w.Code, b.DailyTokenLimit, b.DailyCostLimit, tt.code, tt.tokens, tt.cost)
			}
		})
	}
}

func TestParseDailyLimitsRejectsNonFiniteCost(t *testing.T) {
	for _, cost := range []string{"Inf", "+Inf", "Infinity", "+Infinity", "inf", "nan", "NaN", "1e309"} {
		if _, _, err := parseDailyLimits("0", cost); err == nil {
			t.Errorf("parseDailyLimits(0, %q) accepted a non-finite cost", cost)
		}
	}
	if tokens, cost, err := parseDailyLimits("5000", "1.5"); err != nil || tokens != 5000 || cost != 1.5 {
		t.Errorf("parseDailyLimits(5000, 1.5) = %d, %v, %v; want 5000, 1.5, nil", tokens, cost, err)
	}
}
