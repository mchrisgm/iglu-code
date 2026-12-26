package igloos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Making a team template (spec §12.16), one after the other on the leader:
//
//   - copying: a full clone of the igloo, which keeps its own disk as it is;
//   - cleaning: the copy starts with a firewall that lets it talk to Iglu alone,
//     its agent enrols, takes out what is personal and gets the template's key;
//   - packing: a full clone of the clean copy becomes the Proxmox template. The
//     copy cannot, since what was deleted from its disk could be read from the
//     free blocks of every igloo made from it;
//   - scanning: the node's iglu-hostd lists its packages and vulnerabilities.
//
// Then it is published or waits for the groups' owners. A server that stops
// leaves the containers with the row; the next run removes them and begins again.
const (
	// PublishEvery is how often TendPublishes looks for something to do.
	PublishEvery = time.Minute
	// publishTries is how often the work is begun again after a server stopped.
	publishTries = 3
	// publishAnswer is how long the owners of the groups have to answer, and
	// publishKept how long one that came to nothing is kept.
	publishAnswer, publishKept = 30 * 24 * time.Hour, 90 * 24 * time.Hour
	// publishGrace is how long the clean copy may take to shut down. Then Proxmox
	// cuts it off and says that all is well, but such a Windows would not start
	// again as a template. So it is longer than Iglu waits for a task: the
	// publishing fails before that.
	publishGrace = 15 * time.Minute
	// templateTag marks the containers of team templates, besides iglu.
	templateTag = "iglu-template"
)

// TendPublishes makes the team templates that were asked for.
func (p *Provisioner) TendPublishes(ctx context.Context) error {
	return p.publishes.run(ctx, p.publish)
}

// PublishWoken is told when there is something for TendPublishes to do.
func (s *Service) PublishWoken() <-chan struct{} { return s.publishWake }

func (s *Service) wakePublishes() {
	select {
	case s.publishWake <- struct{}{}:
	default:
	}
}

// publish does what there is to do now.
func (p *Provisioner) publish(ctx context.Context) error {
	svc, q := p.svc, store.New(p.svc.pool)
	if err := p.endUnanswered(ctx); err != nil {
		return err
	}
	left, err := q.PublishLeftovers(ctx)
	if err != nil {
		return err
	}
	var errs error
	untidy := map[pgtype.UUID]bool{}
	for _, x := range left {
		err := p.tidyPublish(ctx, x.ID)
		if err == nil {
			continue
		}
		errs = errors.Join(errs, err)
		if x.EndedAt.Valid || x.Status == "waiting" {
			continue
		}
		// Proxmox may still be at the clone that the last run began.
		if svc.Now().Sub(x.StatusAt.Time) < longTask {
			untidy[x.ID] = true
			continue
		}
		errs = errors.Join(errs, p.failPublish(ctx, x, err))
	}
	todo, err := q.PublishesToDo(ctx)
	if err != nil {
		return errors.Join(errs, err)
	}
	for _, x := range todo {
		if untidy[x.ID] {
			continue
		}
		err := p.makeTemplate(ctx, x)
		if ctx.Err() != nil {
			return ctx.Err() // the next run, here or on another server, begins it again
		}
		if err != nil && !errors.Is(err, errPublishEnded) {
			errs = errors.Join(errs, p.failPublish(ctx, x, err))
		}
		errs = errors.Join(errs, p.tidyPublish(ctx, x.ID))
	}
	errs = errors.Join(errs, p.removeDeleted(ctx), p.rescanTemplates(ctx))
	return errors.Join(errs, q.ForgetPublishes(ctx, pgtype.Timestamptz{Time: svc.Now().Add(-publishKept), Valid: true}))
}

// endUnanswered withdraws what nobody answered in time.
func (p *Provisioner) endUnanswered(ctx context.Context) error {
	ids, err := store.New(p.svc.pool).UnansweredPublishes(ctx, pgtype.Timestamptz{Time: p.svc.Now().Add(-publishAnswer), Valid: true})
	if err != nil {
		return err
	}
	for _, id := range ids {
		x, err := p.svc.Publishing(ctx, id.String())
		if err != nil {
			return err
		}
		const why = "Nobody answered within 30 days."
		if err := p.svc.endPublish(ctx, x.TemplatePublish, "withdrawn", why, audit.Event{}); errors.Is(err, errPublishEnded) {
			continue
		} else if err != nil {
			return err
		}
		p.svc.tellPublish(ctx, x, []string{x.RequestedBy.String()}, notify.TeamTemplateDecided, "warning", x.Name+" was not published", why+" Ask an owner of the group, then save the igloo as a team template again.")
	}
	return nil
}

