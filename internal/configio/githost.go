package configio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	gitobject "github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	gitclient "github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
)

// maxRepo is the most a repository's newest commit may hold, packed or not:
// it is read into memory. Tests lower it.
var maxRepo int64 = 256 << 20

// Git reads and writes repositories over HTTPS, with go-git: the server's
// image has no git to run (spec §3).
type Git struct{}

// NewGit is Git over client. go-git keeps its clients for the whole process.
func NewGit(client *http.Client) *Git {
	c := *client
	c.Transport = capped{c.Transport}
	c.Timeout = 2 * time.Minute
	// A redirect could take the token elsewhere.
	gitclient.InstallProtocol("https", githttp.NewClientWithOptions(&c, &githttp.ClientOptions{RedirectPolicy: githttp.NoFollowRedirects}))
	// Azure DevOps asks for multi_ack, which go-git supports only as far as a
	// fresh clone, and this makes no other:
	// https://github.com/go-git/go-git/blob/v5.19.5/_examples/azure_devops/main.go
	transport.UnsupportedCapabilities = []capability.Capability{capability.ThinPack}
	return &Git{}
}

// capped stops reading a response at maxRepo.
type capped struct{ http.RoundTripper }

func (c capped) RoundTrip(r *http.Request) (*http.Response, error) {
	base := c.RoundTripper
	if base == nil {
		base = http.DefaultTransport
	}
	res, err := base.RoundTrip(r)
	if err == nil {
		res.Body = http.MaxBytesReader(nil, res.Body, maxRepo)
	}
	return res, err
}

var errTooLarge = &Problem{"The repository's newest commit is larger than 256 MB. Give Iglu's configuration a repository of its own."}

// bounded is memory that refuses more than maxRepo of objects, before it
// holds them: a small pack can unfold to a very large file.
type bounded struct {
	*memory.Storage
	left int64
}

// LazyWriter has go-git ask before it writes an object (its parser looks for
// this method).
func (b *bounded) LazyWriter() (io.WriteCloser, func(plumbing.ObjectType, int64) error, error) {
	w := &lazyObject{store: b}
	return w, func(t plumbing.ObjectType, size int64) error {
		if b.left -= size; b.left < 0 {
			return errTooLarge
		}
		w.SetType(t)
		w.SetSize(size)
		return nil
	}, nil
}

// SetEncodedObject counts the objects a delta unfolded to.
func (b *bounded) SetEncodedObject(o plumbing.EncodedObject) (plumbing.Hash, error) {
	if b.left -= o.Size(); b.left < 0 {
		return plumbing.ZeroHash, errTooLarge
	}
	return b.Storage.SetEncodedObject(o)
}

// lazyObject is an object LazyWriter hands out, kept once it is written.
type lazyObject struct {
	plumbing.MemoryObject
	store *bounded
}

func (o *lazyObject) Close() error {
	_, err := o.store.Storage.SetEncodedObject(&o.MemoryObject)
	return err
}

// Open fetches the branch's newest commit.
func (*Git) Open(ctx context.Context, repo GitRepo) (GitBranch, error) {
	b := &gitBranch{repo: repo, auth: &githttp.BasicAuth{Username: "x-access-token", Password: repo.Token},
		ref: plumbing.NewBranchReferenceName(repo.Branch), store: &bounded{Storage: memory.NewStorage(), left: maxRepo}, files: map[string][]byte{}}
	r, err := git.Init(b.store, nil)
	if err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	spec := gitconfig.RefSpec("+" + b.ref + ":" + b.ref)
	if b.remote, err = r.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{repo.URL}, Fetch: []gitconfig.RefSpec{spec}}); err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	err = b.remote.FetchContext(ctx, &git.FetchOptions{RemoteName: "origin", RefSpecs: []gitconfig.RefSpec{spec}, Depth: 1, Auth: b.auth, Tags: git.NoTags})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return b, nil // Iglu's commit is its first
	}
	if err != nil {
		return nil, gitProblem(err, repo)
	}
	head, err := r.Reference(b.ref, true)
	if err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	commit, err := r.CommitObject(head.Hash())
	if err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	b.head = head.Hash()
	if b.tree, err = commit.Tree(); err != nil {
		return nil, fmt.Errorf("configio: git: %w", err)
	}
	return b, b.read()
}

type gitBranch struct {
	repo   GitRepo
	auth   *githttp.BasicAuth
	ref    plumbing.ReferenceName
	store  *bounded
	remote *git.Remote
	head   plumbing.Hash
	tree   *gitobject.Tree // nil before the first commit
	files  map[string][]byte
}

func (b *gitBranch) Head() string {
	if b.head.IsZero() {
		return ""
	}
	return b.head.String()
}

func (b *gitBranch) Files() map[string][]byte { return b.files }

// read loads the files a bundle could hold, passing over links and
// submodules.
func (b *gitBranch) read() error {
	for _, entry := range b.tree.Entries {
		if entry.Mode != filemode.Dir || folders[entry.Name] == "" {
			continue
		}
		folder, err := b.tree.Tree(entry.Name)
		if err != nil {
			return fmt.Errorf("configio: git: %w", err)
		}
		err = folder.Files().ForEach(func(f *gitobject.File) error {
			path := entry.Name + "/" + f.Name
			if kindOf(path) == "" || f.Mode != filemode.Regular && f.Mode != filemode.Executable {
				return nil
			}
			if f.Size > maxFileSize || len(b.files) >= maxFiles {
				return &Problem{fmt.Sprintf("The repository holds more than Iglu reads: %s is too large, or there are too many files.", path)}
			}
			body, err := f.Contents()
			b.files[path] = []byte(body)
			return err
		})
		var p *Problem
		if errors.As(err, &p) {
			return p
		}
		if err != nil {
			return fmt.Errorf("configio: git: %w", err)
		}
	}
	return nil
}

