package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// builtins are the built-in starters' files, one folder per starter ref
// (spec §10.1), with {{name}} placeholders the agent fills.
//
//go:embed all:starters
var builtins embed.FS

// BuiltinArchive is built-in starter ref as a gzipped tar, or an error
// when there is no such starter.
func BuiltinArchive(ref string) ([]byte, error) {
	sub, err := fs.Sub(builtins, path.Join("starters", ref))
	if err != nil || !fs.ValidPath(ref) {
		return nil, fmt.Errorf("projects: no built-in starter %q", ref)
	}
	if _, err := fs.Stat(sub, "."); err != nil {
		return nil, fmt.Errorf("projects: no built-in starter %q", ref)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if d.IsDir() {
			return tw.WriteHeader(&tar.Header{Name: p + "/", Mode: 0o755, Typeflag: tar.TypeDir})
		}
		body, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: p, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err = tw.Write(body)
		return err
	})
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = zw.Close()
	}
	return buf.Bytes(), err
}

// AddFiles is archive with files added, but for any the starter already has:
// the starter's own wins.
func AddFiles(archive []byte, files map[string]string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("projects: read starter: %w", err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	held := map[string]bool{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("projects: read starter: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader { // git archive's commit id, not a file
			continue
		}
		held[path.Clean(h.Name)] = true
		h.Format = tar.FormatUnknown
		if err := tw.WriteHeader(h); err != nil {
			return nil, fmt.Errorf("projects: copy starter: %w", err)
		}
		// Bounded: the archive was checked against the starter limits.
		if _, err := io.CopyN(tw, tr, h.Size); err != nil {
			return nil, fmt.Errorf("projects: copy starter: %w", err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if held[name] {
			continue
		}
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			return nil, fmt.Errorf("projects: add to starter: %w", err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			return nil, fmt.Errorf("projects: add to starter: %w", err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		return nil, fmt.Errorf("projects: write starter: %w", err)
	}
	return buf.Bytes(), nil
}

// Owed is the initial commit an igloo's project still owes its new
// repository (spec §10.1), and what the agent needs to make it.
type Owed struct {
	ProjectID, Provider, Repo, Branch string
	TemplateID, Source, Ref           string
	// Values fill the starter's placeholders: project, repo, package (the
	// repository's name as a Python package), owner_name, owner_email and
	// year.
	Values                  map[string]string
	AuthorName, AuthorEmail string
	Message                 string
}

// OwedStarter is the initial commit the igloo's project still owes, if
// any: its setup's commit step is pending or failed.
func (s *Service) OwedStarter(ctx context.Context, iglooID string) (Owed, bool, error) {
	id, ok := pgUUID(iglooID)
	if !ok {
		return Owed{}, false, nil
	}
	r, err := store.New(s.pool).OwedStarter(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Owed{}, false, nil
	}
	if err != nil {
		return Owed{}, false, fmt.Errorf("projects: owed starter: %w", err)
	}
	repo := path.Base(r.FullName)
	pkg, _ := naming.Render("{name|snake}", naming.Vars{Name: repo})
	email := r.AuthorEmail
	if email == "" {
		// shortcut: a person with no email in their profile commits as
		// <id>@users.iglu.invalid; real addresses arrive with every sign-in
		// that gives one.
		email = r.OwnerID.String() + "@users.iglu.invalid"
	}
	return Owed{
		ProjectID: r.ProjectID.String(), Provider: r.Provider, Repo: r.FullName, Branch: r.DefaultBranch,
		TemplateID: r.TemplateID, Source: r.TemplateSource, Ref: r.TemplateRef,
		Values: map[string]string{"project": r.ProjectName, "repo": repo, "package": pkg, "owner_name": r.AuthorName,
			"owner_email": r.AuthorEmail, "year": strconv.Itoa(time.Now().Year())},
		AuthorName: r.AuthorName, AuthorEmail: email, Message: "Start from the " + r.TemplateName + " starter",
	}, true, nil
}

// StarterArchive is the owed starter's files as a gzipped tar.
func (s *Service) StarterArchive(ctx context.Context, o Owed) ([]byte, error) {
	switch {
	case o.Source == "builtin":
		return BuiltinArchive(o.Ref)
	case o.Source == "upload" && s.Archives != nil:
		return s.Archives.Open(ctx, o.Ref)
	}
	return nil, fmt.Errorf("projects: starter %s has no files Iglu holds", o.TemplateID)
}

// SetCommitStep records how the initial commit went.
func (s *Service) SetCommitStep(ctx context.Context, projectID, step, problem string) error {
	pid, ok := pgUUID(projectID)
	if !ok {
		return errNoProject
	}
	return store.New(s.pool).SetProjectCommitStep(ctx, store.SetProjectCommitStepParams{ProjectID: pid, CommitStep: step, Problem: problem})
}