func (p *Provisioner) failPublish(ctx context.Context, x store.TemplatePublish, why error) error {
	slog.WarnContext(ctx, "a team template could not be made", "event", "team_template.failed", "publish_id", x.ID.String(), "igloo", x.IglooName, "error", why.Error())
	if err := p.svc.endPublish(ctx, x, "failed", why.Error(), audit.Event{}); errors.Is(err, errPublishEnded) {
		return nil
	} else if err != nil {
		return err
	}
	full, err := p.svc.Publishing(ctx, x.ID.String())
	if err == nil {
		p.svc.tellOutcome(ctx, full)
	}
	return err
}

// makeTemplate takes x from the igloo to its approval.
func (p *Provisioner) makeTemplate(ctx context.Context, x store.TemplatePublish) error {
	svc, q := p.svc, store.New(p.svc.pool)
	err := svc.frozen(ctx, x.RequestedBy, x.BasedOnTemplateID)
	if no, ok := errors.AsType[*Refusal](err); ok { // it goes on after the freeze
		_, err := q.MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: x.Status, Detail: no.Message})
		return err
	} else if err != nil {
		return err
	}
	tries, err := q.BeginPublish(ctx, x.ID)
	if err != nil {
		return err
	}
	if tries > publishTries {
		return errors.New("the Iglu server stopped during it, " + strconv.Itoa(publishTries) + " times")
	}
	if x.Status != "scanning" {
		slog.InfoContext(ctx, "making a team template", "event", "team_template.started", "publish_id", x.ID.String(), "igloo", x.IglooName)
		c, err := p.copyIgloo(ctx, x)
		if err != nil {
			return err
		}
		if err := p.cleanCopy(ctx, x, c); err != nil {
			return err
		}
		if err := p.packCopy(ctx, x, c); err != nil {
			return err
		}
	}
	return p.scanTemplate(ctx, x)
}

// step says how far x is, unless it was withdrawn meanwhile.
func (p *Provisioner) step(ctx context.Context, x store.TemplatePublish, status string) error {
	n, err := store.New(p.svc.pool).MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: status})
	if err == nil && n == 0 {
		err = errPublishEnded
	}
	return err
}

// workingCopy is the copy of an igloo that a team template is made of.
type workingCopy struct {
	node string
	vmid int
}

func (p *Provisioner) copyIgloo(ctx context.Context, x store.TemplatePublish) (c workingCopy, err error) {
	svc, q := p.svc, store.New(p.svc.pool)
	if err := p.step(ctx, x, "copying"); err != nil {
		return c, err
	}
	if !x.IglooID.Valid {
		return c, errors.New(x.IglooName + " was deleted")
	}
	c.vmid, err = svc.holdVMID(ctx, func(q *store.Queries, vmid int32) error {
		return once(q.HoldPublishCopy(ctx, store.HoldPublishCopyParams{ID: x.ID, Vmid: vmid}))
	})
	if err != nil {
		return c, err
	}
	c.node, err = svc.copyDisk(ctx, copyTo{
		owner: x.RequestedBy, check: func(ctx context.Context, ig Igloo) error { return svc.publishable(ctx, ig, x.KeepWork) },
		details: map[string]any{"team_template": x.TemplateID, "publish": x.ID.String()},
		made: func(node string) error {
			return q.SetPublishNode(ctx, store.SetPublishNodeParams{ID: x.ID, Node: node})
		},
		waiting: func() error { return p.step(ctx, x, "copying") },
	}, CopyOf{Igloo: x.IglooID.String(), Name: x.IglooName}, proxmox.CloneRequest{
		NewID: c.vmid, Hostname: "iglu-" + x.Name, Pool: p.pool, Storage: p.storage, Description: "Iglu team template " + x.ID.String() + ", being made",
	})
	return c, err
}

// once turns "nothing was updated" into an error.
func once(n int64, err error) error {
	if err == nil && n == 0 {
		err = errors.New("a container id was given out twice")
	}
	return err
}

