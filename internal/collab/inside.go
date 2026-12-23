package collab

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// FilesApp is a guest's read-only look at the owner's files, on Iglu's own
// page. It stands in for RStudio, which only one person can use.
const FilesApp = "files"

// Host is the collaboration server that the editors in an igloo share
// through (collab.server_url), with the key it checks people's passes with
// (IGLU_COLLAB_KEY). An empty URL means there is none.
type Host struct {
	URL string
	Key []byte
}

// inside is what ig's settings say of what may be opened in it.
type inside struct {
	Network  string `json:"network.network_mode"`
	Terminal bool   `json:"features.terminal"`
}

// apps are what g may open in x's igloo, the igloo's default first.
func (s *Service) apps(x Session, g Guest, host Host) []string {
	var set inside
	_ = json.Unmarshal(x.Igloo.SettingsJson, &set) // without settings an igloo has no network and no terminal
	out := []string{}
	own := workspace.OwnApps(x.Igloo) // else its agent starts no editor for them, nor tells what is a link
	for _, app := range workspace.AppsOf(x.Igloo) {
		switch app {
		case "vscode":
			// With no network access an igloo reaches no collaboration server (spec §7.5).
			if host.URL != "" && set.Network != "none" && set.Network != "" && own {
				out = append(out, app)
			}
		case "jupyterlab":
			if own {
				out = append(out, app)
			}
		case "desktop":
			out = append(out, app)
		}
	}
	if !slices.Contains(out, "desktop") { // a Windows igloo is only its desktop
		out = append(out, FilesApp)
		if x.Terminal(g) && set.Terminal && own {
			out = append(out, "terminal")
		}
	}
	return out
}

// Apps are what g may open in x's igloo once they are in it.
func (s *Service) Apps(x Session, g Guest) ([]string, error) {
	host, err := s.Host()
	return s.apps(x, g, host), err
}

// Inside is what an igloo's agent is told of the people who work in it beside
// its owner: a session's guests, and support staff with the workspace open.
func (s *Service) Inside(ctx context.Context, igloo pgtype.UUID) (agentapi.Collab, error) {
	out := agentapi.Collab{People: []agentapi.CollabPerson{}}
	staff, err := store.New(s.pool).SupportInside(ctx, store.SupportInsideParams{IglooID: igloo, Now: at(s.Now())})
	if err != nil {
		return out, fmt.Errorf("collab: support staff: %w", err)
	}
	for _, p := range staff {
		apps := workspace.AppsOf(store.Igloo{AppsJson: p.AppsJson})
		out.People = append(out.People, agentapi.CollabPerson{ID: p.UserID.String(), Name: p.DisplayName, Role: agentapi.CollabSupport,
			Editor: slices.Contains(apps, "vscode"), Terminal: slices.Contains(apps, "terminal")})
	}
	x, err := s.Of(ctx, igloo)
	if err != nil || x == nil {
		return out, err
	}
	host, err := s.Host()
	if err != nil {
		return out, err
	}
	shares := false
	for _, g := range x.Guests {
		if !g.Here() || slices.ContainsFunc(out.People, func(p agentapi.CollabPerson) bool { return p.ID == g.UserID }) {
			continue
		}
		apps := s.apps(*x, g, host)
		p := agentapi.CollabPerson{ID: g.UserID, Name: g.Name, Role: g.Role, Editor: slices.Contains(apps, "vscode"), Terminal: slices.Contains(apps, "terminal")}
		if p.Editor {
			shares = true
			if p.Token, err = host.pass(g.UserID, g.Name, g.Role, g.EndsAt); err != nil {
				return out, err
			}
		}
		if p.Editor || p.Terminal {
			out.People = append(out.People, p)
		}
	}
	if !shares {
		return out, nil
	}
	out.Server = host.URL
	if out.Hidden, err = s.Hidden(); err != nil {
		return out, err
	}
	out.Token, err = host.pass(x.Igloo.OwnerID.String(), x.Owner, "owner", x.EndsAt)
	return out, err
}

// pass is what the collaboration server knows someone by. Their role is in the
// email field, which reaches the others in the room as the server read it. The
// same person gets the same pass each time, so the agent sees no change.
func (h Host) pass(id, name, role string, until time.Time) (string, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: h.Key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return "", fmt.Errorf("collab: the collaboration server's key: %w", err)
	}
	out, err := jwt.Signed(signer).Claims(struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Provider string `json:"authProvider"`
		Until    int64  `json:"exp"`
	}{id, name, role, "Iglu", until.Unix()}).Serialize()
	if err != nil {
		return "", fmt.Errorf("collab: the collaboration server's key: %w", err)
	}
	return out, nil
}
