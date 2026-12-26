package api

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// withoutHTTPS are the addresses that a device needs before it can use HTTPS.
// The pages answer too: they hold nothing, and one of them has the steps.
var withoutHTTPS = map[string]bool{"/healthz": true, "/readyz": true, "/iglu.crt": true, "/": true}

// tooPlain refuses a request over plain HTTP once the owner wants HTTPS only
// (home spec §48). It says whether it did.
func (s *Server) tooPlain(w http.ResponseWriter, r *http.Request) bool {
	if overHTTPS(r) || !s.home.HTTPS().Only() {
		return false
	}
	if _, pattern := s.mux.Handler(r); withoutHTTPS[pattern[strings.IndexByte(pattern, ' ')+1:]] {
		return false
	}
	address := "https://" + r.Host
	WriteError(w, http.StatusForbidden, "https_only", "This Iglu takes HTTPS only. Use "+address+".", map[string]any{"address": address})
	return true
}

// secured is Iglu's address over HTTPS for the request of ctx, and its host.
func (s *Server) secured(ctx context.Context) (address, host string) {
	u, err := url.Parse(s.address(ctx))
	if err != nil {
		return "", ""
	}
	u.Scheme = "https"
	return u.String(), strings.ToLower(u.Hostname())
}

func (s *Server) homeHTTPS(ctx context.Context) HomeHttps {
	now := s.home.HTTPS()
	address, host := s.secured(ctx)
	out := HomeHttps{Address: address, Covered: now.Covers(host), Only: now.Only(), Over: HomeHttpsOverNone}
	if now.Certificate() != nil {
		name := now.Name()
		out.Certificate = &name
	}
	switch x, _ := ctx.Value(exchangeKey{}).(exchange); {
	case x.r.TLS != nil:
		out.Over = HomeHttpsOverIglu
	case overHTTPS(x.r):
		out.Over = HomeHttpsOverProxy
	}
	return out
}

// GetHomeHttps is what the page "Secure connection" shows.
func (s *Server) GetHomeHttps(ctx context.Context, _ GetHomeHttpsRequestObject) (GetHomeHttpsResponseObject, error) { //nolint:revive // generated name
	if s.home == nil {
		return GetHomeHttps404JSONResponse(notHome), nil
	}
	return GetHomeHttps200JSONResponse(s.homeHTTPS(ctx)), nil
}

// MakeHomeHttps makes a certificate with which devices can use the address of
// this request.
func (s *Server) MakeHomeHttps(ctx context.Context, _ MakeHomeHttpsRequestObject) (MakeHomeHttpsResponseObject, error) { //nolint:revive // generated name
	if s.home == nil {
		return MakeHomeHttps404JSONResponse(notHome), nil
	}
	_, host := s.secured(ctx)
	if err := s.changeHTTPS(ctx, map[string]any{"host": host}, func(ctx context.Context) error { return s.home.Cover(ctx, host) }); err != nil {
		return nil, err
	}
	return MakeHomeHttps200JSONResponse(s.homeHTTPS(ctx)), nil
}

// SetHomeHttps ends plain HTTP, or begins it again.
func (s *Server) SetHomeHttps(ctx context.Context, request SetHomeHttpsRequestObject) (SetHomeHttpsResponseObject, error) { //nolint:revive // generated name
	if s.home == nil {
		return SetHomeHttps404JSONResponse(notHome), nil
	}
	only := request.Body.Only
	token, here := sessionToken(ctx)
	if !here {
		return SetHomeHttps401JSONResponse(unauthenticated), nil
	}
	if only && s.homeHTTPS(ctx).Over != HomeHttpsOverIglu {
		return SetHomeHttps409JSONResponse{Error: "not_https", Message: "Open Iglu with HTTPS first, so that you know it works on this device."}, nil
	}
	err := s.changeHTTPS(ctx, map[string]any{"only": only}, func(ctx context.Context) error {
		if only {
			// The others may have sent their cookie over plain HTTP, where
			// somebody could read it.
			if _, err := s.identity.SignOutOthers(ctx, token); err != nil {
				return err
			}
		}
		return s.home.OnlyHTTPS(ctx, only)
	})
	if err != nil {
		return nil, err
	}
	return SetHomeHttps200JSONResponse(s.homeHTTPS(ctx)), nil
}

func (s *Server) changeHTTPS(ctx context.Context, details map[string]any, change func(context.Context) error) error {
	if err := s.recording(ctx, audit.Event{Action: "home.https", TargetType: "home", Outcome: audit.Success, Details: details}, change); err != nil {
		return err
	}
	return s.home.LoadHTTPS(ctx)
}

// GetHomeCertificate gives a device what it has to trust.
func (s *Server) GetHomeCertificate(context.Context, GetHomeCertificateRequestObject) (GetHomeCertificateResponseObject, error) {
	var file []byte
	if s.home != nil {
		file = s.home.HTTPS().Certificate()
	}
	if file == nil {
		return GetHomeCertificate404JSONResponse{Error: "not_found", Message: "This Iglu has no certificate of its own."}, nil
	}
	name := `attachment; filename="iglu.crt"`
	return GetHomeCertificate200ApplicationxX509CaCertResponse{Body: bytes.NewReader(file), ContentLength: int64(len(file)),
		Headers: GetHomeCertificate200ResponseHeaders{ContentDisposition: &name}}, nil
}
