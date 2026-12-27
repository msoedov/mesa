package handlers

import (
	"encoding/json"
	"log/slog"

	"github.com/msoedov/mesa/internal/db"
	"github.com/msoedov/mesa/internal/models"
)

// Only a newly ready child should advance the parent. Repeated saves and
// approving an already reviewed child must respect a manually reopened parent.
func reviewParentIfReady(database *db.DB, hub *SSEHub, child *models.Issue, previousStatus string) {
	if child.ParentIssueKey == nil || (child.Status != models.StatusInReview && child.Status != models.StatusDone) {
		return
	}
	if previousStatus == models.StatusInReview || previousStatus == models.StatusDone {
		return
	}

	key := *child.ParentIssueKey
	moved, err := database.MoveParentToReviewIfReady(key, child.Key)
	if err != nil {
		slog.Error("checking parent for review", "parent", key, "child", child.Key, "error", err)
		return
	}
	if moved {
		data, _ := json.Marshal(map[string]string{"key": key, "status": models.StatusInReview})
		hub.Broadcast("issue_updated", string(data))
	}
}
