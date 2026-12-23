package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// The demo and the browser tests act in the simulated tools through two
// addresses that only mock mode has (spec §30).
func TestMockModeCanActInTheSimulatedTools(t *testing.T) {
	s, fake, pool := ticketServer(t)
	clock := ticketClock(s)
	carol := signIn(t, s, "microsoft", "carol")
	ticketsFor(t, s, carol, "access_request", "ticket")
	const list = "/api/mock/tickets"
	if rec := send(s, http.MethodGet, list, "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("outside mock mode the list = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, list+"/REQ1", `{"do":"approve"}`, carol); rec.Code != http.StatusNotFound {
		t.Errorf("outside mock mode a decision = %d", rec.Code)
	}

	s.mockTickets = fake
	if rec := send(s, http.MethodGet, list, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a sign-in the list = %d", rec.Code)
	}
	dave := signIn(t, s, "microsoft", "dave")
	if rec := send(s, http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":8,"justification":"The risk model.","days":7}`, dave); rec.Code != http.StatusCreated {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	id := one(t, pool, `SELECT id::text FROM access_requests`)
	clock.pass(t, time.Second)
	number := ticketOf(t, pool, id)
	got := decode[ListMockTickets200JSONResponse](t, send(s, http.MethodGet, list, "", carol)).Tickets
	i := slices.IndexFunc(got, func(m MockTicket) bool { return m.Number == number })
	if i < 0 || got[i].Provider != ticketing.ServiceNow || !strings.Contains(got[i].Fields["short_description"], "Access request") {
		t.Fatalf("the tickets are %+v", got)
	}
	if rec := send(s, http.MethodPost, list+"/REQ1", `{"do":"approve"}`, carol); rec.Code != http.StatusNotFound {
		t.Errorf("a number that is not there = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, list+"/"+number, `{"do":"approve","by":"carol"}`, carol); rec.Code != http.StatusNoContent {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	clock.pass(t, time.Second) // it is due at once, as after a webhook
	if state := one(t, pool, `SELECT status FROM access_requests WHERE id = $1`, id); state != "approved" {
		t.Errorf("the request is %s", state)
	}
}
