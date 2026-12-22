package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// testDataScript runs iglu_data.test as dev. -I keeps the work folder off
// Python's path, so the module's own folder is added by hand.
const testDataScript = `import json, sys
sys.path.append("/usr/local/lib/iglu/python")
import iglu_data
print(json.dumps(iglu_data.test(sys.argv[1])))`

// testData implements GET /data/test: the attached source is tried as the
// person would use it (spec §8.4), by dev, with the delivered files. The
// login shell brings the proxy, iglu-data's variables and the venv.
func (s *Server) testData(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("source")
	if !(agentapi.DataCredentialRequest{Source: slug, Purpose: "connect"}).Valid() {
		http.Error(w, "name a data source by its slug", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 80*time.Second)
	defer cancel()
	start := time.Now()
	out, err := s.Git.Run(ctx, []string{"bash", "-l", "-c", `exec "$@"`, "bash", "python3", "-I", "-c", testDataScript, slug},
		[]string{"HOME=/home/dev", "USER=dev", "PATH=/usr/local/bin:/usr/bin:/bin"}, nil)
	// The answer is the last line: a shell profile may print before it.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var res agentapi.DataTest
	if jerr := json.Unmarshal([]byte(lines[len(lines)-1]), &res); jerr != nil {
		slog.Warn("a data source was not tested", "source", slug, "error", err)
		res = agentapi.DataTest{Detail: "The test did not finish. Try the source from a terminal in the igloo."}
	}
	res.LatencyMS = time.Since(start).Milliseconds()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}
