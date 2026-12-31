package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/msoedov/mesa/internal/models"
)

func TestModelDropdownsUseRunnerCatalog(t *testing.T) {
	ui, _ := newTestUI(t)
	agent := addAgent(t, ui, "eng", "backend")
	agent.Runner, agent.Model = models.RunnerCodex, "gpt-6-luna"
	if err := ui.db.UpdateAgent(agent); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		slug    string
	}{
		{"create", ui.ListAgents, ""},
		{"edit", ui.AgentDetail, agent.Slug},
		{"audit", ui.PoliciesPage, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := getPage(tc.handler, tc.slug)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d", w.Code)
			}
			body := w.Body.String()
			_, catalog, found := strings.Cut(body, "const runnerModels = ")
			if !found {
				t.Fatal("missing runner model catalog")
			}
			catalog, _, _ = strings.Cut(catalog, ";")
			var got map[string][]string
			if err := json.Unmarshal([]byte(catalog), &got); err != nil {
				t.Fatalf("invalid runner model catalog: %v", err)
			}
			if !reflect.DeepEqual(got, models.RunnerModels) {
				t.Fatalf("runner model catalog = %v; want %v", got, models.RunnerModels)
			}
			if tc.name == "edit" && !strings.Contains(body, `data-current="gpt-6-luna" data-runner="codex"`) {
				t.Error("edit form no longer identifies its saved model")
			}
		})
	}
}
