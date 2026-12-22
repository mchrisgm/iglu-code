package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// SignatureHeader carries when a message was signed and its signature:
// t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>">. The time is signed
// too, so that a copy of the message cannot be sent again later.
const SignatureHeader = "Iglu-Signature"

const (
	// webhookTries, a doubling wait of at most an hour apart, last a day.
	webhookTries = 29
	webhookWait  = 10 * time.Second
)

// message is what the webhook sends (spec §17.4). It leaves the person's name
// out: the receiver may be a chat channel, and Iglu shows it to who may see it.
type message struct {
	Type     string    `json:"type"`
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	RuleID   string    `json:"rule_id"`
	RuleName string    `json:"rule_name"`
	Severity string    `json:"severity"`
	Summary  string    `json:"summary"`
	Value    float64   `json:"value"`
	Limit    float64   `json:"threshold"`
	Unit     string    `json:"unit"`
	UserID   string    `json:"user_id,omitempty"`
	IglooID  string    `json:"igloo_id,omitempty"`
	Igloo    string    `json:"igloo_name,omitempty"`
	GroupID  string    `json:"group_id,omitempty"`
	Thing    string    `json:"thing,omitempty"`
	URL      string    `json:"url"`
	// Text is one line for receivers that show a message as it is.
	Text string `json:"text"`
}

// webhook is where alerts of a severity are sent, or empty.
func (s *Service) webhook(severity string) (string, error) {
	var url, from string
	if err := errors.Join(s.settings.Decode("alerts.webhook_url", &url), s.settings.Decode("alerts.webhook_from", &from)); err != nil {
		return "", err
	}
	if slices.Index(Severities, severity) < slices.Index(Severities, from) {
		return "", nil
	}
	return url, nil
}

// send posts the alerts that are due to the webhook, and again later those
// it did not take.
func (s *Service) send(ctx context.Context) error {
	url, err := s.webhook("critical")
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	if url == "" {
		if err := q.DropAlertWebhooks(ctx); err != nil {
			return fmt.Errorf("alerts: webhook: %w", err)
		}
		return nil
	}
	if s.WebhookSecret == "" {
		return errors.New("alerts: the alert webhook is set but IGLU_ALERT_WEBHOOK_SECRET, which signs what it gets, is not: nothing is sent")
	}
	rows, err := q.ClaimAlertWebhooks(ctx, store.ClaimAlertWebhooksParams{Now: at(s.Now().UTC()), MaxTries: webhookTries})
	if err != nil {
		return fmt.Errorf("alerts: webhook: %w", err)
	}
	for _, a := range rows {
		if err := s.post(ctx, url, a); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.WarnContext(ctx, "the alert webhook did not take an alert", "event", "alerts.webhook_failed", "alert", a.ID.String(), "try", a.WebhookTries, "last_try", !a.WebhookDueAt.Valid, "error", err.Error())
			continue
		}
		if err := q.AlertWebhookSent(ctx, a.ID); err != nil {
			return fmt.Errorf("alerts: webhook: %w", err)
		}
	}
	return nil
}

func (s *Service) post(ctx context.Context, url string, a store.Alert) error {
	var e Evidence
	var on Subject
	if err := errors.Join(json.Unmarshal(a.EvidenceJson, &e), json.Unmarshal(a.SubjectJson, &on)); err != nil {
		return err
	}
	m := message{Type: "alert.raised", ID: a.ID.String(), At: a.FirstAt.Time.UTC(), RuleID: a.RuleID, RuleName: a.RuleName, Severity: a.Severity, Summary: e.Summary,
		Value: e.Value, Limit: e.Threshold, Unit: e.Unit, Igloo: on.IglooName, GroupID: on.Group, Thing: on.Thing, URL: s.BaseURL + "/admin/alerts/" + a.ID.String()}
	if a.UserID.Valid {
		m.UserID = a.UserID.String()
	}
	if a.IglooID.Valid {
		m.IglooID = a.IglooID.String()
	}
	m.Text = severityWords[a.Severity] + ": " + a.RuleName + ". " + about("", on.IglooName) + " " + e.Summary + " " + m.URL
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, webhookWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return errors.New("its address is not valid") // the error would name it
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Iglu")
	req.Header.Set(SignatureHeader, sign(s.WebhookSecret, s.Now().Unix(), body))
	res, err := s.Client.Do(req)
	if err != nil {
		if hidden := errors.Unwrap(err); hidden != nil { // a url.Error names the address, which can hold a token
			err = hidden
		}
		return err
	}
	defer res.Body.Close() //nolint:errcheck // nothing was written
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("it answered %d", res.StatusCode)
	}
	return nil
}

func sign(secret string, at int64, body []byte) string {
	t := strconv.FormatInt(at, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "."))
	mac.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}
