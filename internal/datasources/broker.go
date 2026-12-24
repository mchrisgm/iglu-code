package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// IssuesPerHour is how many credentials one igloo may get an hour (spec §8.6).
const IssuesPerHour = 120

// CacheFor is how long a helper may keep a service or personal credential
// in the igloo's tmpfs, unless the igloo stops first (spec §8.6).
const CacheFor = 8 * time.Hour

// Requester is the igloo asking the broker, as Iglu knows it now.
type Requester struct {
	IglooID, Owner, Template string
	OwnerUPN                 string // the owner's sign-in name, the S3 role session's name
	Status                   string // the igloo's
	OwnerActive              bool
	Settings                 map[string]json.RawMessage
}

// Issue is what the broker hands an igloo for one source. Only the
// fields its auth mode uses are set.
type Issue struct {
	Source, Type, Mode, AuthMode string
	Username, Password           string
	Token                        string
	AccessKeyID, SecretKey       string
	SessionToken                 string
	// Expires is when the helper must ask again: CacheFor from now, or the
	// token's own expiry.
	Expires time.Time
}

// Broker hands igloos the credentials of their attached sources, checking
// everything again each time (spec §8.6).
type Broker struct {
	Checker     *Checker
	Credentials *Credentials
	Vault       secrets.Vault
	// Tokens redeems the owner's Microsoft refresh token for a source's
	// scope (identity.Service.ResourceToken behind a small adapter).
	Tokens Tokens
	// Roles assumes S3 roles; AWS is Iglu's own key that calls it when the
	// source names no service account of its own.
	Roles RoleAssumer
	AWS   AWSKeys
	Now   func() time.Time
	// Log, if set, writes each answer to the live console's Data source.
	Log *EventLog
}

// Tokens gives an access token for scope acting as the person, and when it
// expires. ErrNoEntra means the person has no Microsoft sign-in to use.
type Tokens interface {
	ResourceToken(ctx context.Context, userID, scope string) (string, time.Time, error)
}

// ErrNoEntra is what Tokens answers for someone without a usable Microsoft
// sign-in.
var ErrNoEntra = errors.New("datasources: no Microsoft sign-in")

var purposeWord = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Refusals the broker gives, each with a message for the person.
var (
	errRefusedIgloo = &Problem{Code: "refused", Message: "This igloo may not get data credentials now: it is not running, or its owner cannot sign in."}
	errNotAttached  = &Problem{Code: "not_attached", Message: "That data source is not attached to this igloo. Attach it from the igloo's page in Iglu."}
	errDrive        = &Problem{Code: "refused", Message: "Iglu connects this drive itself, so it needs no sign-in."}
	errTooMany      = &Problem{Code: "rate_limited", Message: fmt.Sprintf("This igloo asked for more than %d credentials in the last hour. Wait a few minutes and try again.", IssuesPerHour)}
)

// Issue checks that r may use the source with slug now and returns its
// credential, recording the issuance. The value is never logged.
func (b *Broker) Issue(ctx context.Context, r Requester, slug, purpose string) (Issue, error) {
	c, err := b.issue(ctx, r, slug, purpose)
	b.Log.answered(r, slug, purpose, c, err)
	return c, err
}

