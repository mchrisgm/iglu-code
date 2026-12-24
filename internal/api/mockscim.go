package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/scim"
)

// answered keeps what a handler answers.
type answered struct {
	bytes.Buffer
	header http.Header
	status int
}

func (a *answered) Header() http.Header    { return a.header }
func (a *answered) WriteHeader(status int) { a.status = status }

// ChangeMockDirectory has the simulated identity provider push a change to
// /scim/v2 with the token somebody gave it (extension spec §41.1).
func (s *Server) ChangeMockDirectory(ctx context.Context, request ChangeMockDirectoryRequestObject) (ChangeMockDirectoryResponseObject, error) {
	if !s.mock || s.scim == nil || request.Body == nil {
		return ChangeMockDirectory404JSONResponse(noMockTicket), nil
	}
	if _, ok := currentSession(ctx); !ok {
		return ChangeMockDirectory401JSONResponse{unauthenticated}, nil
	}
	directory := mock.SCIM{Send: func(ctx context.Context, method, path string, body []byte) (int, []byte) {
		r, err := http.NewRequestWithContext(ctx, method, scim.Prefix+"/"+path, bytes.NewReader(body))
		if err != nil {
			return http.StatusBadRequest, nil
		}
		r.Header.Set("Authorization", "Bearer "+request.Body.Token)
		out := answered{header: http.Header{}, status: http.StatusOK}
		s.scim.ServeHTTP(&out, r)
		return out.status, out.Bytes()
	}}
	n, err := directory.Do(ctx, string(request.Body.Do))
	if no, ok := errors.AsType[*mock.SCIMRefusal](err); ok {
		message := no.Detail
		if no.Status == http.StatusUnauthorized { // which gives no reason
			message = "Iglu does not take this token. Copy it again, or make another one."
		}
		return ChangeMockDirectory409JSONResponse{Error: "refused", Message: message}, nil
	}
	if err != nil {
		return nil, err
	}
	return ChangeMockDirectory200JSONResponse{Requests: n}, nil
}
