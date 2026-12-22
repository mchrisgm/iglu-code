// Package learning holds Iglu's tutorials (spec §29.3): their YAML format,
// the built-in library, and which tutorials and steps apply to a person,
// decided by CEL expressions over that person's entitlements.
package learning

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Audiences are who a tutorial is written for (spec §29.3).
var Audiences = []string{"everyone", "developer", "analyst", "group_owner", "approver", "admin", "compliance", "privacy_officer"}

// Events are the events a step can wait for. UI events come from the app;
// server events arrive over the person's live connection (spec §19.5).
var Events = []string{
	// UI events
	"page.opened", "dialog.opened", "dialog.field_set", "palette.opened", "help.opened",
	// server events
	"igloo.created", "igloo.started", "igloo.opened", "igloo.saved", "igloo.resumed",
	"access_request.submitted", "access_request.decided", "download.requested", "download.decided",
	"site.named", "job.scheduled", "project.created", "data_source.attached", "review.decided",
	"change.decided", "group.created", "group.members_added", "policy.attached", "setting.changed", "setting.group_value_set",
	"data_source.created", "data_source.tested", "package_registry.created", "package_registry.tested",
	"config.exported", "config.checked", "barrier.created", "barrier.crossing_decided", "person.exported", "team.asked_to_finish",
	"emergency_stop.started", "emergency_stop.released", "tutorial.workspace_step",
}

// DefaultPassMark is the share of quiz answers, in percent, that passes a
// tutorial that sets none (spec §29.3).
const DefaultPassMark = 80

// Tutorial is one version of a tutorial.
type Tutorial struct {
	ID            string   `yaml:"id" json:"id"`
	Version       int      `yaml:"version" json:"version"`
	Title         string   `yaml:"title" json:"title"`
	Summary       string   `yaml:"summary,omitempty" json:"summary,omitempty"`
	Audience      []string `yaml:"audience" json:"audience"`
	DurationMin   int      `yaml:"duration_min" json:"duration_min"`
	Prerequisites []string `yaml:"prerequisites,omitempty" json:"prerequisites"`
	Practice      bool     `yaml:"practice,omitempty" json:"practice"`
	// Requires is a CEL expression over the person's entitlements; the
	// tutorial is offered only when it is true. Empty means always.
	Requires string `yaml:"requires,omitempty" json:"requires,omitempty"`
	// PassMark is the percent of quiz answers needed to pass; nil is
	// DefaultPassMark.
	PassMark *int   `yaml:"pass_mark,omitempty" json:"pass_mark,omitempty"`
	Steps    []Step `yaml:"steps" json:"steps"`
}

// Step is one step of a tutorial.
type Step struct {
	Title string `yaml:"title" json:"title"`
	// Body is markdown; it may hold {{...}} variables (spec §29.3).
	Body string `yaml:"body,omitempty" json:"body,omitempty"`
	// Target is the data-tour id of the element the step points at, and
	// Where names that element in words, so the spotlight is never the only
	// cue (spec §29.3 accessibility).
	Target string `yaml:"target,omitempty" json:"target,omitempty"`
	Where  string `yaml:"where,omitempty" json:"where,omitempty"`
	// Route is the page the target is on, for "Take me back to this step".
	Route string `yaml:"route,omitempty" json:"route,omitempty"`
	// When is a CEL expression; a step it rules out is skipped.
	When string `yaml:"when,omitempty" json:"when,omitempty"`
	// CompleteWhen names the event that completes the step and the values it
	// must carry; with none the step completes on Next.
	CompleteWhen map[string]string `yaml:"complete_when,omitempty" json:"complete_when,omitempty"`
	Quiz         *Quiz             `yaml:"quiz,omitempty" json:"quiz,omitempty"`
	// Image is an uploaded picture's id (its SHA-256), shown with the step;
	// ImageAlt says what it shows, for people who cannot see it.
	Image    string `yaml:"image,omitempty" json:"image,omitempty"`
	ImageAlt string `yaml:"image_alt,omitempty" json:"image_alt,omitempty"`
	// Video is an https address on one of learning.video_hosts; VideoCaption
	// says in words what it shows and says.
	Video        string `yaml:"video,omitempty" json:"video,omitempty"`
	VideoCaption string `yaml:"video_caption,omitempty" json:"video_caption,omitempty"`
}

// Quiz is a multiple-choice question; Answer indexes Options.
type Quiz struct {
	Question string   `yaml:"question" json:"question"`
	Options  []string `yaml:"options" json:"options"`
	Answer   int      `yaml:"answer" json:"-"`
}

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	targetPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	imagePattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Parse reads one tutorial, refusing unknown fields, and validates it.
func Parse(src []byte) (Tutorial, error) {
	var t Tutorial
	d := yaml.NewDecoder(bytes.NewReader(src))
	d.KnownFields(true)
	if err := d.Decode(&t); err != nil {
		return Tutorial{}, fmt.Errorf("tutorial: %w", err)
	}
	return t, t.Validate()
}

