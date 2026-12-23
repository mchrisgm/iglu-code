package main

import (
	"errors"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/collab"
)

// mockCollabKey and mockCollabURL are mock mode's collaboration server, when
// none is configured. Not a secret: it is published here.
const (
	mockCollabKey = "iglu mock mode: not a secret, only long enough"
	mockCollabURL = "http://collaboration.firm.example:8100"
)

// mockRooms is the fake collaboration server (spec §30). Like the real one it
// knows people by the passes that Iglu signs; it holds one file per igloo.
type mockRooms struct {
	key   string
	mu    sync.Mutex
	files map[string]string
}

var errMockPass = errors.New("the collaboration server does not know this pass")

// role is who pass says its bearer is.
func (m *mockRooms) role(pass string) (string, error) {
	t, err := jwt.ParseSigned(pass, []jose.SignatureAlgorithm{jose.HS256})
	if err != nil {
		return "", errMockPass
	}
	var std jwt.Claims
	var who struct {
		Role string `json:"email"` // see collab.Host
	}
	if err := t.Claims([]byte(m.key), &std, &who); err != nil || std.ValidateWithLeeway(jwt.Expected{Time: time.Now()}, 0) != nil {
		return "", errMockPass
	}
	return who.Role, nil
}

// read is the file that room's people have open, and whether pass may only
// read it.
func (m *mockRooms) read(room, pass string) (text string, reads bool, err error) {
	role, err := m.role(pass)
	if err != nil {
		return "", false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	text, ok := m.files[room]
	if !ok {
		text = "# Notes\n\nEverybody in this session sees this file.\n"
	}
	return text, role == collab.Watch, nil
}

// write saves the file, unless pass may only read it.
func (m *mockRooms) write(room, pass, text string) error {
	switch _, reads, err := m.read(room, pass); {
	case err != nil:
		return err
	case reads:
		return errors.New("you watch this session, so you cannot change its files")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.files == nil {
		m.files = map[string]string{}
	}
	m.files[room] = text
	return nil
}

// passOf is what person is known by at the collaboration server, empty when
// they are not in its room; owned says that it is the igloo's owner.
func passOf(in agentapi.Collab, person string, owned bool) (pass string, there agentapi.CollabPerson) {
	if owned {
		return in.Token, there
	}
	for _, p := range in.People {
		if p.ID == person {
			return p.Token, p
		}
	}
	return "", there
}
