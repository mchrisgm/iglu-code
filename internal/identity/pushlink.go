package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// PushApp redeems the Azure DevOps push app's refresh token (entra.PushApp).
type PushApp interface {
	Token(ctx context.Context, refreshToken string) (Refreshed, error)
}

// ErrOtherAccount means the account that consented to the push app is not
// the person's own Microsoft account.
var ErrOtherAccount = errors.New("identity: the push app was linked with another Microsoft account")

// adoPush keys the push token in the access cache; it is no provider name.
const adoPush = "ado-push"

// pushContext binds the sealed token to the Microsoft account, not the user,
// so a merge can move the link (internal/roles/merge.go).
func pushContext(subject string) []byte { return []byte("ado_push_links.refresh_token:" + subject) }

// LinkPush keeps the push app's refresh token for the person (spec §10,
// D-169 5c). The consenting account (oid) must be their own linked
// Microsoft account, so nobody pushes as someone else.
func (s *Service) LinkPush(ctx context.Context, userID, subject, refreshToken string, manage bool) error {
	id, err := userUUID(userID)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "link push", func(q *store.Queries) error {
		held, err := q.ListIdentities(ctx, id)
		if err != nil {
			return err
		}
		own := false
		for _, h := range held {
			own = own || (h.Provider == string(Microsoft) && h.Subject == subject && h.Status == "active")
		}
		if !own {
			return ErrOtherAccount
		}
		sealed, err := s.keys.Seal([]byte(refreshToken), pushContext(subject))
		if err != nil {
			return err
		}
		s.forgetPush(subject)
		return q.SetADOPushLink(ctx, store.SetADOPushLinkParams{UserID: id, Subject: subject, RefreshToken: sealed, Manage: manage})
	})
}

// PushLinked says when the person linked the push app, and whether that
// consent may also create repositories; ok false if never.
func (s *Service) PushLinked(ctx context.Context, userID string) (at time.Time, manage, ok bool, err error) {
	id, err := userUUID(userID)
	if err != nil {
		return time.Time{}, false, false, err
	}
	row, err := store.New(s.pool).GetADOPushLink(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, false, nil
	}
	return row.LinkedAt.Time, row.Manage, err == nil, err
}

// ManageToken is PushToken for creating a repository. A link without
// vso.code_manage is ErrNoToken, so no request is sent that must fail.
func (s *Service) ManageToken(ctx context.Context, app PushApp, userID string) (string, error) {
	_, manage, _, err := s.PushLinked(ctx, userID)
	if err != nil {
		return "", err
	}
	if !manage {
		return "", ErrNoToken
	}
	return s.PushToken(ctx, app, userID)
}

// UnlinkPush forgets the push app's token. Pushing to Azure DevOps stops;
// reading goes on with the sign-in token.
func (s *Service) UnlinkPush(ctx context.Context, userID string) error {
	id, err := userUUID(userID)
	if err != nil {
		return err
	}
	n, err := store.New(s.pool).DeleteADOPushLink(ctx, id)
	if err == nil && n == 0 {
		return ErrNotLinked
	}
	return err
}

// PushToken returns a token that can push to Azure DevOps as the person.
// ErrNoToken means they have not linked the push app, or Microsoft no
// longer honours the link (which is then forgotten, so they link again).
func (s *Service) PushToken(ctx context.Context, app PushApp, userID string) (string, error) {
	id, err := userUUID(userID)
	if err != nil {
		return "", err
	}
	// Asked first, because another server may have forgotten the link, or
	// linked another account.
	link, err := store.New(s.pool).GetADOPushLink(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoToken
	}
	if err != nil {
		return "", err
	}
	if held := s.heldInMemory(adoPush + "/" + link.Subject); held.AccessToken != "" {
		return held.AccessToken, nil
	}
	var got Refreshed
	revoked := false
	subject := ""
	err = s.inTx(ctx, "push token", func(q *store.Queries) error {
		row, err := q.GetADOPushLink(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoToken
		}
		if err != nil {
			return err
		}
		subject = row.Subject
		rt, err := s.keys.Open(row.RefreshToken, pushContext(subject))
		if err != nil {
			return fmt.Errorf("open the push token: %w", err)
		}
		got, err = app.Token(ctx, string(rt))
		if errors.Is(err, ErrRevoked) {
			revoked = true
			_, err = q.DeleteADOPushLink(ctx, id)
			return err
		}
		if err != nil {
			return err
		}
		if got.RefreshToken != "" && got.RefreshToken != string(rt) {
			sealed, err := s.keys.Seal([]byte(got.RefreshToken), pushContext(row.Subject))
			if err != nil {
				return err
			}
			if err := q.SetADOPushToken(ctx, store.SetADOPushTokenParams{UserID: id, RefreshToken: sealed}); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case err != nil:
		return "", err
	case revoked:
		return "", ErrNoToken
	}
	s.holdAccess(adoPush+"/"+subject, got)
	return got.AccessToken, nil
}

// forgetPush drops an account's push token: a new consent may allow more.
func (s *Service) forgetPush(subject string) {
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	delete(s.access, adoPush+"/"+subject)
}
