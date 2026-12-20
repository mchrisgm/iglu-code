// Package internalapi serves the internal listener igloos call (spec §12.3,
// §28): `:8788` on the igloo subnet only, HTTPS with Iglu's internal CA. Its
// routes are the ones tagged internal in api/openapi.yaml.
package internalapi

//go:generate go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config oapi-codegen.yaml ../../api/openapi.yaml

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// RatePerMinute is the limit per igloo address (spec §31: the internal API is
// rate-limited per igloo).
const RatePerMinute = 60

// Server answers the internal routes.
type Server struct {
	igloos *igloos.Service
	routes []string
}

// New returns the internal listener's handler, with the main API's request
// IDs, access log, recovery, headers, body limit and a per-address rate limit.
func New(svc *igloos.Service) (*Server, http.Handler) {
	s := &Server{igloos: svc}
	mux := http.NewServeMux()
	strict := NewStrictHandlerWithOptions(s, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			api.WriteError(w, http.StatusBadRequest, "bad_request", "The request could not be read.", nil)
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.ErrorContext(r.Context(), "internal handler failed", "event", "internal.handler_failed", "path", r.URL.Path, "error", err.Error())
			api.WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		},
	})
	HandlerWithOptions(strict, StdHTTPServerOptions{BaseRouter: recorder{s, mux}})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		api.WriteError(w, http.StatusNotFound, "not_found", "There is nothing at this address.", nil)
	})
	return s, api.Internal(mux, RatePerMinute)
}

type recorder struct {
	s   *Server
	mux *http.ServeMux
}

func (r recorder) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	r.s.routes = append(r.s.routes, pattern)
	r.mux.HandleFunc(pattern, h)
}

func (r recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) { r.mux.ServeHTTP(w, req) }

// EnrolIgloo implements StrictServerInterface.
func (s *Server) EnrolIgloo(ctx context.Context, req EnrolIglooRequestObject) (EnrolIglooResponseObject, error) {
	b := req.Body
	if b == nil || s.igloos == nil {
		return EnrolIgloo403JSONResponse{Error: "refused", Message: "Enrolment refused."}, nil
	}
	creds, err := s.igloos.Enrol(ctx, igloos.Enrolment{
		Source: api.ClientIP(ctx), MAC: b.Mac, Key: b.EnrolKey, BuildID: b.TemplateBuildId,
		CertSHA256: strings.ToLower(b.CertSha256),
	})
	if errors.Is(err, igloos.ErrEnrolRefused) {
		return EnrolIgloo403JSONResponse{Error: "refused", Message: "Enrolment refused."}, nil
	}
	if err != nil {
		return nil, err
	}
	return EnrolIgloo200JSONResponse{Token: creds.Token, ControlToken: creds.Control}, nil
}
