package groups

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// account gives a person a sign-in account that holds the given provider groups.
func account(t *testing.T, pool *pgxpool.Pool, user, provider string, groups ...string) {
	t.Helper()
	ctx := context.Background()
	subject := provider + "-" + user
	if _, err := pool.Exec(ctx, `INSERT INTO identities (provider, subject, user_id, login) VALUES ($1, $2, $3, $2)`, provider, subject, user); err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if _, err := pool.Exec(ctx, `INSERT INTO external_groups (provider, subject, group_id, name) VALUES ($1, $2, $3, '')`, provider, subject, g); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	entraQuants = "aaaaaaaa-1111-4111-8111-111111111111"
	entraOther  = "22222222-2222-4222-8222-222222222222"
)

// label says how a member belongs, in one string.
func label(m Member) string {
	var parts []string
	if m.Direct {
		parts = append(parts, "direct")
	}
	for _, l := range m.Via {
		parts = append(parts, "via "+l.Provider+" "+l.Name)
	}
	for _, g := range m.Inherited {
		parts = append(parts, "from "+g.Name)
	}
	return m.User.Name + ": " + strings.Join(parts, ", ")
}

func labels(t *testing.T, s *Service, group string) []string {
	t.Helper()
	members, err := s.Members(context.Background(), group)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, m := range members {
		out = append(out, label(m))
	}
	return out
}

func TestMembersAreDirectLinkedOrInherited(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga := person(t, pool, "Olga Owner")
	ann, ben, cat, dan := person(t, pool, "Ann"), person(t, pool, "Ben"), person(t, pool, "Cat"), person(t, pool, "Dan")
	owner := []string{olga}
	tech := must(t)(s.Create(ctx, Draft{Name: "Technology", Owners: owner}))
	quants := must(t)(s.Create(ctx, Draft{Name: "Quant Developers", Owners: owner, Parents: []string{tech.ID}}))
	rates := must(t)(s.Create(ctx, Draft{Name: "Rates", Owners: owner, Parents: []string{quants.ID}}))
	risk := must(t)(s.Create(ctx, Draft{Name: "Risk", Owners: owner}))

	// Direct members, the same person twice counting once.
	if err := s.AddMembers(ctx, quants.ID, olga, []string{ann, ben, ann}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMembers(ctx, tech.ID, olga, []string{ann}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMembers(ctx, rates.ID, olga, []string{dan}, nil); err != nil {
		t.Fatal(err)
	}
	// Members through a linked Entra group and a linked GitHub team, while their account holds it.
	account(t, pool, cat, "microsoft", entraQuants, entraOther)
	account(t, pool, ben, "github", "4242")
	account(t, pool, dan, "github", "9999")
	for _, l := range []Link{
		{Provider: "microsoft", Ref: strings.ToUpper(entraQuants), Name: " Quants (Entra) "},
		{Provider: "github", Ref: "4242", Name: "firm/quants"},
	} {
		if err := s.AddLink(ctx, quants.ID, l); err != nil {
			t.Fatal(err)
		}
	}
	links, err := s.Links(ctx, quants.ID)
	if err != nil || len(links) != 2 || links[0] != (Link{Provider: "github", Ref: "4242", Name: "firm/quants"}) || links[1] != (Link{Provider: "microsoft", Ref: entraQuants, Name: "Quants (Entra)"}) {
		t.Fatalf("links = %+v (%v)", links, err)
	}

	if got, want := labels(t, s, quants.ID), []string{
		"Ann: direct",
		"Ben: direct, via github firm/quants",
		"Cat: via microsoft Quants (Entra)",
		"Dan: from Rates",
	}; !slices.Equal(got, want) {
		t.Errorf("Quant Developers = %q, want %q", got, want)
	}
	// A parent holds its own members and everyone below, each said once per group they come from.
	if got, want := labels(t, s, tech.ID), []string{
		"Ann: direct, from Quant Developers",
		"Ben: from Quant Developers",
		"Cat: from Quant Developers",
		"Dan: from Rates",
	}; !slices.Equal(got, want) {
		t.Errorf("Technology = %q, want %q", got, want)
	}
	if got := labels(t, s, risk.ID); len(got) != 0 {
		t.Errorf("Risk = %q", got)
	}

	// A person's groups: where they belong themselves, and every group above.
	of := func(user string) []string {
		t.Helper()
		got, err := s.Of(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		return names(got)
	}
	if got, want := of(dan), []string{"Everyone", "Quant Developers", "Rates", "Technology"}; !slices.Equal(got, want) {
		t.Errorf("Dan's groups = %v, want %v", got, want)
	}
	if got, want := of(cat), []string{"Everyone", "Quant Developers", "Technology"}; !slices.Equal(got, want) {
		t.Errorf("Cat's groups = %v, want %v", got, want)
	}
	if got, want := of(olga), []string{"Everyone"}; !slices.Equal(got, want) {
		t.Errorf("Olga's groups = %v, want %v", got, want)
	}

	// An account that was switched off no longer carries its groups.
	if _, err := pool.Exec(ctx, `UPDATE identities SET status = 'disabled' WHERE user_id = $1`, cat); err != nil {
		t.Fatal(err)
	}
	if got := of(cat); !slices.Equal(got, []string{"Everyone"}) {
		t.Errorf("Cat's groups with her account off = %v", got)
	}
	if got := labels(t, s, quants.ID); slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "Cat") }) {
		t.Errorf("Cat is still listed: %q", got)
	}

	// Removing: a direct member goes; one who is there through a link stays until the link goes.
	if err := s.RemoveMember(ctx, quants.ID, ben); err != nil {
		t.Fatal(err)
	}
	if got := labels(t, s, quants.ID)[1]; got != "Ben: via github firm/quants" {
		t.Errorf("after removing Ben directly: %q", got)
	}
	if err := s.RemoveMember(ctx, quants.ID, ben); code(err) != "not_direct" {
		t.Errorf("removing a linked member = %v", err)
	}
	if err := s.RemoveLink(ctx, quants.ID, "github", "4242"); err != nil {
		t.Fatal(err)
	}
	if got := of(ben); !slices.Equal(got, []string{"Everyone"}) {
		t.Errorf("Ben's groups after the link went = %v", got)
	}
	if err := s.RemoveLink(ctx, quants.ID, "github", "4242"); code(err) != "not_found" {
		t.Errorf("removing a link twice = %v", err)
	}
	// Deleting a group takes its members and links along.
	if err := s.Delete(ctx, rates.ID); err != nil {
		t.Fatal(err)
	}
	if got := of(dan); !slices.Equal(got, []string{"Everyone"}) {
		t.Errorf("Dan's groups after Rates went = %v", got)
	}
}

