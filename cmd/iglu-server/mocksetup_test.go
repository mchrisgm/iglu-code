package main

import (
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// The mock igloos find every setup step the mock repositories declare, one
// of which fails.
func TestTheMockIgloosFindTheMockRepositoriesSteps(t *testing.T) {
	const run = "5f0c8a50-5f0b-4b8e-9f0e-0d6a0c1b2a3c"
	steps, failing := 0, 0
	for name, data := range source.MockFiles {
		dir, file, _ := strings.Cut(name, "/")
		for i := range repoconfig.Parse(file, []byte(data)).Config.Setup {
			start, err := mockSetup(agentapi.SetupStep{ID: run, Dir: dir, File: file, SHA256: repoconfig.Digest([]byte(data)), Step: i, MemoryBytes: 1 << 30})
			if err == nil {
				err = start.Check()
			}
			if err != nil {
				t.Errorf("%s step %d: %v", name, i, err)
			}
			if steps++; start.Env[agentapi.FakeJobExit] != "" {
				failing++
			}
		}
	}
	if steps < 5 || failing != 1 {
		t.Errorf("%d steps, %d of them failing", steps, failing)
	}
	if _, err := mockSetup(agentapi.SetupStep{ID: run, Dir: "risk-dashboard", File: ".iglu.yml", SHA256: strings.Repeat("0", 64), MemoryBytes: 1}); err == nil {
		t.Error("a file Iglu did not check was used")
	}
}
