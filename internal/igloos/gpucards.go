package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// GPUsEvery is how often the cards of each node are looked at.
	GPUsEvery = time.Minute
	// gpuOff is a card that igloos do not get.
	gpuOff = "off"
	// overShare is how long an igloo may hold more than its share of a shared
	// card's memory.
	overShare = 10 * time.Minute
	// gpuAnswers is how long agents have to say how busy their GPUs are, and
	// gpuAsks how many are asked at once.
	gpuAnswers = 4 * time.Second
	gpuAsks    = 16
	// gpuWarning is how long before the end of its GPU hours an owner is told.
	gpuWarning = 30 * time.Minute
)

// ErrNoGPU is a card Iglu does not know.
var ErrNoGPU = errors.New("igloos: no such GPU")

// GPUsWoken is told when an admin chose another use for a card.
func (s *Service) GPUsWoken() <-chan struct{} { return s.gpuWake }

// TendGPUs keeps the cards iglu-hostd finds on each node, does what the use an
// admin chose for each needs, and holds igloos to their share of a shared card
// (spec §12.17). A node whose iglu-hostd does not answer gives out no cards, as
// nothing could put them into an igloo; those that igloos hold stay theirs.
func (s *Service) TendGPUs(ctx context.Context) error {
	if s.Drives == nil || s.Drives.Hosts == nil {
		return nil
	}
	nodes, err := store.New(s.pool).CapacityNodes(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range nodes {
		if !n.Online {
			continue // placement passes it over
		}
		host, err := s.Drives.Hosts.For(n.Node)
		var found hostapi.GPUs
		if err == nil {
			found, err = host.GPUs(ctx)
		}
		var he *hostapi.Error
		if errors.As(err, &he) && he.Status == http.StatusNotFound {
			continue // an iglu-hostd from before there were GPUs
		}
		if err != nil {
			lost, dbErr := store.New(s.pool).UnreadyGPUs(ctx, store.UnreadyGPUsParams{Node: n.Node, StateReason: clip("The node's iglu-hostd cannot be asked: "+err.Error()+".", 500)})
			if lost > 0 {
				slog.WarnContext(ctx, "a node's GPUs cannot be read", "event", "gpu.unreachable", "node", n.Node, "error", err.Error())
			}
			errs = append(errs, dbErr)
			continue
		}
		errs = append(errs, s.tendNodeGPUs(ctx, n.Node, host, found))
	}
	return errors.Join(errs...)
}

func (s *Service) tendNodeGPUs(ctx context.Context, node string, host hostapi.Host, found hostapi.GPUs) error {
	todo, err := s.keepGPUs(ctx, node, found)
	if err != nil {
		return err
	}
	// No igloo gets these cards now: they are not ready.
	failed := map[string]string{}
	for _, m := range todo {
		if err := host.SetMIG(ctx, m); err != nil {
			failed[m.PCI] = err.Error()
			slog.WarnContext(ctx, "a GPU could not be split as chosen", "event", "gpu.split_failed", "node", node, "pci", m.PCI, "error", err.Error())
		}
	}
	if len(todo) > 0 {
		if found, err = host.GPUs(ctx); err != nil {
			return nil // the next look finds what came of it
		}
		if _, err := s.keepGPUs(ctx, node, found); err != nil {
			return err
		}
		for pci, why := range failed {
			if err := store.New(s.pool).SetGPUReason(ctx, store.SetGPUReasonParams{Node: node, PciAddress: pci, StateReason: clip(why, 500)}); err != nil {
				return err
			}
		}
	}
	return s.holdToShare(ctx, node, found)
}

// keepGPUs writes down a node's cards and whether each can be used as chosen.
// It returns the splits that are missing, for cards that no igloo uses. A card
// without slices is used by nobody: its node has restarted since an igloo got
// one of them.
func (s *Service) keepGPUs(ctx context.Context, node string, found hostapi.GPUs) (todo []hostapi.MIG, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// As a placement does, so that a card is not given away meanwhile.
		if _, err := q.LockCapacityNodes(ctx); err != nil {
			return err
		}
		had, err := q.GPUs(ctx)
		if err != nil {
			return err
		}
		held, err := q.GPUHolders(ctx)
		if err != nil {
			return err
		}
		addresses := []string{}
		for _, c := range found.Cards {
			addresses = append(addresses, c.PCI)
			row := store.Gpu{Mode: gpuOff}
			if i := slices.IndexFunc(had, func(g store.Gpu) bool { return g.Node == node && g.PciAddress == c.PCI }); i >= 0 {
				row = had[i]
			}
			reason, split := gpuState(row, c, found)
			if split != nil && len(c.Slices) > 0 && slices.ContainsFunc(held, func(h store.GPUHoldersRow) bool { return h.GpuID == row.ID }) {
				reason, split = "It changes once no igloo uses it.", nil
			}
			if split != nil {
				todo = append(todo, *split)
			}
			state := "ready"
			if reason != "" {
				state = "not_ready"
			}
			parts, err := json.Marshal(append([]hostapi.GPUSlice{}, c.Slices...))
			if err != nil {
				return err
			}
			p := store.UpsertGPUParams{Node: node, PciAddress: c.PCI, Model: c.Model, MemoryGb: int32((c.MemoryMB + 1023) / 1024), //nolint:gosec // a card has far less
				MigCapable: c.MIG != "", MigProfiles: append([]string{}, c.Profiles...), SlicesJson: parts, State: state, StateReason: clip(reason, 500)}
			if c.Bound == "nvidia" {
				p.Driver = found.Driver
			}
			if err := q.UpsertGPU(ctx, p); err != nil {
				return err
			}
		}
		return q.MissGPUs(ctx, store.MissGPUsParams{Node: node, Found: addresses})
	})
	return todo, err
}

