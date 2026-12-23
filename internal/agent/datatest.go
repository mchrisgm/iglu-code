package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// testDataScript runs iglu_data.test as dev. -I keeps the work folder off
// Python's path, so the module's own folder is added by hand.
const testDataScript = `import json, sys
sys.path.append(sys.argv[1])
import iglu_data
print(json.dumps(iglu_data.test(sys.argv[2])))`

// testData implements GET /data/test: the attached source is tried as the
// person would use it (spec §8.4), by dev, with the delivered files. The
// login shell brings the proxy, iglu-data's variables and the venv.
func (s *Server) testData(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("source")
	if !(agentapi.DataCredentialRequest{Source: slug, Purpose: "connect"}).Valid() {
		http.Error(w, "name a data source by its slug", http.StatusBadRequest)
		return
	}
	writeDataTest(w, s.runDataTest(r.Context(), slug))
}

// socketDataTest is POST /v1/data-test on the editors' socket (§12.20): the
// same try. It only reads, with the credential dev could fetch anyway.
func (s *Server) socketDataTest(w http.ResponseWriter, r *http.Request) {
	var req agentapi.DataCredentialRequest
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	req.Purpose = "connect"
	if err != nil || !req.Valid() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid","message":"Name a data source by its slug."}` + "\n"))
		return
	}
	writeDataTest(w, s.runDataTest(r.Context(), req.Source))
}

func writeDataTest(w http.ResponseWriter, res agentapi.DataTest) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// runDataTest tries the source named by a checked slug.
func (s *Server) runDataTest(ctx context.Context, slug string) agentapi.DataTest {
	ctx, cancel := context.WithTimeout(ctx, 80*time.Second)
	defer cancel()
	start := time.Now()
	argv, env := []string{"bash", "-l", "-c", `exec "$@"`, "bash", "python3", "-I", "-c", testDataScript, "/usr/local/lib/iglu/python", slug},
		[]string{"HOME=/home/dev", "USER=dev", "PATH=/usr/local/bin:/usr/bin:/bin"}
	if s.Windows != nil {
		if res, isDrive := s.Windows.testDrive(ctx, slug); isDrive {
			res.LatencyMS = time.Since(start).Milliseconds()
			return res
		}
		argv, env = []string{"python", "-I", "-c", testDataScript, agentapi.WindowsPrograms + `\python`, slug}, s.Windows.sessionEnv()
	}
	if s.Drives != nil { // the script then opens it as the person
		s.Drives.Bring(ctx)
		if p := s.Drives.Problems()[slug]; p != "" {
			return agentapi.DataTest{Detail: p, LatencyMS: time.Since(start).Milliseconds()}
		}
	}
	out, err := s.Git.Run(ctx, argv, env, nil)
	if errors.Is(err, exec.ErrNotFound) {
		return agentapi.DataTest{Detail: "This template has no Python, which Iglu tests a source with. Try the source with your own client."}
	}
	// The answer is the last line: a shell profile may print before it.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var res agentapi.DataTest
	if jerr := json.Unmarshal([]byte(lines[len(lines)-1]), &res); jerr != nil {
		slog.Warn("a data source was not tested", "source", slug, "error", err)
		res = agentapi.DataTest{Detail: "The test did not finish. Try the source from a terminal in the igloo."}
	}
	res.LatencyMS = time.Since(start).Milliseconds()
	return res
}