// Commit is the interface's: it writes the objects, then pushes the branch.
func (b *gitBranch) Commit(ctx context.Context, message string, files map[string][]byte) (string, error) {
	tree, err := b.write(b.tree, files)
	if err != nil {
		return "", fmt.Errorf("configio: git: %w", err)
	}
	iglu := gitobject.Signature{Name: "Iglu", Email: "iglu@iglu.invalid", When: time.Now().UTC()}
	commit := &gitobject.Commit{Author: iglu, Committer: iglu, Message: message, TreeHash: tree}
	if !b.head.IsZero() {
		commit.ParentHashes = []plumbing.Hash{b.head}
	}
	hash, err := b.put(commit)
	if err != nil {
		return "", fmt.Errorf("configio: git: %w", err)
	}
	if err := b.store.SetReference(plumbing.NewHashReference(b.ref, hash)); err != nil {
		return "", fmt.Errorf("configio: git: %w", err)
	}
	if err := b.remote.PushContext(ctx, &git.PushOptions{RemoteName: "origin", RefSpecs: []gitconfig.RefSpec{gitconfig.RefSpec(b.ref + ":" + b.ref)}, Auth: b.auth}); err != nil {
		return "", gitProblem(err, b.repo)
	}
	b.head = hash
	if b.tree, err = gitobject.GetTree(b.store, tree); err != nil {
		return "", fmt.Errorf("configio: git: %w", err)
	}
	for path, body := range files {
		if body == nil {
			delete(b.files, path)
		} else if kindOf(path) != "" {
			b.files[path] = body
		}
	}
	return hash.String(), nil
}

// write is base with files written into it, as a tree of its own.
func (b *gitBranch) write(base *gitobject.Tree, files map[string][]byte) (plumbing.Hash, error) {
	entries := map[string]gitobject.TreeEntry{}
	if base != nil {
		for _, e := range base.Entries {
			entries[e.Name] = e
		}
	}
	nested := map[string]map[string][]byte{}
	for path, body := range files {
		name, rest, deeper := strings.Cut(path, "/")
		switch {
		case deeper:
			if nested[name] == nil {
				nested[name] = map[string][]byte{}
			}
			nested[name][rest] = body
		case body == nil:
			delete(entries, name)
		default:
			blob := &plumbing.MemoryObject{}
			blob.SetType(plumbing.BlobObject)
			_, _ = blob.Write(body)
			hash, err := b.store.SetEncodedObject(blob)
			if err != nil {
				return hash, err
			}
			entries[name] = gitobject.TreeEntry{Name: name, Mode: filemode.Regular, Hash: hash}
		}
	}
	for name, inside := range nested {
		var sub *gitobject.Tree
		if e, ok := entries[name]; ok && e.Mode == filemode.Dir {
			var err error
			if sub, err = gitobject.GetTree(b.store, e.Hash); err != nil {
				return plumbing.ZeroHash, err
			}
		}
		hash, err := b.write(sub, inside)
		if err != nil {
			return hash, err
		}
		if t, err := gitobject.GetTree(b.store, hash); err != nil {
			return hash, err
		} else if len(t.Entries) == 0 {
			delete(entries, name) // git keeps no empty folder
			continue
		}
		entries[name] = gitobject.TreeEntry{Name: name, Mode: filemode.Dir, Hash: hash}
	}
	tree := &gitobject.Tree{Entries: slices.Collect(maps.Values(entries))}
	slices.SortFunc(tree.Entries, func(a, b gitobject.TreeEntry) int { return strings.Compare(sortName(a), sortName(b)) })
	return b.put(tree)
}

// sortName is how git orders a tree: a folder as if its name ended in "/".
func sortName(e gitobject.TreeEntry) string {
	if e.Mode == filemode.Dir {
		return e.Name + "/"
	}
	return e.Name
}

func (b *gitBranch) put(o interface {
	Encode(plumbing.EncodedObject) error
}) (plumbing.Hash, error) {
	obj := &plumbing.MemoryObject{}
	if err := o.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return b.store.SetEncodedObject(obj)
}

// gitProblem puts a failure an admin can act on in words.
func gitProblem(err error, repo GitRepo) error {
	var missing git.NoMatchingRefSpecError
	var other *plumbing.UnexpectedError
	var status *githttp.Err
	var p *Problem
	switch {
	case errors.As(err, &p):
		return p
	case strings.Contains(err.Error(), "non-fast-forward"):
		return ErrGitMoved
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return &Problem{"The repository refused Iglu's token. Check that the token is current and may read and write the repository."}
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return &Problem{"There is no such repository, or Iglu's token may not see it."}
	case errors.As(err, &missing):
		return &Problem{fmt.Sprintf("The repository has no branch %q. Create it first.", repo.Branch)}
	case strings.Contains(err.Error(), "command error on"):
		return &Problem{fmt.Sprintf("The repository refused Iglu's commit. Let the token's account push to %s, past the rules that protect it. It said: %.200v", repo.Branch, err)}
	case errors.As(err, &other) && errors.As(other.Err, &status):
		// Not its page: the address is an admin's to choose, and any page there
		// would come out here.
		return &Problem{"The repository's server answered " + status.Response.Status + ". Check its address."}
	}
	return &Problem{fmt.Sprintf("Iglu could not reach the repository: %.300s", strings.ReplaceAll(err.Error(), "\n", " "))}
}