// gpuState says why a card cannot be used as an admin chose, if so, and the
// split it still needs.
func gpuState(g store.Gpu, c hostapi.GPU, found hostapi.GPUs) (reason string, split *hostapi.MIG) {
	switch {
	case g.Mode == gpuOff:
		return "", nil
	case g.Mode == GPUDedicated && c.Bound != "vfio-pci":
		return "The node must keep this card for virtual machines: bind it to vfio-pci there, and restart the node.", nil
	case g.Mode == GPUDedicated:
		return "", nil
	case c.Bound != "nvidia":
		return "The node has no NVIDIA driver on this card. Containers use the node's driver, so install it there.", nil
	case found.Problem != "":
		return "The node cannot ask the card: " + found.Problem + ".", nil
	case c.MIG == "restart":
		return "Restart the node: the card changes how it is split only then.", nil
	case g.Mode == GPUShared && c.MIG == "on":
		return "The card is being made whole.", &hostapi.MIG{PCI: c.PCI}
	case g.Mode == GPUShared:
		return "", nil
	case c.MIG == "":
		return "This card cannot be split.", nil
	}
	right := len(c.Slices) > 0 && !slices.ContainsFunc(c.Slices, func(p hostapi.GPUSlice) bool { return p.Profile != g.MigProfile })
	if c.MIG != "on" || g.MigProfile != "" && !right {
		return "The card is being split.", &hostapi.MIG{PCI: c.PCI, On: true, Profile: g.MigProfile}
	}
	if g.MigProfile == "" {
		return "Choose the size of its slices.", nil
	}
	return "", nil
}

