package agent

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// call sends the agent a heartbeat with token, as Iglu does from its address.
func call(s *Server, from, token string) int {
	req := httptest.NewRequest("POST", "/heartbeat", nil)
	req.RemoteAddr = from
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(agentapi.TimeHeader, strconv.FormatInt(time.Now().Unix(), 10))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w.Code
}

// A virtual machine that went back to a save point with its programs running
// does not boot, and holds the control token from then.
func TestATokenTheAgentDoesNotKnowMakesItAskIgluAgain(t *testing.T) {
	const fresh = "fresh-control-0123456789abcdefghijklmnop"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, prevControlFile), agentapi.Hash("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{}, 10)
	answers := []error{errors.New("the network is not up yet"), nil, ErrRefused}
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Dir: dir, Now: time.Now, askPause: time.Millisecond}
	s.Again = func(context.Context) ([]byte, error) {
		err := answers[0]
		answers = answers[1:]
		defer func() { asked <- struct{}{} }()
		return agentapi.Hash(fresh), err
	}

	if code := call(s, "10.0.0.9:1234", fresh); code != 401 || len(asked) != 0 {
		t.Fatalf("a call from another address: %d", code)
	}
	if code := call(s, "127.0.0.1:1234", fresh); code != 401 {
		t.Fatalf("a control token the agent does not know: %d", code)
	}
	<-asked // failed
	<-asked
	s.asking.Lock() // done
	s.asking.Unlock()
	if code := call(s, "127.0.0.1:1234", fresh); code != 204 {
		t.Errorf("the token of the second enrolment: %d", code)
	}
	if code := call(s, "127.0.0.1:1234", "older"); code != 401 {
		t.Errorf("the token before the last rotation still gets in: %d", code)
	}
	<-asked // refused, so the credentials stay
	s.asking.Lock()
	s.asked = time.Now()
	s.askPause = time.Hour
	s.asking.Unlock()
	if code := call(s, "127.0.0.1:1234", fresh); code != 204 {
		t.Errorf("after a refusal: %d", code)
	}
	s.AskAgain(context.Background())
	if len(answers) != 0 || len(asked) != 0 {
		t.Error("the agent asked again at once")
	}
	if _, err := os.Stat(filepath.Join(dir, prevControlFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the older hash is still kept: %v", err)
	}
}

func TestTheAgentsStateIsKeptForOneNetworkCard(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "iglu")
	keep := func(mac string) {
		t.Helper()
		if err := KeepFor(dir, mac); err != nil {
			t.Fatal(err)
		}
	}
	keep("02:00:00:00:00:01")
	for _, f := range []string{"token", "control.sha256", "agent.key"} {
		if err := os.WriteFile(filepath.Join(dir, f), bytes.Repeat([]byte("x"), 32), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	keep("02:00:00:00:00:01")
	if _, ok, err := Enrolled(dir); !ok || err != nil {
		t.Fatalf("the same igloo lost its enrolment: %v", err)
	}
	keep("02:00:00:00:00:02") // restored as another igloo
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 || left[0].Name() != "mac" {
		t.Errorf("left: %v, %v", left, err)
	}
	// An agent from before this file keeps its enrolment.
	if err := os.Remove(filepath.Join(dir, "mac")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.sha256"), bytes.Repeat([]byte("x"), 32), 0o600); err != nil {
		t.Fatal(err)
	}
	keep("02:00:00:00:00:02")
	if _, ok, err := Enrolled(dir); !ok || err != nil {
		t.Errorf("an updated agent lost its enrolment: %v", err)
	}
}