// cleanCopy has the copy's own agent take out what is personal.
func (p *Provisioner) cleanCopy(ctx context.Context, x store.TemplatePublish, c workingCopy) error {
	svc, q := p.svc, store.New(p.svc.pool)
	ip, mac, err := network.AllocateApart(ctx, svc.pool, p.network, x.ID, func(q *store.Queries, ip netip.Addr, mac net.HardwareAddr) (int64, error) {
		return q.SetPublishAddress(ctx, store.SetPublishAddressParams{Ip: &ip, Mac: mac, ID: x.ID})
	})
	if err != nil {
		return err
	}
	as := apart{tag: templateTag, hostname: "iglu-" + x.Name, description: "Iglu team template " + x.ID.String() + ", being made"}
	if err := p.shutIn(ctx, x.ID, as, c.node, c.vmid, ip, mac); err != nil {
		return err
	}
	if err := p.step(ctx, x, "cleaning"); err != nil {
		return err
	}
	if err := q.PublishBooted(ctx, x.ID); err != nil {
		return err
	}
	if err := svc.task(ctx, func() (string, error) { return svc.pve.Start(ctx, c.node, c.vmid) }); err != nil {
		return fmt.Errorf("the copy did not start: %w", err)
	}
	agent, err := p.agentOf(ctx, publishContext(x.ID), func() (enrolled, error) {
		r, err := q.Publish(ctx, x.ID)
		if err == nil && r.TemplatePublish.EndedAt.Valid {
			err = errPublishEnded
		}
		return enrolled{r.TemplatePublish.Ip, r.TemplatePublish.CertFingerprint, r.TemplatePublish.ControlSealed}, err
	})
	if err != nil {
		return err
	}
	if _, err := svc.statusOf(ctx, agent); err != nil {
		return fmt.Errorf("the copy's agent did not answer: %w", err)
	}
	ca, err := q.InternalCA(ctx)
	if err != nil {
		return err
	}
	key := svc.TemplateKey()
	report, err := agent.Sanitise(ctx, agentapi.SanitiseRequest{MAC: mac.String(), KeepWork: x.KeepWork, BuildID: x.ID.String(), EnrolKey: key, CA: ca.CertPem})
	if tooOld(err) {
		err = errors.New("its template is too old; an admin must build the Windows template again")
	}
	if err != nil {
		return fmt.Errorf("the copy could not be cleaned: %w", err)
	}
	cleaned := store.SetPublishCleanedParams{ID: x.ID, EnrolKeyHash: keyHash(key)}
	in := report.Contents
	report.Contents = nil
	base, err := q.TemplateBase(ctx, store.TemplateBaseParams{ID: x.BasedOnTemplateID, Version: x.BasedOnVersion})
	if err != nil {
		return err
	}
	if in != nil && base.Kind == KindWindowsVM { // a container's disk is read by its node, whatever its agent says
		if cleaned.ManifestJson, err = manifestOf(in.Programs, in.Pip, base.PackageManifestJson); err != nil {
			return err
		}
		if CheckSBOM(in.SBOM) == nil {
			cleaned.SbomJson = in.SBOM
		}
	}
	if cleaned.CleanJson, err = json.Marshal(report); err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, svc.pool, func(tx pgx.Tx) error {
		if err := store.New(tx).SetPublishCleaned(ctx, cleaned); err != nil {
			return err
		}
		return svc.recordPublish(ctx, tx, audit.Event{}, "clean", x, audit.Success, map[string]any{"report": report})
	})
	if err != nil {
		return err
	}
	if err := svc.task(ctx, func() (string, error) { return svc.pve.Shutdown(ctx, c.node, c.vmid, publishGrace) }); err != nil {
		return fmt.Errorf("the copy did not stop: %w", err)
	}
	return nil
}