// holdToShare stops igloos that keep more of a shared card's memory than their
// share, as nothing on the card itself keeps them apart (spec §12.17). Their
// owner is told first.
func (s *Service) holdToShare(ctx context.Context, node string, found hostapi.GPUs) error {
	q := store.New(s.pool)
	cards, err := q.GPUs(ctx)
	if err != nil {
		return err
	}
	holders, err := q.GPUHolders(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, h := range holders {
		i := slices.IndexFunc(cards, func(g store.Gpu) bool { return g.ID == h.GpuID && g.Node == node && g.Mode == GPUShared })
		if i < 0 || h.Status != "running" {
			continue
		}
		g := cards[i]
		at := slices.IndexFunc(found.Cards, func(c hostapi.GPU) bool { return c.PCI == g.PciAddress })
		if at < 0 || found.Cards[at].MemoryMB == 0 {
			continue
		}
		share, used := found.Cards[at].MemoryMB/s.gpuShare(), 0
		for _, u := range found.Cards[at].Users {
			if u.VMID == int(h.Vmid.Int32) {
				used = u.MemoryMB
			}
		}
		errs = append(errs, s.overShare(ctx, q, h, g, used, share))
	}
	return errors.Join(errs...)
}

func (s *Service) overShare(ctx context.Context, q *store.Queries, h store.GPUHoldersRow, g store.Gpu, used, share int) error {
	since := store.SetGPUOverParams{GpuID: h.GpuID, IglooID: h.IglooID}
	if used <= share {
		if !h.OverSince.Valid {
			return nil
		}
		return q.SetGPUOver(ctx, since)
	}
	body := fmt.Sprintf("It uses %.1f GB of the memory of the %s, and its share is %.1f GB, because other igloos use the same GPU.", float64(used)/1024, g.Model, float64(share)/1024)
	if !h.OverSince.Valid {
		since.OverSince = s.stamp()
		s.tell(ctx, h.IglooID, func(name string) notify.Notice {
			return notify.Notice{Kind: notify.IglooGPUSoon, Severity: "warning", Title: name + " uses too much of a shared GPU",
				Body: body + fmt.Sprintf(" Use less within %.0f minutes, or Iglu saves it and stops it.", overShare.Minutes())}
		})
		return q.SetGPUOver(ctx, since)
	}
	if s.Now().Sub(h.OverSince.Time) < overShare {
		return nil
	}
	if _, err := s.Park(ctx, h.IglooID.String(), "it used more than its share of a shared GPU"); err != nil {
		return err
	}
	s.tell(ctx, h.IglooID, func(name string) notify.Notice {
		return notify.Notice{Kind: notify.IglooGPUStopped, Severity: "warning", Title: name + " was saved and stopped", Body: body + " Its files are kept: Resume starts it again."}
	})
	return nil
}

// gpuHours saves and stops an igloo that has held its GPU for as long as its
// owner's policy allows (spec §12.17), or whose owner's policy does not allow
// that GPU any more, and warns the owner before. It says whether it stopped the
// igloo.
func (r *Reconciler) gpuHours(ctx context.Context, t store.ReconcileTargetsRow, ents map[string]entitlements.Field) (bool, error) {
	held := heldGPU(t.GpuJson)
	if held.count == 0 || !t.GpuSince.Valid {
		return false, nil
	}
	owner, link := []string{t.OwnerID.String()}, "/?igloo="+t.ID.String()
	if allowed, err := held.within(ents); err != nil {
		return false, err
	} else if allowed != held {
		return r.gpuRefused(ctx, t, owner, link)
	} else if err := store.New(r.svc.pool).ForgetReminder(ctx, gpuRefusedKey(t)); err != nil {
		return false, err
	}
	var hours int
	if json.Unmarshal(ents["gpu.max_running_hours"].Value, &hours) != nil || hours < 1 {
		return false, nil
	}
	end, now := t.GpuSince.Time.Add(time.Duration(hours)*time.Hour), r.svc.Now()
	switch {
	case !now.Before(end):
		if _, err := r.svc.Park(ctx, t.ID.String(), fmt.Sprintf("it held a GPU for %d hours", hours)); err != nil {
			return true, err
		}
		_, err := r.notices.Send(ctx, owner, notify.Notice{Kind: notify.IglooGPUStopped, Severity: "info", Link: link, Title: t.Name + " was saved and stopped",
			Body: fmt.Sprintf("It had its GPU for %d hours, the most your policy allows at a time. Its files are kept: Resume starts it again once a GPU is free.", hours)})
		return true, err
	case now.After(end.Add(-gpuWarning)):
		_, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/gpu-hours:"+end.UTC().Format(time.RFC3339), owner, notify.Notice{Kind: notify.IglooGPUSoon, Severity: "warning", Link: link,
			Title: t.Name + " gives its GPU back soon", Body: "Iglu saves it and stops it at " + end.UTC().Format("15:04 UTC") + ", because an igloo may keep a GPU for " + fmt.Sprint(hours) + " hours at a time."})
		return false, err
	}
	return false, nil
}

