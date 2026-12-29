package handlers

import (
	"database/sql"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateAgentUI_ReviewerAndBudget(t *testing.T) {
	ui, _ := newTestUI(t)
	qa := addAgent(t, ui, "qa", "qa")
	tests := []struct {
		name, form string
		code       int
		reviewer   string
		hasBudget  bool
		tokens     int64
		cost       float64
	}{
		{"fields absent", "", 303, "", false, 0, 0},
		{"fields blank", "&review_agent_id=&daily_token_limit=&daily_cost_limit=", 303, "", false, 0, 0},
		{"reviewer and limits", "&review_agent_id=" + qa.ID + "&daily_token_limit=5000&daily_cost_limit=1.5", 303, qa.ID, true, 5000, 1.5},
		{"tokens only", "&daily_token_limit=5000&daily_cost_limit=", 303, "", true, 5000, 0},
		{"cost only", "&daily_token_limit=&daily_cost_limit=2", 303, "", true, 0, 2},
		{"unknown reviewer", "&review_agent_id=nope", 400, "", false, 0, 0},
		{"negative tokens", "&daily_token_limit=-1", 400, "", false, 0, 0},
		{"negative cost", "&daily_cost_limit=-1", 400, "", false, 0, 0},
		{"tokens not a number", "&daily_token_limit=many", 400, "", false, 0, 0},
		{"cost NaN", "&daily_cost_limit=NaN", 400, "", false, 0, 0},
		{"cost Inf", "&daily_cost_limit=Inf", 400, "", false, 0, 0},
		{"cost Infinity", "&daily_cost_limit=Infinity", 400, "", false, 0, 0},
		{"cost signed Inf", "&daily_cost_limit=%2BInf", 400, "", false, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			slug := strings.ReplaceAll(strings.ToLower(tt.name), " ", "-")
			req := httptest.NewRequest("POST", "/agents", strings.NewReader("name="+slug+tt.form))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			ui.createAgentUI(w, req)
			if w.Code != tt.code {
				t.Fatalf("code %d, want %d: %s", w.Code, tt.code, w.Body)
			}
			agent, err := ui.db.GetAgentBySlug(slug)
			if tt.code != 303 {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("rejected form created an agent (err %v)", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := ptrStrOrEmpty(agent.ReviewAgentID); got != tt.reviewer {
				t.Errorf("reviewer %q, want %q", got, tt.reviewer)
			}
			budget, err := ui.db.GetBudgetPolicy(agent.ID)
			if !tt.hasBudget {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Errorf("budget %+v (err %v), want none", budget, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if budget.DailyTokenLimit != tt.tokens || budget.DailyCostLimit != tt.cost {
				t.Errorf("budget %d/%v, want %d/%v", budget.DailyTokenLimit, budget.DailyCostLimit, tt.tokens, tt.cost)
			}
		})
	}
}
