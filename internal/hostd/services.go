package hostd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// serviceSet checks each element and writes it as nft takes it: an IPv4
// address or network, those inside another left out, as an interval set
// refuses overlaps.
func serviceSet(elements []string) ([]string, error) {
	if len(elements) > hostapi.MaxServices {
		return nil, fmt.Errorf("at most %d elements", hostapi.MaxServices)
	}
	all := make([]netip.Prefix, 0, len(elements))
	for _, e := range elements {
		p, err := netip.ParsePrefix(e)
		if err != nil {
			a, aerr := netip.ParseAddr(e)
			p, err = netip.PrefixFrom(a, 32), aerr
		}
		a := p.Addr()
		// Shorter than /8 would open most of the address space.
		if err != nil || !a.Is4() || p.Bits() < 8 || a.IsUnspecified() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() {
			return nil, errors.New("every element must be an IPv4 address or a network of /8 or smaller, not loopback, link-local or multicast")
		}
		all = append(all, p.Masked())
	}
	slices.SortFunc(all, func(a, b netip.Prefix) int { return a.Bits() - b.Bits() })
	var kept []netip.Prefix
	for _, p := range all {
		if !slices.ContainsFunc(kept, func(k netip.Prefix) bool { return k.Overlaps(p) }) {
			kept = append(kept, p)
		}
	}
	slices.SortFunc(kept, func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
	out := make([]string, len(kept))
	for i, p := range kept {
		if out[i] = p.String(); p.IsSingleIP() {
			out[i] = p.Addr().String()
		}
	}
	return out, nil
}

// setServices makes the gateway's iglu_services set exactly what Iglu sends
// (spec §7.2), in one nft transaction. A node without the iglu_gateway table
// routes no igloos and says so.
func (s *Server) setServices(w http.ResponseWriter, r *http.Request) {
	var in hostapi.Services
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*hostapi.MaxServices))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		refuse(w, r, http.StatusBadRequest, "the request cannot be read: "+err.Error())
		return
	}
	elements, err := serviceSet(in.Elements)
	if err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	// Each element was parsed as an address above, so none is nft syntax.
	args := []string{"flush", "set", "inet", gatewayTable, servicesSet}
	if len(elements) > 0 {
		args = append(args, ";", "add", "element", "inet", gatewayTable, servicesSet, "{")
		args = append(args, strings.Split(strings.Join(elements, " , "), " ")...)
		args = append(args, "}")
	}
	out := hostapi.ServicesSet{Gateway: true}
	if err := s.Run(r.Context(), "nft", args...); err != nil {
		if !strings.Contains(err.Error(), "No such file or directory") {
			refuse(w, r, http.StatusBadGateway, "the gateway's set cannot be written: "+err.Error())
			return
		}
		out.Gateway = false
	}
	done(r, "gateway", out.Gateway, "elements", len(elements))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

const servicesSet = "iglu_services"
