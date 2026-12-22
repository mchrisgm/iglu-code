package configio

import (
	"context"
	"fmt"
	"maps"
	"sync"
)

// MockGit is a git host in memory, for mock mode and tests (spec §30).
type MockGit struct {
	// Edit is what someone else changes in a repository right after Iglu's
	// first commit there; nil for nobody.
	Edit func(files map[string][]byte)

	mu       sync.Mutex
	branches map[string]*mockBranch
}

type mockBranch struct {
	host    *MockGit
	name    string
	head    string
	files   map[string][]byte
	message string
}

// Open is a copy of the branch, which is empty until something is committed.
func (m *MockGit) Open(_ context.Context, repo GitRepo) (GitBranch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	name := repo.URL + " " + repo.Branch
	out := &mockBranch{host: m, name: name, files: map[string][]byte{}}
	if b := m.branches[name]; b != nil {
		out.head = b.head
		maps.Copy(out.files, b.files)
	}
	return out, nil
}

func (b *mockBranch) Head() string             { return b.head }
func (b *mockBranch) Files() map[string][]byte { return b.files }

func (b *mockBranch) Commit(_ context.Context, message string, files map[string][]byte) (string, error) {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	now := b.host.branches[b.name]
	if now != nil && now.head != b.head {
		return "", ErrGitMoved
	}
	for path, body := range files {
		if body == nil {
			delete(b.files, path)
		} else {
			b.files[path] = body
		}
	}
	b.message, b.head = message, commitID(b.head, message, b.files)
	kept := &mockBranch{head: b.head, files: maps.Clone(b.files), message: message}
	if now == nil && b.host.Edit != nil {
		b.host.Edit(kept.files)
		kept.head = commitID(b.head, "Edit", kept.files)
	}
	if b.host.branches == nil {
		b.host.branches = map[string]*mockBranch{}
	}
	b.host.branches[b.name] = kept
	return b.head, nil
}

func commitID(parent, message string, files map[string][]byte) string {
	return digest(fmt.Appendf(nil, "%s %s %v", parent, message, files))[:40]
}