// packCopy makes a Proxmox template of the clean copy.
func (p *Provisioner) packCopy(ctx context.Context, x store.TemplatePublish, c workingCopy) error {
	svc := p.svc
	if err := p.step(ctx, x, "packing"); err != nil {
		return err
	}
	have, err := svc.pve.Config(ctx, c.node, c.vmid)
	if err != nil {
		return err
	}
	disk := diskOf(have, Igloo{SettingsJson: []byte("{}")})
	vmid, err := svc.holdVMID(ctx, func(q *store.Queries, vmid int32) error {
		return once(q.HoldPublishTemplate(ctx, store.HoldPublishTemplateParams{ID: x.ID, Vmid: vmid, DiskGb: int32(disk)})) //nolint:gosec // G115: GB of one disk
	})
	if err != nil {
		return err
	}
	upid, err := svc.pve.Clone(ctx, proxmox.CloneRequest{Node: c.node, Template: c.vmid, NewID: vmid, Hostname: "iglu-" + x.Name, Pool: p.pool, Storage: p.storage,
		Description: "Iglu team template " + x.TemplateID, VM: proxmox.IsVM(have)})
	if err == nil {
		err = svc.waitLong(ctx, upid, func() error { return p.step(ctx, x, "packing") })
	}
	if err != nil {
		return fmt.Errorf("the clean copy could not be copied: %w", err)
	}
	// Its igloos get a network card and tags of their own.
	if err := svc.pve.Configure(ctx, c.node, vmid, url.Values{"tags": {"iglu;" + templateTag}, "onboot": {"0"}, "delete": {"net0"}}); err != nil {
		return fmt.Errorf("the template could not be set up: %w", err)
	}
	if err := svc.task(ctx, func() (string, error) { return svc.pve.MakeTemplate(ctx, c.node, vmid) }); err != nil {
		return fmt.Errorf("the copy could not be made a template: %w", err)
	}
	guests, err := svc.pve.Resources(ctx, "vm")
	if err != nil {
		return err
	}
	for _, g := range guests {
		if g.VMID == vmid && bool(g.Template) {
			return p.step(ctx, x, "scanning")
		}
	}
	return fmt.Errorf("guest %d on %s did not become a template", vmid, c.node)
}

// scanTemplate has the template scanned on its node, and publishes it or asks
// the owners of its groups.
func (p *Provisioner) scanTemplate(ctx context.Context, x store.TemplatePublish) error {
	svc, q := p.svc, store.New(p.svc.pool)
	row, err := svc.Publishing(ctx, x.ID.String())
	if err != nil {
		return err
	}
	x = row.TemplatePublish
	base, err := q.TemplateBase(ctx, store.TemplateBaseParams{ID: x.BasedOnTemplateID, Version: x.BasedOnVersion})
	if err != nil {
		return err
	}
	scan, err := p.scanOn(ctx, int(x.TemplateVmid.Int32), base.Kind, x.SbomJson)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		slog.WarnContext(ctx, "a team template was not scanned", "event", "team_template.scan_failed", "publish_id", x.ID.String(), "error", err.Error())
		scan.Problem = "The node's iglu-hostd could not scan it: " + err.Error()
	}
	found := store.SetPublishScanParams{ID: x.ID, ScanProblem: scan.Problem, ManifestJson: x.ManifestJson, SbomJson: x.SbomJson}
	var sum ScanSummary
	if scan.Problem == "" {
		if sum, err = SummariseScan(bytes.NewReader(scan.Report)); err != nil {
			found.ScanProblem = "The scanner's report could not be read."
		} else if found.VulnSummaryJson, err = json.Marshal(sum); err != nil {
			return err
		}
	}
	if len(scan.Dpkg) > 0 {
		if found.ManifestJson, err = manifestOf(scan.Dpkg, scan.Pip, base.PackageManifestJson); err != nil {
			return err
		}
	}
	if len(scan.SBOM) > 0 && CheckSBOM(scan.SBOM) == nil {
		found.SbomJson = scan.SBOM
	}
	why := ""
	if x.Mode == "auto" {
		switch {
		case found.ScanProblem != "":
			why = "It could not be scanned, so an owner of each group decides."
		case sum.Fixable["critical"] > 0:
			why = "It has a critical vulnerability with a fix available, so an owner of each group decides."
		}
	}
	r, err := svc.readyToPublish(ctx, row)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, svc.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockTeamTemplates(ctx); err != nil {
			return err
		}
		if err := q.SetPublishScan(ctx, found); err != nil {
			return err
		}
		if err := svc.recordPublish(ctx, tx, audit.Event{}, "scan", x, audit.Success, map[string]any{"scanner": sum.Scanner, "counts": sum.Counts, "fixable": sum.Fixable, "problem": found.ScanProblem}); err != nil {
			return err
		}
		x, err := q.LockPublish(ctx, x.ID)
		if err != nil {
			return err
		}
		if x.EndedAt.Valid {
			return errPublishEnded
		}
		if x.Mode == "auto" && why == "" {
			return svc.publishVersion(ctx, tx, x, r, audit.Event{})
		}
		_, err = q.MovePublish(ctx, store.MovePublishParams{ID: x.ID, Status: "waiting", Detail: why})
		return err
	})
	if err != nil {
		return err
	}
	if row, err = svc.Publishing(ctx, x.ID.String()); err != nil {
		return err
	}
	svc.tellOutcome(ctx, row)
	return nil
}