func TestAMembershipCanEnd(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga, ann := person(t, pool, "Olga Owner"), person(t, pool, "Ann")
	g := must(t)(s.Create(ctx, Draft{Name: "Contractors", Owners: []string{olga}}))

	past, soon := time.Now().Add(-time.Minute), time.Now().Add(time.Hour).Truncate(time.Microsecond)
	if err := s.AddMembers(ctx, g.ID, olga, []string{ann}, &past); code(err) != "invalid" {
		t.Errorf("an end in the past = %v", err)
	}
	if err := s.AddMembers(ctx, g.ID, olga, []string{ann}, &soon); err != nil {
		t.Fatal(err)
	}
	members, err := s.Members(ctx, g.ID)
	if err != nil || len(members) != 1 || members[0].ExpiresAt == nil || !members[0].ExpiresAt.Equal(soon) || members[0].AddedBy != "Olga Owner" {
		t.Fatalf("members = %+v (%v)", members, err)
	}
	// Once the end has passed the person is no longer a member.
	if _, err := pool.Exec(ctx, `UPDATE group_members SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if got := labels(t, s, g.ID); len(got) != 0 {
		t.Errorf("after the end: %q", got)
	}
	if got, _ := s.Of(ctx, ann); len(got) != 1 {
		t.Errorf("Ann's groups after the end = %v", names(got))
	}
	// Adding them again replaces the old end: this time there is none.
	if err := s.AddMembers(ctx, g.ID, olga, []string{ann}, nil); err != nil {
		t.Fatal(err)
	}
	if members, _ := s.Members(ctx, g.ID); len(members) != 1 || members[0].ExpiresAt != nil {
		t.Errorf("re-added = %+v", members)
	}
}

func TestMembersAndLinksAreChecked(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga, ann := person(t, pool, "Olga Owner"), person(t, pool, "Ann")
	g := must(t)(s.Create(ctx, Draft{Name: "Quants", Owners: []string{olga}}))
	all, _ := s.List(ctx)
	everyone := all[0].ID
	const nobody = "00000000-0000-4000-8000-000000000000"

	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"no such group":            {s.AddMembers(ctx, nobody, olga, []string{ann}, nil), "not_found"},
		"a group id that is none":  {s.AddMembers(ctx, "quants", olga, []string{ann}, nil), "not_found"},
		"an unknown person":        {s.AddMembers(ctx, g.ID, olga, []string{ann, nobody}, nil), "unknown_member"},
		"a person id that is none": {s.AddMembers(ctx, g.ID, olga, []string{"ann"}, nil), "unknown_member"},
		"nobody to add":            {s.AddMembers(ctx, g.ID, olga, nil, nil), "invalid"},
		"too many at once":         {s.AddMembers(ctx, g.ID, olga, make([]string, 1001), nil), "invalid"},
		"into Everyone":            {s.AddMembers(ctx, everyone, olga, []string{ann}, nil), "builtin"},
		"a link on Everyone":       {s.AddLink(ctx, everyone, Link{Provider: "github", Ref: "1"}), "builtin"},
		"a link on no group":       {s.AddLink(ctx, nobody, Link{Provider: "github", Ref: "1"}), "not_found"},
		"an unknown provider":      {s.AddLink(ctx, g.ID, Link{Provider: "okta", Ref: "1"}), "invalid"},
		"an Entra name, not an id": {s.AddLink(ctx, g.ID, Link{Provider: "microsoft", Ref: "Quants"}), "invalid"},
		"a GitHub slug, not an id": {s.AddLink(ctx, g.ID, Link{Provider: "github", Ref: "firm/quants"}), "invalid"},
		"a GitHub id of zero":      {s.AddLink(ctx, g.ID, Link{Provider: "github", Ref: "0"}), "invalid"},
		"a GitHub id spelled 007":  {s.AddLink(ctx, g.ID, Link{Provider: "github", Ref: "007"}), "invalid"},
		"a link name too long":     {s.AddLink(ctx, g.ID, Link{Provider: "github", Ref: "7", Name: strings.Repeat("n", 201)}), "invalid"},
		"removing from no group":   {s.RemoveMember(ctx, nobody, ann), "not_found"},
		"removing a non-member":    {s.RemoveMember(ctx, g.ID, ann), "not_direct"},
		"removing no person":       {s.RemoveMember(ctx, g.ID, "ann"), "not_direct"},
		"unlinking on no group":    {s.RemoveLink(ctx, nobody, "github", "7"), "not_found"},
	} {
		if code(tc.err) != tc.want {
			t.Errorf("%s: %v, want %s", name, tc.err, tc.want)
		}
	}
	// Nothing was added along the way, not even the known person beside the unknown one.
	if got := labels(t, s, g.ID); len(got) != 0 {
		t.Errorf("members = %q", got)
	}
	if links, _ := s.Links(ctx, g.ID); len(links) != 0 {
		t.Errorf("links = %+v", links)
	}
	if _, err := s.Members(ctx, nobody); code(err) != "not_found" {
		t.Errorf("members of no group = %v", err)
	}
	if _, err := s.Links(ctx, "x"); code(err) != "not_found" {
		t.Errorf("links of no group = %v", err)
	}
	// Linking the same group again keeps one link and takes the new name.
	for _, name := range []string{"old", "new"} {
		if err := s.AddLink(ctx, g.ID, Link{Provider: "github", Ref: "7", Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	if links, _ := s.Links(ctx, g.ID); len(links) != 1 || links[0].Name != "new" {
		t.Errorf("links = %+v", links)
	}
	// Everyone holds every person, and says so without labels.
	if got := labels(t, s, everyone); !slices.Equal(got, []string{"Ann: ", "Olga Owner: "}) {
		t.Errorf("Everyone = %q", got)
	}
	// A person Iglu does not know has no groups.
	if _, err := s.Of(ctx, nobody); code(err) != "unknown_member" {
		t.Errorf("groups of nobody = %v", err)
	}
}
