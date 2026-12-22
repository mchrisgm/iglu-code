package aiproviders

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Reach is the part of the organisation a role sees: everywhere, or the
// owners in these cost centres or groups.
type Reach struct {
	Everywhere  bool
	CostCentres []string
	Groups      []string
}

// Use is one provider's traffic from one igloo on one UTC day (spec
// §12.11). Requests are the connections the proxy let through: it sees
// tunnels, never what goes inside them, so never prompts.
type Use struct {
	Provider             string
	IglooID, OwnerID     [16]byte
	IglooName, OwnerName string
	Day                  time.Time
	Requests             int64
	BytesUp, BytesDown   int64
}

// Usage sums the egress counts to each provider's domains per igloo and day
// since since, for the owners reach covers. A host two providers list
// counts for both.
func (p *Providers) Usage(ctx context.Context, since time.Time, reach Reach) ([]Use, error) {
	all, err := p.List(ctx)
	if err != nil {
		return nil, err
	}
	hosts, suffixes := names(all)
	params := store.AIEgressByDayParams{Since: pgtype.Timestamptz{Time: since, Valid: true}, Hosts: hosts, Suffixes: suffixes,
		Everywhere: reach.Everywhere, CostCentres: reach.CostCentres, Groups: make([]pgtype.UUID, 0, len(reach.Groups))}
	if params.CostCentres == nil {
		params.CostCentres = []string{}
	}
	for _, g := range reach.Groups {
		var id pgtype.UUID
		if err := id.Scan(g); err != nil {
			return nil, fmt.Errorf("aiproviders: usage: group %q: %w", g, err)
		}
		params.Groups = append(params.Groups, id)
	}
	if len(params.Hosts)+len(params.Suffixes) == 0 {
		return []Use{}, nil
	}
	rows, err := store.New(p.pool).AIEgressByDay(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("aiproviders: usage: %w", err)
	}
	return attribute(all, rows), nil
}

// Hosts are the names and the wildcard suffixes (".example.com") of every
// provider's domains, by which its traffic is known.
func (p *Providers) Hosts(ctx context.Context) (hosts, suffixes []string, err error) {
	all, err := p.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	hosts, suffixes = names(all)
	return hosts, suffixes, nil
}

func names(all []Provider) (hosts, suffixes []string) {
	hosts, suffixes = []string{}, []string{}
	for _, n := range named(all) {
		if strings.HasPrefix(n.Host, ".") {
			suffixes = append(suffixes, n.Host)
		} else {
			hosts = append(hosts, n.Host)
		}
	}
	return hosts, suffixes
}

// Named is one host of a provider, or with a leading dot a suffix.
type Named struct{ Provider, Host string }

func named(all []Provider) []Named {
	out := []Named{}
	for _, pr := range all {
		for _, d := range pr.EgressDomains {
			out = append(out, Named{pr.ID, strings.TrimPrefix(hostOf(d), "*")})
		}
	}
	return out
}

// Named lists every provider's hosts, for metering (spec §14.1).
func (p *Providers) Named(ctx context.Context) ([]Named, error) {
	all, err := p.List(ctx)
	if err != nil {
		return nil, err
	}
	return named(all), nil
}

// attribute sums rows (newest day first) per provider, igloo and day, in
// the order they first appear.
func attribute(all []Provider, rows []store.AIEgressByDayRow) []Use {
	out := []Use{}
	at := map[string]int{}
	for _, r := range rows {
		for _, pr := range all {
			if !covers(pr.EgressDomains, r.Host) {
				continue
			}
			key := fmt.Sprintf("%s|%x|%s", pr.ID, r.IglooID.Bytes, r.Day.Time.Format(time.DateOnly))
			i, ok := at[key]
			if !ok {
				i = len(out)
				at[key] = i
				out = append(out, Use{Provider: pr.ID, IglooID: r.IglooID.Bytes, IglooName: r.IglooName.String,
					OwnerID: r.OwnerID.Bytes, OwnerName: r.OwnerName.String, Day: r.Day.Time})
			}
			out[i].Requests += r.Connections
			out[i].BytesUp += r.BytesUp
			out[i].BytesDown += r.BytesDown
		}
	}
	return out
}

// covers is whether one of domains names host, on any port: the counts
// are kept per host.
func covers(domains []string, host string) bool {
	for _, d := range domains {
		name := hostOf(d)
		if rest, ok := strings.CutPrefix(name, "*."); ok {
			if strings.HasSuffix(host, "."+rest) {
				return true
			}
		} else if name == host {
			return true
		}
	}
	return false
}

// hostOf drops an entry's port.
func hostOf(domain string) string {
	if i := strings.LastIndexByte(domain, ':'); i > 0 {
		return domain[:i]
	}
	return domain
}
