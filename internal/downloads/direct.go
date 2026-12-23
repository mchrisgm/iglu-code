package downloads

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/zricethezav/gitleaks/v8/detect"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// Passed is a file that one of an igloo's own apps hands to its owner's
// browser, held back until it was checked.
type Passed struct {
	// Body reads the checked file from its start; nil when it is refused.
	Body io.ReadCloser
	Size int64
	// Findings is how many DLP matches it has. They only warn (spec §16.1).
	Findings int
	// Refused says why it may not leave, or is empty.
	Refused string
}

// Event is the audit record of a file that left, or did not, through an app of
// the igloo.
func (p Passed) Event(owner, igloo, app, name string) audit.Event {
	e := audit.Event{Actor: audit.Actor{UserID: owner}, Action: "download.direct", TargetType: "igloo", TargetID: igloo, Outcome: audit.Success,
		Details: map[string]any{"app": app, "file": name, "bytes": p.Size, "findings": p.Findings}}
	if p.Refused != "" {
		e.Outcome, e.Details = audit.Denied, map[string]any{"app": app, "file": name, "reason": p.Refused}
	}
	return e
}

// CheckDirect holds a file from an igloo whose downloads are on to the rules
// that still apply then: blocked types, the size limit, and the scan, which
// only warns (spec §16.1). The file waits in the staging store without a
// name, so nothing of it is left behind.
func (s *Service) CheckDirect(ctx context.Context, owner, name string, body io.Reader) (Passed, error) {
	if s.Policy == nil {
		return Passed{}, errors.New("downloads: no rules to check a file with")
	}
	rules, _, err := s.Policy(ctx, owner, downloadField)
	if err != nil {
		return Passed{}, fmt.Errorf("downloads: rules: %w", err)
	}
	rules.AllowedExtensions = nil // only approval asks for listed types
	refuse := func(why string) (Passed, error) {
		metrics.Downloads.WithLabelValues("blocked").Inc()
		return Passed{Refused: why}, nil
	}
	if why := typeRefusal(name, rules); why != "" {
		return refuse(why)
	}
	f, err := os.CreateTemp(s.Dir, "direct-*") // s.Dir is empty without a staging store: then the temporary folder
	if err != nil {
		return Passed{}, fmt.Errorf("downloads: hold a file: %w", err)
	}
	_ = os.Remove(f.Name())
	limit := int64(max(rules.MaxFileMB, 1)) << 20
	size, err := io.Copy(f, io.LimitReader(body, limit+1))
	if err != nil || size > limit {
		_ = f.Close()
		if err != nil {
			return Passed{}, fmt.Errorf("downloads: hold a file: %w", err)
		}
		return refuse(fmt.Sprintf("It is larger than %d MB.", limit>>20))
	}
	patterns, err := s.patterns(ctx, rules)
	var detector *detect.Detector
	if err == nil {
		detector, err = newDetector(rules)
	}
	var found []Finding
	if err == nil {
		found, err = inspect(f, size, name, rules, patterns, detector)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		if why, ok := errors.AsType[uncheckable](err); ok {
			return refuse(string(why))
		}
		return Passed{}, err
	}
	metrics.Downloads.WithLabelValues("direct").Inc()
	return Passed{Body: f, Size: size, Findings: len(found)}, nil
}
