package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestTheAgentNeedsIgluByAddressOverHTTPS(t *testing.T) {
	for _, url := range []string{"", "http://10.77.0.2:8788", "https://iglu.firm.example:8788"} {
		err := run(context.Background(), []string{"-iglu", url, "-state", t.TempDir()}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "-iglu") {
			t.Errorf("-iglu %q: %v", url, err)
		}
	}
}

func TestAFreshAgentWithoutItsKeyStopsBeforeServing(t *testing.T) {
	err := run(context.Background(), []string{"-iglu", "https://10.77.0.2:8788", "-iface", "lo", "-state", t.TempDir(), "-enrol-key-file", t.TempDir() + "/missing"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "enrolment key") {
		t.Errorf("got %v", err)
	}
}

func TestTheAgentPrintsItsVersion(t *testing.T) {
	var out strings.Builder
	if err := run(context.Background(), []string{"-version"}, &out, io.Discard); err != nil || out.String() != version+"\n" {
		t.Errorf("-version printed %q, %v", out.String(), err)
	}
}