func (b *Broker) issue(ctx context.Context, r Requester, slug, purpose string) (Issue, error) {
	if !purposeWord.MatchString(purpose) {
		return Issue{}, invalid("purpose", "Name the purpose in one lower-case word, such as connect.")
	}
	if r.Status != "running" || !r.OwnerActive {
		return Issue{}, errRefusedIgloo
	}
	attached, err := b.Checker.Access.Attachments(ctx, r.IglooID)
	if err != nil {
		return Issue{}, err
	}
	i := slices.IndexFunc(attached, func(a Attachment) bool { return a.Source == slug })
	if i < 0 {
		return Issue{}, errNotAttached
	}
	ch, err := b.Checker.For(ctx, r.Owner, r.IglooID, r.Template, r.Settings)
	if err != nil {
		return Issue{}, err
	}
	src, use, no, err := b.Checker.Choose(ctx, ch, slug, attached[i].Mode)
	if err != nil {
		return Issue{}, err
	}
	if no != nil {
		_, reason := StatusOf(no)
		return Issue{}, &Problem{Code: "refused", Message: reason}
	}
	// The node signs in to a drive, or the agent of a virtual machine: nobody
	// else needs the password of what may be a shared account.
	if IsDrive(src.Type) && (!entitlements.IsVM(ch.Igloo.Kind) || purpose != agentapi.DriveMountPurpose) {
		return Issue{}, errDrive
	}
	var ig, sid, owner pgtype.UUID
	if err := errors.Join(ig.Scan(r.IglooID), sid.Scan(src.ID), owner.Scan(r.Owner)); err != nil {
		return Issue{}, err
	}
	q := store.New(b.Checker.Access.pool)
	// shortcut: the count and the insert are not one step, so a burst of
	// simultaneous requests can pass the limit by a few; lock per igloo if that matters.
	n, err := q.DataIssuesSince(ctx, store.DataIssuesSinceParams{IglooID: ig, Since: pgtype.Timestamptz{Time: b.now().Add(-time.Hour), Valid: true}})
	if err != nil {
		return Issue{}, fmt.Errorf("datasources: broker: %w", err)
	}
	if n >= IssuesPerHour {
		return Issue{}, errTooMany
	}
	c := Issue{Source: src.Slug, Type: src.Type, Mode: use.Mode, AuthMode: use.AuthMode, Expires: b.now().Add(CacheFor)}
	switch use.AuthMode {
	case "service":
		if err := b.service(ctx, src, use.Mode, r.OwnerUPN, &c); err != nil {
			return Issue{}, err
		}
	case "user_password":
		c.Username, c.Password, err = b.Credentials.Secret(ctx, r.Owner, src.ID)
		var p *Problem
		if errors.As(err, &p) && p.Code == "not_found" {
			return Issue{}, &Problem{Code: "no_credential", Message: "Set your sign-in for " + src.Name + " in Iglu, under Profile, Data credentials."}
		}
		if err != nil {
			return Issue{}, err
		}
	case "entra_token":
		if err := b.entra(ctx, r.Owner, src, &c); err != nil {
			return Issue{}, err
		}
	case "anonymous":
	default:
		return Issue{}, &Problem{Code: "not_available", Message: "Iglu cannot issue " + use.AuthMode + " credentials."}
	}
	if err := q.InsertDataIssue(ctx, store.InsertDataIssueParams{IglooID: ig, SourceID: sid, UserID: owner, AuthMode: use.AuthMode, Purpose: purpose}); err != nil {
		return Issue{}, fmt.Errorf("datasources: broker: %w", err)
	}
	metrics.DataCredentialsIssued.WithLabelValues(src.Type, use.AuthMode).Inc()
	return c, nil
}

func (b *Broker) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// service reads the source's service account from the secrets store: the read
// reference in read mode, the read-write one (or the read one when there is
// none) in read_write mode. The vault value is a JSON object with username
// and password, access_key_id and secret_access_key, or token; any other
// value is the password or token itself.
func (b *Broker) service(ctx context.Context, src Source, mode, upn string, c *Issue) error {
	if src.Type == "s3" && src.Config.RoleARN != "" {
		return b.role(ctx, src, mode, upn, c)
	}
	return b.vaultValue(ctx, src, mode, c)
}

