package hostd

import (
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// conntrackArgs checks a flush and builds conntrack's arguments: one igloo
// address, one target address of the same family and optionally one protocol
// and port; or the igloo's address alone, for every flow it started.
func conntrackArgs(f hostapi.Flows) ([]string, error) {
	igloo, err := netip.ParseAddr(f.Igloo)
	if err != nil || igloo.IsUnspecified() {
		return nil, errors.New("igloo_ip must be the igloo's address")
	}
	family := "ipv6"
	if igloo.Is4() {
		family = "ipv4"
	}
	args := []string{"-D", "-f", family, "-s", igloo.String()}
	if f.Target == "" && f.Protocol == "" && f.Port == 0 {
		return args, nil
	}
	target, err := netip.ParseAddr(f.Target)
	if err != nil || target.IsUnspecified() {
		return nil, errors.New("target_ip must be one address")
	}
	if igloo.Is4() != target.Is4() {
		return nil, errors.New("igloo_ip and target_ip must both be IPv4 or both IPv6")
	}
	args = append(args, "-d", target.String())
	switch {
	case f.Protocol == "" && f.Port == 0:
		return args, nil
	case f.Protocol != "tcp" && f.Protocol != "udp":
		return nil, errors.New("the protocol must be tcp or udp, and is needed with a port")
	case f.Port < 1 || f.Port > 65535:
		return nil, errors.New("the port must be 1 to 65535")
	}
	return append(args, "-p", f.Protocol, "--dport", strconv.Itoa(f.Port)), nil
}

func (s *Server) conntrackFlush(w http.ResponseWriter, r *http.Request) {
	var f hostapi.Flows
	if !decode(w, r, &f) {
		return
	}
	args, err := conntrackArgs(f)
	if err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	// conntrack exits 1 when nothing matched; that is success here.
	if err := s.Run(r.Context(), "conntrack", args...); err != nil && !strings.Contains(err.Error(), " 0 flow entries have been deleted") {
		refuse(w, r, http.StatusBadGateway, "the flows could not be ended: "+err.Error())
		return
	}
	done(r, "igloo", f.Igloo, "target", f.Target, "protocol", f.Protocol, "port", f.Port)
	w.WriteHeader(http.StatusNoContent)
}
