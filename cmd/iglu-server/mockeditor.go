package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// mockEditors is the mock agents' side of the editor integrations (spec §30):
// it keeps what Iglu sends each mock igloo and serves it on a Unix socket per
// igloo, so VS Code, JupyterLab and RStudio can be pointed at one with
// IGLU_AGENT_SOCKET.
type mockEditors struct {
	dir  string // made private on first use when empty
	mu   sync.Mutex
	docs map[string]agentapi.EditorInfo
	open []*http.Server
	// jobs are the mock igloos' jobs, which outlive one call to an agent.
	jobs *agentapi.FakeJobs
	// typed takes what was typed in an igloo with command audit on, once per
	// igloo (spec §12.13); done names the igloos it took them of.
	typed func(ctx context.Context, igloo string, b agentapi.CommandEvents) error
	done  map[string]bool
	// own is each mock igloo's editor settings, by its address.
	own map[netip.AddrPort]*agentapi.FakeSettings
	// agents are the agents in the mock igloos, by their address.
	agents map[netip.AddrPort]*agentapi.FakeAgent
	// disks are the homes in the mock igloos, by their address.
	disks map[netip.AddrPort]*agentapi.FakeDisk
	// inside is who works in each mock igloo beside its owner, by its address,
	// and rooms where their editors meet (spec §12.19).
	inside map[netip.AddrPort]*agentapi.FakeInside
	rooms  mockRooms
}

// dial is mockDial with the editor information, the settings, the jobs and the setup
// steps kept.
func (m *mockEditors) dial(addr netip.AddrPort, fingerprint, token string) igloos.Agent {
	a, _ := mockDial(addr, fingerprint, token).(agentapi.Fake)
	a.Editor, a.Jobs, a.Setup = m.set, m.jobs, mockSetup
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.own == nil {
		m.own = map[netip.AddrPort]*agentapi.FakeSettings{}
	}
	if m.own[addr] == nil {
		m.own[addr] = agentapi.NewFakeSettings()
	}
	a.Own = m.own[addr]
	if m.agents == nil {
		m.agents = map[netip.AddrPort]*agentapi.FakeAgent{}
	}
	if m.agents[addr] == nil {
		m.agents[addr] = agentapi.NewFakeAgent(mockOldRelease)
	}
	if m.disks == nil {
		m.disks = map[netip.AddrPort]*agentapi.FakeDisk{}
	}
	if m.disks[addr] == nil {
		m.disks[addr] = agentapi.NewFakeDisk()
	}
	a.Agent, a.Inside, a.Disk = m.agents[addr], m.in(addr), m.disks[addr]
	return a
}

// in is who the agent at addr was told is in its igloo. m is locked.
func (m *mockEditors) in(addr netip.AddrPort) *agentapi.FakeInside {
	if m.inside == nil {
		m.inside = map[netip.AddrPort]*agentapi.FakeInside{}
	}
	if m.inside[addr] == nil {
		m.inside[addr] = &agentapi.FakeInside{}
	}
	return m.inside[addr]
}

// socket is where the igloo's editor socket is.
func (m *mockEditors) socket(igloo string) string { return filepath.Join(m.dir, igloo+".sock") }

func (m *mockEditors) set(info agentapi.EditorInfo) error {
	if err := m.keep(info); err != nil || m.typed == nil || !info.CommandsRecorded {
		return err
	}
	m.mu.Lock()
	done := m.done[info.IglooID]
	m.mu.Unlock()
	if done {
		return nil
	}
	if err := m.typed(context.Background(), info.IglooID, mockTyping(info.IglooID, time.Now())); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done == nil {
		m.done = map[string]bool{}
	}
	m.done[info.IglooID] = true
	return nil
}

