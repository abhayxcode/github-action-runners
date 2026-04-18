package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/blaze-ci/blaze/internal/orchestrator"
	"github.com/blaze-ci/blaze/internal/storage"
)

type Handler struct {
	secret []byte
	store  *storage.Store
	orch   *orchestrator.Orchestrator
}

func NewHandler(secret string, store *storage.Store, orch *orchestrator.Orchestrator) *Handler {
	return &Handler{secret: []byte(secret), store: store, orch: orch}
}

type WorkflowJobEvent struct {
	Action      string `json:"action"`
	WorkflowJob struct {
		ID         int64    `json:"id"`
		RunID      int64    `json:"run_id"`
		Name       string   `json:"name"`
		Status     string   `json:"status"`
		Conclusion string   `json:"conclusion"`
		Labels     []string `json:"labels"`
		RunnerID   int64    `json:"runner_id"`
		RunnerName string   `json:"runner_name"`
	} `json:"workflow_job"`
	Repository struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	} `json:"repository"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}

	sig := r.Header.Get("X-Hub-Signature-256")
	if !verifySignature(h.secret, body, sig) {
		slog.Warn("invalid webhook signature", "delivery_id", r.Header.Get("X-GitHub-Delivery"))
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	event := r.Header.Get("X-GitHub-Event")
	deliveryID := r.Header.Get("X-GitHub-Delivery")

	slog.Info("webhook received",
		"event", event,
		"delivery_id", deliveryID,
		"bytes", len(body),
	)

	if event != "workflow_job" {
		w.WriteHeader(http.StatusOK)
		return
	}

	var wj WorkflowJobEvent
	if err := json.Unmarshal(body, &wj); err != nil {
		http.Error(w, "parse json", http.StatusBadRequest)
		return
	}

	slog.Info("workflow_job",
		"action", wj.Action,
		"job_id", wj.WorkflowJob.ID,
		"run_id", wj.WorkflowJob.RunID,
		"status", wj.WorkflowJob.Status,
		"conclusion", wj.WorkflowJob.Conclusion,
		"labels", wj.WorkflowJob.Labels,
		"repo", wj.Repository.FullName,
	)

	if err := h.store.RecordJobEvent(r.Context(), storage.JobEvent{
		DeliveryID:     deliveryID,
		Action:         wj.Action,
		JobID:          wj.WorkflowJob.ID,
		RunID:          wj.WorkflowJob.RunID,
		Name:           wj.WorkflowJob.Name,
		Status:         wj.WorkflowJob.Status,
		Conclusion:     wj.WorkflowJob.Conclusion,
		Labels:         wj.WorkflowJob.Labels,
		RunnerName:     wj.WorkflowJob.RunnerName,
		RepoFullName:   wj.Repository.FullName,
		InstallationID: wj.Installation.ID,
		RawPayload:     body,
	}); err != nil {
		slog.Error("record job event", "err", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}

	h.orch.Submit(orchestrator.Event{
		Action:         wj.Action,
		JobID:          wj.WorkflowJob.ID,
		RunID:          wj.WorkflowJob.RunID,
		Labels:         wj.WorkflowJob.Labels,
		RunnerName:     wj.WorkflowJob.RunnerName,
		Conclusion:     wj.WorkflowJob.Conclusion,
		Repo:           wj.Repository.FullName,
		InstallationID: wj.Installation.ID,
	})

	w.WriteHeader(http.StatusOK)
}

func verifySignature(secret, body []byte, sig string) bool {
	const prefix = "sha256="
	if len(sig) < len(prefix) || sig[:len(prefix)] != prefix {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(sig[len(prefix):]))
}
