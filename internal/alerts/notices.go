package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// severityWords begin a notice's title.
var severityWords = map[string]string{"low": "Low alert", "medium": "Medium alert", "high": "High alert", "critical": "Critical alert"}

// tell sends each new alert to the people it is for, once (spec §17.4).
func (s *Service) tell(ctx context.Context) error {
	q := store.New(s.pool)
	rows, err := q.AlertsToTell(ctx)
	if err != nil {
		return fmt.Errorf("alerts: to tell: %w", err)
	}
	var problems []error
	for _, a := range rows {
		err := s.tellOne(ctx, q, a)
		if err == nil {
			err = q.MarkAlertTold(ctx, store.MarkAlertToldParams{ID: a.ID, At: at(s.Now().UTC())})
		}
		// Once for each alert, whichever server raised it. The log names nobody:
		// whom it is about may read it (D-638).
		if err == nil {
			metrics.Alerts.WithLabelValues(a.RuleID, a.Severity).Inc()
			slog.WarnContext(ctx, "an anomaly rule raised an alert", "event", "alerts.raised", "alert", a.ID.String(), "rule", a.RuleID, "severity", a.Severity)
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("alerts: tell of %s: %w", a.ID, err))
		}
	}
	return errors.Join(problems...)
}

func (s *Service) tellOne(ctx context.Context, q *store.Queries, a store.Alert) error {
	var e Evidence
	var on Subject
	if err := errors.Join(json.Unmarshal(a.EvidenceJson, &e), json.Unmarshal(a.SubjectJson, &on)); err != nil {
		return err
	}
	sig, _ := signalByID(e.Signal)
	person := ""
	if a.UserID.Valid {
		person = a.UserID.String()
	}
	to, err := s.audience(ctx, sig.To, a.Severity, person)
	if err != nil {
		return err
	}
	// Nobody hears of an alert about themselves.
	to = slices.DeleteFunc(to, func(u string) bool { return u == person })
	if len(to) == 0 {
		if sig.To != toOwners {
			slog.WarnContext(ctx, "nobody holds a role that hears of this alert", "event", "alerts.nobody_told", "alert", a.ID.String(), "rule", a.RuleID)
		}
		return nil
	}
	n := notify.Notice{Kind: notify.AlertRaised, Severity: "warning", Link: "/admin/alerts/" + a.ID.String(), Title: severityWords[a.Severity] + ": " + a.RuleName}
	switch {
	case sig.To == toCompliance:
		n.Kind, n.Link = notify.BarrierAttempts, "/admin/barriers"
	case a.Severity == "critical":
		n.Kind = notify.AlertCritical
	}
	named, blind := to, []string(nil)
	if person != "" && s.Barred != nil {
		named = nil
		for _, u := range to {
			barred, err := s.Barred(ctx, u, person)
			if err != nil {
				return err
			}
			if barred {
				blind = append(blind, u)
			} else {
				named = append(named, u)
			}
		}
	}
	if len(named) == 0 {
		n.Link, n.Body = "", "An information barrier keeps everyone who hears of this alert from the person it is about. Ask an administrator without that barrier to look at it."
		_, err = s.Notices.SendOnce(ctx, "alert:"+a.ID.String(), blind, n)
		return err
	}
	who := ""
	if person != "" {
		if who, err = q.PersonName(ctx, a.UserID); err != nil {
			return err
		}
	}
	n.Body = strings.TrimSpace(about(who, on.IglooName) + " " + e.Summary)
	_, err = s.Notices.SendOnce(ctx, "alert:"+a.ID.String(), named, n)
	return err
}

// about names what an alert is on, as "Alice Smith, igloo risk."
func about(person, igloo string) string {
	switch {
	case person != "" && igloo != "":
		return person + ", igloo " + igloo + "."
	case person != "":
		return person + "."
	case igloo != "":
		return "Igloo " + igloo + "."
	}
	return ""
}

// audience lists who hears of an alert (spec §17.2, §17.4): the roles the
// settings name, and more of them for a high or critical one.
func (s *Service) audience(ctx context.Context, to, severity, person string) ([]string, error) {
	switch to {
	case toOwners:
		return nil, nil
	case toCompliance:
		return s.Compliance(ctx, person)
	}
	var names []string
	if to == toSecurity {
		if err := s.settings.Decode("notifications.alert_roles", &names); err != nil {
			return nil, err
		}
	}
	if to == toAdmins || severity == "high" || severity == "critical" {
		var more []string
		if err := s.settings.Decode("notifications.urgent_alert_roles", &more); err != nil {
			return nil, err
		}
		names = append(names, more...)
	}
	return s.Holders(ctx, names, person)
}

// tellOwner tells the igloo's owner, or a team's, what the rule saw.
func (s *Service) tellOwner(ctx context.Context, a store.Alert) error {
	var e Evidence
	var on Subject
	var actions []Action
	if err := errors.Join(json.Unmarshal(a.EvidenceJson, &e), json.Unmarshal(a.SubjectJson, &on), json.Unmarshal(a.ActionsJson, &actions)); err != nil {
		return err
	}
	if on.Group != "" {
		return s.tellTeam(ctx, on, e)
	}
	n := notify.Notice{Kind: notify.IglooAlert, Severity: "warning", Title: a.RuleName, Body: e.Summary}
	if on.IglooName != "" {
		n.Title, n.Link = a.RuleName+": "+on.IglooName, "/igloos/"+a.IglooID.String()
	}
	for _, x := range actions {
		if x.Action == ActStop && x.Status == "waiting" && x.DueAt != nil {
			n.Body += " If that goes on, Iglu saves and stops the igloo in " + span(int(x.DueAt.Sub(s.Now()).Round(5*60e9).Minutes())) + "."
		}
	}
	if _, err := s.Notices.Send(ctx, []string{a.UserID.String()}, n); err != nil || !a.IglooID.Valid {
		return err
	}
	// An alert the owner knows of is among the igloo's events (spec §19.3).
	raw, _ := json.Marshal(map[string]string{"what": a.RuleName, "error": e.Summary}) // two strings
	return store.New(s.pool).AlertOnTimeline(ctx, store.AlertOnTimelineParams{IglooID: a.IglooID, DataJson: raw})
}

func (s *Service) tellTeam(ctx context.Context, on Subject, e Evidence) error {
	owners, err := store.New(s.pool).GroupOwnerIDs(ctx, uuid(on.Group))
	if err != nil {
		return err
	}
	if len(owners) == 0 {
		return errors.New("the team has no owner")
	}
	body := "New igloos and starts for the team wait once the pool is full. Ask people to finish idle igloos, or ask an admin for a larger quota."
	if on.Thing == "hosted sites" {
		body = "A new site is refused once the pool is full. Ask people to end sites they no longer need, or ask an admin for a larger quota."
	}
	_, err = s.Notices.Send(ctx, texts(owners), notify.Notice{Kind: notify.GroupQuotaHigh, Severity: "warning", Link: "/admin/groups/" + on.Group,
		Title: strings.TrimSuffix(e.Summary, "."), Body: body})
	return err
}
