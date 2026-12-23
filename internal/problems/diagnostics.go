package problems

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// maxLine is how much of one line the diagnostics hold. With the counts
	// below they stay under the table's 300,000 characters.
	maxLine     = 500
	maxSettings = 200
	maxEvents   = 50
	maxDenials  = 50
	// logWait is how long an igloo has to hand over its agent's log.
	logWait = 10 * time.Second

	stamp = "2006-01-02 15:04:05"
)

// diagnose writes what a report tells of the browser, Iglu and one igloo. It
// holds no file contents, typed commands or output of scripts, and everything
// that comes out of an igloo is masked and kept to its line.
func (s *Service) diagnose(ctx context.Context, browser string, svc *igloos.Service, ig *igloos.Igloo) (string, error) {
	var b strings.Builder
	line := func(format string, args ...any) { b.WriteString(clean(fmt.Sprintf(format, args...)) + "\n") }
	head := func(title string) { b.WriteString("\n" + title + "\n") }

	b.WriteString("Iglu diagnostics\n")
	line("Made: %s UTC", time.Now().UTC().Format(stamp))
	line("Iglu: %s", s.version)
	line("Browser: %s", browser)
	if ig == nil {
		return b.String(), nil
	}

	head("Igloo")
	line("Name: %s", ig.Name)
	line("Id: %s", ig.ID.String())
	line("Status: %s since %s UTC", ig.Status, ig.StatusAt.Time.UTC().Format(stamp))
	for _, x := range [][2]string{{"Detail", ig.StatusDetail}, {"Error", ig.Error}, {"Waiting", ig.WaitReason}} {
		if x[1] != "" {
			line("%s: %s", x[0], x[1])
		}
	}
	line("Template: %s, version %s", ig.TemplateID, ig.TemplateVersion)

	head("Settings")
	var set map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &set); err != nil {
		return "", fmt.Errorf("problems: read the igloo's settings: %w", err)
	}
	for i, k := range slices.Sorted(maps.Keys(set)) {
		if i == maxSettings {
			line("and %d more", len(set)-maxSettings)
			break
		}
		line("%s: %s", k, set[k])
	}

	events, err := svc.Timeline(ctx, *ig, 0, maxEvents)
	if err != nil {
		return "", err
	}
	head("Events, newest first")
	for _, e := range events {
		words := []string{e.Kind}
		for _, x := range [][2]string{{"action", e.Action}, {"repo", e.Repo}, {"what", e.What}, {"step", e.Step}, {"result", e.Result}, {"settings", strings.Join(e.Keys, " ")}, {"error", e.Error}} {
			if x[1] != "" {
				words = append(words, x[0]+": "+x[1])
			}
		}
		line("%s  %s", e.At.UTC().Format(stamp), strings.Join(words, "  "))
	}

	denied, err := store.New(s.pool).EgressDenialsOf(ctx, store.EgressDenialsOfParams{IglooID: ig.ID, Most: maxDenials})
	if err != nil {
		return "", fmt.Errorf("problems: read the refused connections: %w", err)
	}
	head("Connections the network proxy refused, newest first")
	if len(denied) == 0 {
		line("None are kept.")
	}
	for _, d := range denied {
		line("%s  %s:%d  %s  %d times", d.Minute.Time.UTC().Format(stamp), d.Host, d.Port, d.Reason, d.Count)
	}

	head(fmt.Sprintf("Agent log, the last %d lines", agentapi.LogBacklog))
	switch {
	case ig.WorkspaceKind == igloos.KindWindowsVM: // whose agent hands out no logs
		line("Iglu cannot read the log of a Windows igloo.")
		return b.String(), nil
	case ig.Status != "running":
		line("The igloo is not running, so its log cannot be read.")
		return b.String(), nil
	}
	lines, err := agentLog(ctx, svc, *ig)
	for _, l := range lines {
		line("%s", l)
	}
	if err != nil { // a broken igloo is what many reports are about
		line("The rest could not be read, because the igloo did not answer.")
	}
	return b.String(), nil
}

func agentLog(ctx context.Context, svc *igloos.Service, ig igloos.Igloo) ([]string, error) {
	agent, err := svc.AgentOf(ig)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, logWait)
	defer cancel()
	var lines []string
	err = agent.LogStream(ctx, "iglu-agent", time.Time{}, false, func(l agentapi.LogLine) error {
		if lines = append(lines, l.TS.UTC().Format(stamp)+"  "+l.Level+"  "+l.Msg); len(lines) > agentapi.LogBacklog {
			lines = lines[1:]
		}
		return nil
	})
	return lines, err
}

// clean masks what looks like a secret and keeps a value to one short line, so
// that nothing in it can pass for a line of Iglu's.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	s = agentapi.MaskLog(s)
	if r := []rune(s); len(r) > maxLine {
		s = string(r[:maxLine]) + " [cut]"
	}
	return s
}
