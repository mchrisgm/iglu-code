package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/source"
)

// The providers may tell Iglu that a pull request changed (spec §11.2), so it
// need not wait for its next look. A webhook only says which one: Iglu looks
// it up itself, so nothing else that it says is believed.

const (
	// webhookUser is who Azure DevOps signs in as.
	webhookUser = "iglu"
	// lookupTime bounds what one webhook sets off.
	lookupTime = 2 * time.Minute
)

var (
	noWebhook       = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is nothing at this address."}}
	unsignedWebhook = refused{status: http.StatusUnauthorized, body: Error{Error: "bad_signature", Message: "The webhook's secret is not the one Iglu has."}}
	unreadWebhook   = refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send the event as JSON."}}
	tooBigWebhook   = refused{status: http.StatusRequestEntityTooLarge, body: Error{Error: "too_large", Message: "The event is larger than Iglu reads."}}
	noWebhookSecret = refused{status: http.StatusServiceUnavailable, body: Error{Error: "secret_unavailable", Message: "Iglu cannot read the webhook's secret just now."}}
)

func (r refused) VisitGitHubWebhookResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitAzureDevOpsWebhookResponse(w http.ResponseWriter) error { return r.write(w) }

// webhookBody checks that a webhook of provider comes from it and reads it.
func (s *Server) webhookBody(ctx context.Context, provider string, body io.Reader, proves func(secret string, raw []byte) bool) ([]byte, *refused, error) {
	if s.webhookSecret == nil || s.igloos == nil {
		return nil, &noWebhook, nil
	}
	secret, err := s.webhookSecret(ctx, provider)
	if err != nil {
		slog.WarnContext(ctx, "a webhook's secret could not be read", "event", "source.webhook_secret_failed", "provider", provider, "error", err.Error())
		return nil, &noWebhookSecret, nil
	}
	if secret == "" {
		return nil, &noWebhook, nil
	}
	raw, err := io.ReadAll(body)
	if errors.As(err, new(*http.MaxBytesError)) {
		return nil, &tooBigWebhook, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !proves(secret, raw) {
		return nil, &unsignedWebhook, nil
	}
	return raw, nil, nil
}

// signedWith says whether signature is "sha256=" and the HMAC of raw.
func signedWith(secret, signature string, raw []byte) bool {
	sum, ok := strings.CutPrefix(signature, "sha256=")
	got, err := hex.DecodeString(sum)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(raw)
	return ok && err == nil && hmac.Equal(got, mac.Sum(nil))
}

// GitHubWebhook takes a GitHub webhook's events.
// https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries
func (s *Server) GitHubWebhook(ctx context.Context, request GitHubWebhookRequestObject) (GitHubWebhookResponseObject, error) {
	raw, no, err := s.webhookBody(ctx, source.GitHub, request.Body, func(secret string, raw []byte) bool {
		return signedWith(secret, deref(request.Params.XHubSignature256), raw)
	})
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	if deref(request.Params.XGitHubEvent) != "pull_request" {
		return GitHubWebhook202Response{}, nil
	}
	var event struct {
		Number     int `json:"number"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if json.Unmarshal(raw, &event) != nil || event.Repository.FullName == "" {
		return unreadWebhook, nil
	}
	s.pullChanged(ctx, source.GitHub, event.Repository.FullName, event.Number)
	return GitHubWebhook202Response{}, nil
}

// AzureDevOpsWebhook takes an Azure DevOps service hook's events.
// https://learn.microsoft.com/en-us/azure/devops/service-hooks/events
func (s *Server) AzureDevOpsWebhook(ctx context.Context, request AzureDevOpsWebhookRequestObject) (AzureDevOpsWebhookResponseObject, error) {
	raw, no, err := s.webhookBody(ctx, source.AzureDevOps, request.Body, func(secret string, _ []byte) bool {
		user, password, _ := ctx.Value(exchangeKey{}).(exchange).r.BasicAuth()
		got, want := sha256.Sum256([]byte(user+":"+password)), sha256.Sum256([]byte(webhookUser+":"+secret))
		return hmac.Equal(got[:], want[:])
	})
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	var event struct {
		Type     string `json:"eventType"`
		Resource struct {
			Number     int `json:"pullRequestId"`
			Repository struct {
				Name    string `json:"name"`
				Project struct {
					Name string `json:"name"`
				} `json:"project"`
			} `json:"repository"`
		} `json:"resource"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return unreadWebhook, nil
	}
	if !strings.HasPrefix(event.Type, "git.pullrequest.") {
		return AzureDevOpsWebhook202Response{}, nil
	}
	repo := event.Resource.Repository
	if repo.Name == "" || repo.Project.Name == "" {
		return unreadWebhook, nil
	}
	// The organisation is only in addresses of several forms, so it is left
	// out: one of the same name elsewhere is then looked up for nothing.
	s.pullChanged(ctx, source.AzureDevOps, "/"+repo.Project.Name+"/"+repo.Name, event.Resource.Number)
	return AzureDevOpsWebhook202Response{}, nil
}

// pullChanged looks after a pull request's igloos in the background: a
// provider waits only a few seconds for its answer.
func (s *Server) pullChanged(ctx context.Context, provider, repo string, number int) {
	if number < 1 || number > math.MaxInt32 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookupTime)
	go func() {
		defer cancel()
		select {
		case s.lookups <- struct{}{}:
			defer func() { <-s.lookups }()
		case <-ctx.Done():
			return // the next look at every pull request finds it
		}
		if err := s.igloos.PRChanged(ctx, provider, repo, number); err != nil {
			slog.WarnContext(ctx, "a changed pull request could not be looked after", "event", "source.webhook_failed", "provider", provider, "error", err.Error())
		}
	}()
}
