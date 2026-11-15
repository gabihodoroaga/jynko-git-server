package governance

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

// WebhookEvent represents the structured JSON payload sent to subscribed webhook endpoints.
type WebhookEvent struct {
	Event     string    `json:"event"` // e.g. "push", "pull_request.opened", "pull_request.merged"
	RepoID    string    `json:"repoId"`
	Actor     string    `json:"actor"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload"`
}

// DispatchWebhooks sends `event` to all active webhooks on `repoID` subscribed to `eventName`
// and records the delivery status code and timestamp in `MetadataStore`.
func (e *Engine) DispatchWebhooks(ctx context.Context, repoID, eventName, actorEmail string, payload any) error {
	hooks, err := e.meta.ListWebhooks(ctx, repoID)
	if err != nil {
		return err
	}

	envelope := WebhookEvent{
		Event:     eventName,
		RepoID:    repoID,
		Actor:     actorEmail,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
	bodyBytes, err := json.Marshal(envelope)
	if err != nil {
		return err
	}

	for _, wh := range hooks {
		if wh == nil || !wh.Active || !webhookSubscribesTo(wh.Events, eventName) {
			continue
		}
		statusCode := e.deliverSingleWebhook(ctx, wh, eventName, bodyBytes)
		_ = e.meta.UpdateWebhookDelivery(ctx, repoID, wh.ID, statusCode, time.Now().UTC())
	}
	return nil
}

// DispatchWebhooksAsync triggers webhook delivery asynchronously in a background goroutine.
func (e *Engine) DispatchWebhooksAsync(repoID, eventName, actorEmail string, payload any) {
	go func() {
		defer func() { _ = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = e.DispatchWebhooks(ctx, repoID, eventName, actorEmail, payload)
	}()
}

func (e *Engine) deliverSingleWebhook(ctx context.Context, wh *store.Webhook, eventName string, bodyBytes []byte) int {
	validatedURL, err := ValidateOutboundHookURL(wh.TargetURL)
	if err != nil {
		return 0
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, validatedURL.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitServer-Event", eventName)
	if wh.Secret != "" {
		req.Header.Set("X-GitServer-Signature-256", ComputeHMACSignature(wh.Secret, bodyBytes))
	}

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return 0
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxHookResponseBytes))
		_ = resp.Body.Close()
	}()
	return resp.StatusCode
}

func webhookSubscribesTo(subscribed []string, eventName string) bool {
	if len(subscribed) == 0 {
		return true
	}
	for _, s := range subscribed {
		s = strings.TrimSpace(s)
		if s == "*" || s == eventName {
			return true
		}
		if strings.HasSuffix(s, ".*") {
			prefix := strings.TrimSuffix(s, "*")
			if strings.HasPrefix(eventName, prefix) {
				return true
			}
		}
	}
	return false
}