// vaultValue reads the service account's secret into c.
func (b *Broker) vaultValue(ctx context.Context, src Source, mode string, c *Issue) error {
	ref := src.Secrets.Read
	if mode == "read_write" && src.Secrets.ReadWrite != "" {
		ref = src.Secrets.ReadWrite
	}
	if ref == "" || b.Vault == nil {
		return &Problem{Code: "not_available", Message: src.Name + " has no service account in the secrets store. Ask its owner to set one."}
	}
	value, err := b.Vault.Secret(ctx, ref)
	if err != nil {
		slog.WarnContext(ctx, "a data source's service account was not read", "event", "data.secret_failed", "source", src.Slug, "error", err.Error())
		if errors.Is(err, secrets.ErrNoSecret) {
			return &Problem{Code: "not_available", Message: src.Name + "'s service account is missing from the secrets store. Ask its owner to check it."}
		}
		return &Problem{Code: "not_available", Message: "The secrets store did not give Iglu " + src.Name + "'s service account. Try again in a few minutes."}
	}
	var v struct {
		Username        string `json:"username"`
		Password        string `json:"password"`
		Token           string `json:"token"`
		AccessKeyID     string `json:"access_key_id"`
		SecretAccessKey string `json:"secret_access_key"`
	}
	if strings.HasPrefix(strings.TrimSpace(value), "{") && json.Unmarshal([]byte(value), &v) == nil {
		c.Username, c.Password, c.Token, c.AccessKeyID, c.SecretKey = v.Username, v.Password, v.Token, v.AccessKeyID, v.SecretAccessKey
		return nil
	}
	if src.Type == "http_api" {
		c.Token = value
	} else {
		c.Password = value
	}
	return nil
}

// role hands out temporary credentials for the source's S3 role, named
// after the owner so the store's own logs show the person (spec §8.6). The
// caller is the source's service account when it has one, else Iglu's own
// key.
func (b *Broker) role(ctx context.Context, src Source, mode, upn string, c *Issue) error {
	caller := b.AWS
	if src.Secrets.Read != "" {
		var own Issue
		if err := b.vaultValue(ctx, src, mode, &own); err != nil {
			return err
		}
		caller = AWSKeys{AccessKeyID: own.AccessKeyID, SecretAccessKey: own.SecretKey}
	}
	if caller.AccessKeyID == "" || caller.SecretAccessKey == "" || b.Roles == nil {
		return &Problem{Code: "not_available", Message: "Iglu has no AWS key to assume " + src.Name + "'s role with. Ask a platform admin to set one."}
	}
	t, err := b.Roles.AssumeRole(ctx, src, caller, upn, mode)
	if err != nil {
		return &Problem{Code: "not_available", Message: src.Name + "'s role refused Iglu (" + err.Error() + "). Ask its owner to check the role's trust policy."}
	}
	c.AccessKeyID, c.SecretKey, c.SessionToken, c.Expires = t.AccessKeyID, t.SecretAccessKey, t.SessionToken, t.Expires
	return nil
}

// entra hands out an access token for the source's resource that acts as
// the owner (spec §8.2): the downstream system sees the real person.
func (b *Broker) entra(ctx context.Context, owner string, src Source, c *Issue) error {
	scope := EntraScope(src)
	if scope == "" || b.Tokens == nil {
		return &Problem{Code: "not_available", Message: src.Name + " has no Entra scope set. Ask its owner to set one."}
	}
	token, expires, err := b.Tokens.ResourceToken(ctx, owner, scope)
	switch {
	case errors.Is(err, ErrNoEntra):
		return &Problem{Code: "no_credential", Message: "Sign in to Iglu with Microsoft again, so Iglu can get a token for " + src.Name + "."}
	case err != nil:
		return &Problem{Code: "not_available", Message: "Microsoft gave no token for " + src.Name + ". An admin may need to grant Iglu's app access to it."}
	}
	c.Token, c.Expires = token, expires
	return nil
}

// Service returns src's read service credential for Test connection's
// signed-in check (spec §8.1). It goes no further than the server and is
// not an issuance, so nothing is recorded but the test itself.
func (b *Broker) Service(ctx context.Context, src Source) (Issue, error) {
	c := Issue{Source: src.Slug, Type: src.Type, Mode: "read", AuthMode: "service"}
	err := b.service(ctx, src, "read", "iglu-connection-test", &c)
	return c, err
}