// Mark is the pass mark in percent.
func (t Tutorial) Mark() int {
	if t.PassMark == nil {
		return DefaultPassMark
	}
	return *t.PassMark
}

// Validate checks a tutorial on its own: its fields, and that its
// expressions compile. Prerequisites are checked against a catalogue.
func (t Tutorial) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if !idPattern.MatchString(t.ID) || len(t.ID) > 60 {
		bad("id %q: lowercase words joined by hyphens, at most 60 characters", t.ID)
	}
	if t.Version < 1 {
		bad("version must be 1 or more")
	}
	if strings.TrimSpace(t.Title) == "" || len(t.Title) > 120 {
		bad("title is needed, at most 120 characters")
	}
	if len(t.Audience) == 0 {
		bad("audience is needed")
	}
	for _, a := range t.Audience {
		if !slices.Contains(Audiences, a) {
			bad("audience %q is not one of %s", a, strings.Join(Audiences, ", "))
		}
	}
	if t.DurationMin < 1 || t.DurationMin > 120 {
		bad("duration_min must be 1 to 120")
	}
	if t.PassMark != nil && (*t.PassMark < 0 || *t.PassMark > 100) {
		bad("pass_mark must be 0 to 100")
	}
	for _, p := range t.Prerequisites {
		if p == t.ID {
			bad("a tutorial cannot be its own prerequisite")
		}
	}
	if err := checkExpr(t.Requires); err != nil {
		bad("requires: %v", err)
	}
	if len(t.Steps) == 0 || len(t.Steps) > 50 {
		bad("1 to 50 steps are needed")
	}
	for i, s := range t.Steps {
		n := i + 1
		if strings.TrimSpace(s.Title) == "" {
			bad("step %d: title is needed", n)
		}
		if s.Target != "" && !targetPattern.MatchString(s.Target) {
			bad("step %d: target %q is not a data-tour id", n, s.Target)
		}
		if s.Target != "" && s.Where == "" {
			bad("step %d: where must name the target in words", n)
		}
		if s.Image != "" && !imagePattern.MatchString(s.Image) {
			bad("step %d: image %q is not an uploaded image's id", n, s.Image)
		}
		if s.Image != "" && (strings.TrimSpace(s.ImageAlt) == "" || len(s.ImageAlt) > 300) {
			bad("step %d: image_alt must say what the image shows, at most 300 characters", n)
		}
		if s.Image == "" && s.ImageAlt != "" {
			bad("step %d: image_alt is only for a step with an image", n)
		}
		if u, err := url.Parse(s.Video); s.Video != "" && (err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(s.Video) > 500) {
			bad("step %d: video must be an https address", n)
		}
		if s.Video != "" && (strings.TrimSpace(s.VideoCaption) == "" || len(s.VideoCaption) > 5000) {
			bad("step %d: video_caption must give the video in words, at most 5000 characters", n)
		}
		if s.Video == "" && s.VideoCaption != "" {
			bad("step %d: video_caption is only for a step with a video", n)
		}
		if s.Route != "" && !strings.HasPrefix(s.Route, "/") {
			bad("step %d: route must start with /", n)
		}
		if err := checkVars(s.Title + " " + s.Body); err != nil {
			bad("step %d: %v", n, err)
		}
		if err := checkExpr(s.When); err != nil {
			bad("step %d: when: %v", n, err)
		}
		if s.CompleteWhen != nil && !slices.Contains(Events, s.CompleteWhen["event"]) {
			bad("step %d: complete_when needs an event, one of %s", n, strings.Join(Events, ", "))
		}
		if q := s.Quiz; q != nil {
			if strings.TrimSpace(q.Question) == "" || len(q.Options) < 2 || q.Answer < 0 || q.Answer >= len(q.Options) {
				bad("step %d: a quiz needs a question, two or more options and an answer among them", n)
			}
			if s.CompleteWhen != nil {
				bad("step %d: a quiz step completes when answered, not on an event", n)
			}
		}
	}
	return errors.Join(errs...)
}

// Document is the tutorial in its file format as JSON, quiz answers
// included: what an author edits and what is stored.
func (t Tutorial) Document() ([]byte, error) {
	y, err := yaml.Marshal(t)
	if err != nil {
		return nil, err
	}
	var v any
	if err := yaml.Unmarshal(y, &v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// Images lists the ids of the images the tutorial's steps show.
func (t Tutorial) Images() []string {
	var out []string
	for _, s := range t.Steps {
		if s.Image != "" && !slices.Contains(out, s.Image) {
			out = append(out, s.Image)
		}
	}
	return out
}

// Quizzes counts the tutorial's quiz steps.
func (t Tutorial) Quizzes() int {
	n := 0
	for _, s := range t.Steps {
		if s.Quiz != nil {
			n++
		}
	}
	return n
}