func (m *mockEditors) keep(info agentapi.EditorInfo) error {
	ports, err := agentapi.Fake{}.ListeningPorts(context.Background())
	if err != nil {
		return err
	}
	info.Ports = []agentapi.EditorPort{}
	for _, l := range ports.Ports {
		if agentapi.Hostable(l.Port) {
			info.Ports = append(info.Ports, agentapi.EditorPort{Port: l.Port, Process: l.Process})
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dir == "" {
		if m.dir, err = os.MkdirTemp("", "iglu-mock-"); err != nil { // mode 0700
			return err
		}
	}
	if _, listening := m.docs[info.IglooID]; !listening {
		if err := m.listen(info.IglooID); err != nil {
			// The demo works without it: a long TMPDIR can pass a socket path's limit.
			slog.Warn("no mock editor socket", "event", "mock.editor_socket_failed", "igloo_id", info.IglooID, "error", err.Error())
		}
	}
	if m.docs == nil {
		m.docs = map[string]agentapi.EditorInfo{}
	}
	m.docs[info.IglooID] = info
	return nil
}

func (m *mockEditors) get(igloo string) (agentapi.EditorInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.docs[igloo]
	return info, ok
}

// listen serves the reading half of the agent's socket (spec §12.20).
func (m *mockEditors) listen(igloo string) error {
	l, err := net.Listen("unix", m.socket(igloo))
	if err != nil {
		return err
	}
	answer := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/igloo", func(w http.ResponseWriter, _ *http.Request) {
		info, _ := m.get(igloo)
		answer(w, info)
	})
	mux.HandleFunc("POST /v1/data-test", func(w http.ResponseWriter, r *http.Request) {
		res, _ := agentapi.Fake{}.TestData(r.Context(), "")
		answer(w, res)
	})
	for _, path := range []string{"POST /v1/keep-working", "POST /v1/tutorial-event"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	}
	s := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	m.open = append(m.open, s)
	go func() { _ = s.Serve(l) }()
	slog.Info("mock editor socket", "event", "mock.editor_socket", "igloo_id", igloo, "path", m.socket(igloo))
	return nil
}

func (m *mockEditors) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.open {
		_ = s.Close()
	}
}

// page is the mock workspace of an igloo as v sees it: what its socket holds,
// and in VS Code the file that a session has open together.
func (m *mockEditors) page(ig store.Igloo, v workspace.Visitor) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := ig.ID.String()
		var shown workspace.MockApp
		info, ok := m.get(id)
		if ok {
			shown.Editor, shown.Socket = &info, m.socket(id)
		}
		var in agentapi.Collab
		if ig.Ip != nil {
			m.mu.Lock()
			agent := m.in(netip.AddrPortFrom(*ig.Ip, agentapi.Port))
			m.mu.Unlock()
			in = agent.Now()
		}
		pass, own := passOf(in, v.ID, v.Role == workspace.Owner)
		if v.Role != workspace.Owner && (v.App == "vscode" && !own.Editor || v.App == "terminal" && !own.Terminal) {
			workspace.Starting(w, ig, v.App)
			return
		}
		switch {
		case v.App == "terminal" && v.Role != workspace.Owner && info.CommandsRecorded && m.typed != nil:
			if err := m.typed(r.Context(), id, mockGuestTyping(id, v.ID, time.Now())); err != nil {
				slog.Warn("a mock command was not recorded", "event", "mock.command_failed", "igloo_id", id, "error", err.Error())
			}
		case v.App == "vscode" && pass != "":
			if r.Method == http.MethodPost {
				r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
				if err := m.rooms.write(id, pass, r.PostFormValue("note")); err != nil {
					http.Error(w, "The shared file was not saved: "+err.Error()+".", http.StatusForbidden)
					return
				}
			}
			text, reads, err := m.rooms.read(id, pass)
			if err != nil {
				http.Error(w, "The shared file cannot be opened: "+err.Error()+".", http.StatusForbidden)
				return
			}
			shown.Note = &workspace.MockNote{Text: text, Reads: reads}
		}
		workspace.Mock(ig, v.App, shown).ServeHTTP(w, r)
	})
}
