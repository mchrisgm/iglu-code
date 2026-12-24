package ticketing

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Service is Iglu's side of the ticketing tools.
type Service struct {
	pool *store.DB
	// Client reaches the tools. It follows no redirect, which could take
	// Iglu's sign-in elsewhere.
	Client *http.Client
	// Secrets reads a secret by its name in the secrets store; nil without a vault.
	Secrets func(ctx context.Context, name string) (string, error)
	// BaseURL is Iglu's own address, for links.
	BaseURL string
	// MockPage is where tickets open in mock mode (spec §30), whose tools have
	// no pages of their own; empty otherwise.
	MockPage string
	// Audit records what happens to tickets.
	Audit *audit.Log
	// Decide applies a ticket's decision to its request. A Problem is a
	// decision Iglu does not take, "decided" one that came too late.
	Decide func(ctx context.Context, d Decision) error
	// Solved closes a problem report whose ticket was closed.
	Solved func(ctx context.Context, report, ticket string) error
	Now    func() time.Time

	mu      sync.Mutex
	bearers map[string]bearer // by connection and version
}

// New returns a Service on pool that reaches the tools through next, or Go's
// own transport when next is nil.
func New(pool *pgxpool.Pool, baseURL string, next http.RoundTripper) *Service {
	return &Service{pool: store.Route(pool), BaseURL: baseURL, Now: time.Now, bearers: map[string]bearer{},
		Client: &http.Client{Transport: metrics.Transport{Next: next, System: metrics.To(metrics.Tickets)}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Test signs in to a connection and reads something, and says as whom.
func (s *Service) Test(ctx context.Context, id string) (string, error) {
	c, err := s.Connection(ctx, id)
	if err != nil {
		return "", err
	}
	return s.tool(c).test(ctx, c)
}

// page is where people open the ticket called number, at path in its tool.
func (s *Service) page(c Connection, path, number string) string {
	if s.MockPage != "" {
		return s.MockPage + "?number=" + url.QueryEscape(number)
	}
	return c.BaseURL + path
}
