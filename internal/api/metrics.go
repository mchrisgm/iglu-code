package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// MetricsAccess says who may read /metrics (spec §19.2): a caller holding
// Token, or one whose address is inside Allow. Either is enough.
type MetricsAccess struct {
	Token string
	Allow []netip.Prefix
}

// admits reports whether a caller at addr with this Authorization header may
// read the metrics.
func (a MetricsAccess) admits(addr netip.Addr, authorization string) bool {
	if slices.ContainsFunc(a.Allow, func(p netip.Prefix) bool { return p.Contains(addr.Unmap()) }) {
		return true
	}
	scheme, token, _ := strings.Cut(authorization, " ")
	if a.Token == "" || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	// Hashed first, so the comparison's time says nothing of the token's length.
	got, want := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(a.Token))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// GetMetrics serves the Prometheus metrics (spec §19.2). With no token and no
// allowed addresses configured there is nothing here.
func (s *Server) GetMetrics(ctx context.Context, _ GetMetricsRequestObject) (GetMetricsResponseObject, error) {
	if s.metrics == nil || s.metricsAccess.Token == "" && len(s.metricsAccess.Allow) == 0 {
		return GetMetrics404JSONResponse{Error: "not_found", Message: "There is nothing at this address."}, nil
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	if !s.metricsAccess.admits(ClientIP(ctx), x.r.Header.Get("Authorization")) {
		x.w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
		WriteError(x.w, http.StatusUnauthorized, "unauthorized", "The metrics need their bearer token.", nil)
		return nil, nil
	}
	s.metrics.ServeHTTP(x.w, x.r)
	return nil, nil
}