// gpuRefusedKey names the warning that an igloo's owner may not have the GPU it
// holds since its last start.
func gpuRefusedKey(t store.ReconcileTargetsRow) string {
	return "igloo:" + t.ID.String() + "/gpu-refused:" + t.GpuSince.Time.UTC().Format(time.RFC3339)
}

// gpuRefused ends the use of a GPU that its owner's policy no longer allows.
func (r *Reconciler) gpuRefused(ctx context.Context, t store.ReconcileTargetsRow, owner []string, link string) (bool, error) {
	key := gpuRefusedKey(t)
	first, err := r.notices.SendOnce(ctx, key, owner, notify.Notice{Kind: notify.IglooGPUSoon, Severity: "warning", Link: link, Title: t.Name + " gives its GPU back soon",
		Body: fmt.Sprintf("Your access changed and no longer includes this GPU. Iglu saves the igloo and stops it in %.0f minutes.", gpuWarning.Minutes())})
	if err != nil || first {
		return false, err
	}
	told, err := store.New(r.svc.pool).ReminderSentAt(ctx, key)
	if err != nil || r.svc.Now().Before(told.Time.Add(gpuWarning)) {
		return false, err
	}
	if _, err := r.svc.Park(ctx, t.ID.String(), "its owner may no longer have its GPU"); err != nil {
		return true, err
	}
	_, err = r.notices.Send(ctx, owner, notify.Notice{Kind: notify.IglooGPUStopped, Severity: "warning", Link: link, Title: t.Name + " was saved and stopped",
		Body: "Your access no longer includes its GPU. Its files are kept: Resume starts it again with what your access allows now."})
	return true, err
}

// GPUCard is a card for Admin → Cluster, with the igloos that hold it.
type GPUCard struct {
	store.Gpu
	Slices  []hostapi.GPUSlice
	Holders []store.GPUHoldersRow
	// Places is how many igloos can have it at once, in the use it has now.
	Places int
}