// scanOn has the node of a template scan it, or the list of the parts of a
// Windows one.
func (p *Provisioner) scanOn(ctx context.Context, vmid int, kind string, parts []byte) (hostapi.TemplateScan, error) {
	req := hostapi.ScanRequest{VMID: vmid}
	if kind == KindWindowsVM {
		if req.SBOM = parts; parts == nil {
			return hostapi.TemplateScan{Problem: "The copy could not list the parts of its programs, so there was nothing to scan."}, nil
		}
	}
	if p.svc.Drives == nil {
		return hostapi.TemplateScan{}, hostapi.ErrNoHelper
	}
	guests, err := p.svc.pve.Resources(ctx, "vm")
	if err != nil {
		return hostapi.TemplateScan{}, err
	}
	i := slices.IndexFunc(guests, func(g proxmox.Resource) bool { return g.VMID == vmid })
	if i < 0 {
		return hostapi.TemplateScan{}, fmt.Errorf("guest %d is not on the cluster", vmid)
	}
	host, err := p.svc.Drives.Hosts.For(guests[i].Node)
	if err != nil {
		return hostapi.TemplateScan{}, err
	}
	return host.ScanTemplate(ctx, req)
}

// manifestOf is what was found installed, with what only the base template's
// manifest says.
func manifestOf(dpkg, pip []agentapi.Installed, base []byte) ([]byte, error) {
	var m Manifest
	if err := json.Unmarshal(base, &m); err != nil {
		return nil, err
	}
	list := func(in []agentapi.Installed) []Package {
		out := make([]Package, len(in))
		for i, k := range in {
			out[i] = Package(k)
		}
		return out
	}
	m.Dpkg, m.Pip = list(dpkg), list(pip)
	return json.Marshal(m)
}

// tidyPublish removes the containers of a publishing that nothing needs, and
// frees the copy's address. It leaves alone what does not look like Iglu's.
func (p *Provisioner) tidyPublish(ctx context.Context, id pgtype.UUID) error {
	q := store.New(p.svc.pool)
	r, err := q.Publish(ctx, id)
	if err != nil {
		return err
	}
	x := r.TemplatePublish
	if x.CopyVmid.Valid {
		if err := p.removeCopy(ctx, int(x.CopyVmid.Int32)); err != nil {
			return err
		}
		if x.Ip != nil {
			if err := q.ReleaseDrillIP(ctx, *x.Ip); err != nil {
				return err
			}
		}
		if err := q.ForgetPublishCopy(ctx, id); err != nil {
			return err
		}
	}
	if !x.TemplateVmid.Valid || x.Status == "scanning" || x.Status == "waiting" || x.Status == "published" {
		return nil
	}
	if err := p.removeCopy(ctx, int(x.TemplateVmid.Int32)); err != nil {
		return err
	}
	slog.InfoContext(ctx, "removed what did not become a team template", "event", "team_template.removed", "publish_id", id.String(), "vmid", x.TemplateVmid.Int32)
	return q.ForgetPublishTemplate(ctx, id)
}

// removeCopy deletes a container that Iglu made of an igloo, if it is there.
func (p *Provisioner) removeCopy(ctx context.Context, vmid int) error {
	svc := p.svc
	guests, err := svc.pve.Resources(ctx, "vm")
	if err != nil {
		return err
	}
	for _, g := range guests {
		if g.VMID != vmid {
			continue
		}
		if g.Pool != p.pool && !strings.Contains(g.Tags, templateTag) {
			return fmt.Errorf("guest %d on %s is not in the pool %s, so Iglu left it alone", vmid, g.Node, p.pool)
		}
		if err := svc.stopAndDelete(ctx, g.Node, vmid); err != nil {
			return fmt.Errorf("guest %d on %s could not be deleted: %w", vmid, g.Node, err)
		}
	}
	return nil
}

// stopAndDelete deletes a guest nobody works in, stopped at once if it runs.
func (s *Service) stopAndDelete(ctx context.Context, node string, vmid int) error {
	running, err := s.pve.Running(ctx, node, vmid)
	if err != nil {
		return err
	}
	if running {
		if err := s.task(ctx, func() (string, error) { return s.pve.Stop(ctx, node, vmid) }); err != nil {
			return err
		}
	}
	return s.task(ctx, func() (string, error) { return s.pve.Delete(ctx, node, vmid) })
}

// publishContext binds a sealed control token to one copy.
func publishContext(id pgtype.UUID) []byte {
	return []byte("template_publishes.control_sealed:" + id.String())
}
