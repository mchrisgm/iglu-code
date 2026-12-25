package home

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ConnectGitHub makes p the owner's GitHub account, in place of any other, and
// its own repositories the place for new ones (§46.3).
func (s *Service) ConnectGitHub(ctx context.Context, accounts *identity.Service, p identity.Profile) error {
	owner, err := s.Owner(ctx)
	if err != nil {
		return err
	}
	err = accounts.Link(ctx, owner.ID, p)
	if errors.Is(err, identity.ErrProviderLinked) {
		if err := accounts.Unlink(ctx, owner.ID, identity.GitHub); err != nil {
			return err
		}
		err = accounts.Link(ctx, owner.ID, p)
	}
	if err != nil {
		return err
	}
	places := projects.NewLocations(s.pool)
	have, err := places.List(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(have, func(l projects.Location) bool {
		return l.Provider == string(identity.GitHub) && strings.EqualFold(l.Org, p.Login)
	}) {
		// A login has letters, digits, dashes and, at a company, one underscore.
		id := "github-" + strings.ReplaceAll(strings.ToLower(p.Login), "_", "-")
		if _, err := places.Create(ctx, projects.Location{ID: id, Name: p.Login + " on GitHub", Provider: string(identity.GitHub), Org: p.Login, Enabled: true}); err != nil {
			return err
		}
	}
	_, err = s.SyncPolicy(ctx)
	return err
}

// DisconnectGitHub forgets the owner's GitHub account and its token.
func (s *Service) DisconnectGitHub(ctx context.Context, accounts *identity.Service) error {
	owner, err := s.Owner(ctx)
	if err != nil {
		return err
	}
	if err := accounts.Unlink(ctx, owner.ID, identity.GitHub); !errors.Is(err, identity.ErrNotLinked) {
		return err
	}
	return nil
}

// SetServer keeps the secret of another Proxmox server, for the next start.
func (s *Service) SetServer(ctx context.Context, p Server) error {
	now, err := s.Installation(ctx)
	if err != nil {
		return err
	}
	if now == nil {
		return ErrNotHome
	}
	for name, value := range sealed(p.Values()) {
		if now.Values[name] = value; value == "" {
			delete(now.Values, name)
		}
	}
	values, err := s.seal(now.Values)
	if err != nil {
		return err
	}
	if err := store.New(s.db).SetInstallationValues(ctx, values); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	return nil
}