// GPUCards lists every card Iglu knows.
func (s *Service) GPUCards(ctx context.Context) ([]GPUCard, error) {
	q := store.New(s.pool)
	cards, err := q.GPUs(ctx)
	if err != nil {
		return nil, err
	}
	holders, err := q.GPUHolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GPUCard, 0, len(cards))
	for _, g := range cards {
		c := GPUCard{Gpu: g}
		if err := json.Unmarshal(g.SlicesJson, &c.Slices); err != nil {
			return nil, err
		}
		switch g.Mode {
		case GPUShared:
			c.Places = s.gpuShare()
		case GPUDedicated:
			c.Places = 1
		case GPUSlices:
			c.Places = len(c.Slices)
		}
		for _, h := range holders {
			if h.GpuID == g.ID {
				c.Holders = append(c.Holders, h)
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// SetGPUMode chooses what a card is used for: off, shared, dedicated, or mig
// with the size of its slices, which can only be chosen once the card says
// what sizes it has. A card in use keeps its use.
func (s *Service) SetGPUMode(ctx context.Context, by audit.Event, id, mode, profile string) error {
	var card pgtype.UUID
	if card.Scan(id) != nil {
		return ErrNoGPU
	}
	if !slices.Contains([]string{gpuOff, GPUShared, GPUDedicated, GPUSlices}, mode) {
		return &Refusal{Code: "bad_request", Message: "A GPU is off, shared, dedicated or mig."}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.LockCapacityNodes(ctx); err != nil {
			return err
		}
		g, err := q.LockGPU(ctx, card)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoGPU
		}
		if err != nil {
			return err
		}
		switch {
		case mode == GPUSlices && !g.MigCapable:
			return &Refusal{Code: "gpu_not_splittable", Message: "This card cannot be split into slices."}
		case mode == GPUSlices && profile != "" && !slices.Contains(g.MigProfiles, profile), mode != GPUSlices && profile != "":
			return &Refusal{Code: "gpu_size", Message: "The card has no slices of this size."}
		case mode == g.Mode && profile == g.MigProfile:
			return nil
		}
		holders, err := q.GPUHolders(ctx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(holders, func(h store.GPUHoldersRow) bool { return h.GpuID == g.ID }) {
			return &Refusal{Code: "gpu_in_use", Message: "Igloos use this GPU now. Stop them first, or drain the node."}
		}
		p := store.SetGPUModeParams{ID: card, Mode: mode, MigProfile: profile, State: "not_ready", StateReason: "Iglu is checking the card."}
		if mode == gpuOff {
			p.State, p.StateReason = "ready", ""
		}
		if g.State == "missing" { // it stays so until the node has it again
			p.State, p.StateReason = g.State, g.StateReason
		}
		if err := q.SetGPUMode(ctx, p); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "cluster.gpu.change", "gpu", id, audit.Success
		by.Details = map[string]any{"node": g.Node, "pci": g.PciAddress, "model": g.Model, "from": strings.TrimSpace(g.Mode + " " + g.MigProfile), "to": strings.TrimSpace(mode + " " + profile)}
		return s.audit.Record(ctx, tx, by)
	})
	if err == nil {
		select {
		case s.gpuWake <- struct{}{}:
		default:
		}
	}
	return err
}

// GPUOffer is a kind of GPU people can ask for, and how many there are.
type GPUOffer struct {
	Mode, Model string
	// Driver is what a container's template needs; empty for virtual machines.
	Driver string
	// MemoryMB is what one igloo can use of one.
	MemoryMB    int
	Free, Total int
	// Most is the most of them on one node, so the most for one igloo.
	Most int
}

// GPUOffers lists what the cluster has for igloos, whoever may have it.
func (s *Service) GPUOffers(ctx context.Context) ([]GPUOffer, error) {
	units, err := s.gpuUnits(ctx, store.New(s.pool), pgtype.UUID{})
	if err != nil {
		return nil, err
	}
	type kind struct{ mode, model, driver string }
	at, on := map[kind]*GPUOffer{}, map[kind]map[string]int{}
	for _, u := range units {
		if u.State != "ready" {
			continue
		}
		k := kind{u.Mode, u.model, u.Driver}
		if u.Mode == GPUDedicated {
			k.driver = ""
		}
		if at[k] == nil {
			at[k], on[k] = &GPUOffer{Mode: k.mode, Model: k.model, Driver: k.driver, MemoryMB: u.memoryMB / max(1, u.places)}, map[string]int{}
		}
		o := at[k]
		o.Total += u.places
		o.Free += max(0, u.places-u.held)
		on[k][u.Node]++
		o.Most = max(o.Most, on[k][u.Node])
	}
	out := make([]GPUOffer, 0, len(at))
	for _, o := range at {
		out = append(out, *o)
	}
	slices.SortFunc(out, func(a, b GPUOffer) int {
		return cmp.Or(cmp.Compare(a.Model, b.Model), cmp.Compare(a.Mode, b.Mode), cmp.Compare(a.Driver, b.Driver))
	})
	return out, nil
}

// GPUUse asks the agent of each running igloo with a GPU how busy that is
// (spec §12.17), by igloo id. One that does not answer in time is left out.
func (s *Service) GPUUse(ctx context.Context) (map[string]agentapi.GPU, error) {
	igloos, err := store.New(s.pool).RunningGPUIgloos(ctx)
	if err != nil || len(igloos) == 0 {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, gpuAnswers)
	defer cancel()
	var mu sync.Mutex
	var all sync.WaitGroup
	out, slots := map[string]agentapi.GPU{}, make(chan struct{}, gpuAsks)
	for _, ig := range igloos {
		all.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
			var got agentapi.GPU
			if err == nil {
				got, err = agent.GPU(ctx)
			}
			if err != nil || got.Cards == 0 {
				slog.DebugContext(ctx, "an igloo's GPU cannot be asked", "event", "gpu.silent", "igloo_id", ig.ID.String(), "error", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			out[ig.ID.String()] = got
		})
	}
	all.Wait()
	return out, nil
}

// GPUGraph is how busy an igloo's GPUs were in each period of step seconds
// since a time, from what is metered each minute and kept for a week.
func (s *Service) GPUGraph(ctx context.Context, ig Igloo, since time.Time, step int32) ([]store.IglooGPUUseRow, error) {
	return store.New(s.pool).IglooGPUUse(ctx, store.IglooGPUUseParams{IglooID: ig.ID, Since: pgtype.Timestamptz{Time: since, Valid: true}, Seconds: max(1, step)})
}
