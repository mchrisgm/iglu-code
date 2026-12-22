package downloads

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/zricethezav/gitleaks/v8/detect"
)

// Scanner is a warn-only DLP pass under owner's download rules, for files
// that leave an igloo by another way, such as a published site (spec §24.2).
// The func is not safe to share, and is nil when the rules ask for no scan.
func (s *Service) Scanner(ctx context.Context, owner string) (func(name string, body []byte) []Finding, error) {
	if s.Policy == nil {
		return nil, errors.New("downloads: no rules to check a file with")
	}
	rules, _, err := s.Policy(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("downloads: rules: %w", err)
	}
	if rules.DLPScan != "secrets" && rules.DLPScan != "secrets_and_patterns" {
		return nil, nil
	}
	patterns, err := s.patterns(ctx, rules)
	if err != nil {
		return nil, err
	}
	detector, err := detect.NewDetectorDefaultConfig()
	if err != nil {
		return nil, fmt.Errorf("downloads: gitleaks: %w", err)
	}
	return func(name string, body []byte) []Finding {
		c := inspection{file: name, rules: rules, patterns: patterns, detector: detector}
		if err := c.contents("", bytes.NewReader(body), int64(len(body)), 0); err != nil {
			c.findings = append(c.findings, Finding{File: name, Rule: "not-checked", Masked: err.Error()})
		}
		return c.findings
	}, nil
}
