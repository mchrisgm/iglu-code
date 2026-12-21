package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// Spec §29.3: Learn shows the in-workspace tutorials and the steps an
// igloo's agent reported done.
func TestLearnShowsInWorkspaceTutorials(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	if err := s.audit.Write(t.Context(), audit.Event{Actor: audit.Actor{UserID: userID(t, pool, "Dave Diaz")}, Action: "tutorial.workspace_step",
		TargetType: "tutorial_step", TargetID: "jupyter-start/charting", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	got := decode[ListTutorials200JSONResponse](t, call(s, http.MethodGet, "/api/tutorials", dave))
	var found bool
	for _, w := range got.Workspace {
		for _, st := range w.Steps {
			if w.Id == "jupyter-start" && st.Id == "charting" {
				found = st.Done
			}
		}
	}
	if !found {
		t.Errorf("workspace tutorials = %+v", got.Workspace)
	}
}
