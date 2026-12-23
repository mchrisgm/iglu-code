package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// DataCredential hands the igloo the credential of an attached source,
// through the data broker, and audits it: source, mode, auth mode, igloo and
// purpose, never the value (spec §8.6).
func (s *Service) DataCredential(ctx context.Context, iglooID, source, purpose string) (datasources.Issue, error) {
	if s.Data == nil {
		return datasources.Issue{}, &datasources.Problem{Code: "not_available", Message: "Data sources are not set up in this Iglu."}
	}
	ig, err := s.Get(ctx, iglooID)
	if err != nil {
		return datasources.Issue{}, err
	}
	status, err := store.New(s.pool).UserStatus(ctx, ig.OwnerID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return datasources.Issue{}, err
	}
	upn, err := store.New(s.pool).UserPrincipalName(ctx, ig.OwnerID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return datasources.Issue{}, err
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &settings); err != nil {
		return datasources.Issue{}, err
	}
	r := datasources.Requester{IglooID: iglooID, Owner: ig.OwnerID.String(), OwnerUPN: upn, Template: ig.TemplateID, Status: ig.Status,
		OwnerActive: status == "active", Settings: settings}
	got, err := s.Data.Issue(ctx, r, source, purpose)
	event := audit.Event{Actor: audit.Actor{UserID: r.Owner}, Action: "data_credential.issue", TargetType: "igloo", TargetID: iglooID,
		Outcome: audit.Success, Details: map[string]any{"source": source, "purpose": purpose}}
	var p *datasources.Problem
	switch {
	case errors.As(err, &p):
		event.Outcome, event.Details["reason"] = audit.Denied, p.Code
	case err != nil:
		return datasources.Issue{}, err
	default:
		event.Details["mode"], event.Details["auth_mode"] = got.Mode, got.AuthMode
	}
	if werr := s.audit.Write(ctx, event); werr != nil {
		return datasources.Issue{}, werr
	}
	return got, err
}

// prepareDrives mounts and binds the igloo's attached drives before Proxmox
// starts its container, which is when mount points apply (spec §8.5).
func (s *Service) prepareDrives(ctx context.Context, id, owner pgtype.UUID, template string, settings []byte, node string, vmid int) error {
	if s.Drives == nil {
		return nil
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(settings, &stored); err != nil {
		return err
	}
	err := s.Drives.Prepare(ctx, datasources.DriveTarget{IglooID: id.String(), Owner: owner.String(), Template: template, Settings: stored, Node: node, VMID: vmid})
	if err != nil {
		return fmt.Errorf("its drives could not be prepared: %w", err)
	}
	return nil
}

// reachDrives has node mount the igloo's drives before a move takes it there.
func (s *Service) reachDrives(ctx context.Context, ig Igloo, node string) error {
	if s.Drives == nil {
		return nil
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &stored); err != nil {
		return err
	}
	return s.Drives.Reach(ctx, datasources.DriveTarget{IglooID: ig.ID.String(), Owner: ig.OwnerID.String(), Template: ig.TemplateID,
		Settings: stored, Node: node, VMID: int(ig.Vmid.Int32)})
}

// releaseDrives unmounts the igloo's own drive mounts once it has stopped.
// A failure is logged: the mounts are only reachable through the stopped
// container, and the next start mounts again.
func (s *Service) releaseDrives(ctx context.Context, ig Igloo) {
	if err := s.Drives.Release(ctx, ig.Node, ig.ID.String()); err != nil {
		slog.WarnContext(ctx, "an igloo's drives could not be unmounted", "event", "data.drive_release_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// unbindDrives takes the network drives out of a stopped igloo's container,
// which Proxmox copies only without them. The next start binds them again. A
// virtual machine has none.
func (s *Service) unbindDrives(ctx context.Context, ig Igloo) error {
	if IsVM(ig.WorkspaceKind) {
		return nil
	}
	return s.Drives.Unbind(ctx, ig.Node, int(ig.Vmid.Int32))
}
