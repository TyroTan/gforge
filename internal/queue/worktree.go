package queue

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// ErrMaxTenantsExceeded is returned by WorktreeRegistry.Get when the tenant limit
// would be exceeded. Callers (HTTP handler) should translate this to 503.
var ErrMaxTenantsExceeded = fmt.Errorf("queue: max tenants reached")

// WorktreeInfo holds the resolved state of a user's git worktree.
type WorktreeInfo struct {
	UserID     string
	BranchName string
	Path       string
}

// WorktreeRegistry manages per-user git worktrees.
// Each user gets an isolated working directory on a dedicated branch.
// git worktree add is always used — never git checkout — to guarantee
// concurrent isolation between tenant branches.
type WorktreeRegistry struct {
	repoPath   string
	baseDir    string // root directory for all worktree subdirectories
	maxTenants int    // 0 = unlimited (dev mode)
	mu         sync.Mutex
	entries    map[string]WorktreeInfo // userID → info
}

// NewWorktreeRegistry creates a registry.
// repoPath is the main git repository root.
// baseDir is where per-user worktree directories are created
// (e.g. filepath.Join(repoPath, ".worktrees")).
// maxTenants <= 0 means unlimited.
func NewWorktreeRegistry(repoPath, baseDir string, maxTenants int) *WorktreeRegistry {
	return &WorktreeRegistry{
		repoPath:   repoPath,
		baseDir:    baseDir,
		maxTenants: maxTenants,
		entries:    make(map[string]WorktreeInfo),
	}
}

// TenantBranchName returns the canonical git branch name for a user.
func TenantBranchName(userID string) string {
	return "axon_tenant_" + sanitizeUserID(userID)
}

// Get returns the WorktreeInfo for userID, creating the worktree if it does not
// already exist. Returns ErrMaxTenantsExceeded if the tenant limit would be exceeded.
// Safe to call from any goroutine.
func (r *WorktreeRegistry) Get(_ context.Context, userID string) (WorktreeInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if info, ok := r.entries[userID]; ok {
		return info, nil
	}

	if r.maxTenants > 0 && len(r.entries) >= r.maxTenants {
		return WorktreeInfo{}, ErrMaxTenantsExceeded
	}

	branch := TenantBranchName(userID)
	path := filepath.Join(r.baseDir, branch)

	if err := r.ensureWorktree(path, branch); err != nil {
		return WorktreeInfo{}, fmt.Errorf("queue: worktree get %q: %w", userID, err)
	}

	info := WorktreeInfo{UserID: userID, BranchName: branch, Path: path}
	r.entries[userID] = info
	return info, nil
}

// Remove removes a user's worktree from disk and deregisters it.
// No-op if the user has no registered worktree.
func (r *WorktreeRegistry) Remove(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	info, ok := r.entries[userID]
	if !ok {
		return nil
	}
	if err := r.run("worktree", "remove", "--force", info.Path); err != nil {
		return fmt.Errorf("queue: worktree remove %q: %w", userID, err)
	}
	delete(r.entries, userID)
	return nil
}

// Recover re-registers worktrees that already exist on disk from a previous
// process run. Called once on startup before drainStore.
func (r *WorktreeRegistry) Recover() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	out, err := r.runOutput("worktree", "list", "--porcelain")
	if err != nil {
		return fmt.Errorf("queue: worktree list: %w", err)
	}

	var currentPath string
	for _, raw := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "worktree "):
			currentPath = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch refs/heads/axon_tenant_"):
			branch := strings.TrimPrefix(line, "branch refs/heads/")
			userID := strings.TrimPrefix(branch, "axon_tenant_")
			if userID != "" && currentPath != "" && currentPath != r.repoPath {
				r.entries[userID] = WorktreeInfo{
					UserID:     userID,
					BranchName: branch,
					Path:       currentPath,
				}
			}
			currentPath = ""
		}
	}
	return nil
}

// ensureWorktree creates the git worktree at path on branch if it does not
// already exist on disk. Tries to reuse an existing branch first; falls back
// to creating a new branch with -b.
func (r *WorktreeRegistry) ensureWorktree(path, branch string) error {
	if _, err := os.Stat(path); err == nil {
		return nil // directory already exists — left from a prior run
	}

	if err := os.MkdirAll(r.baseDir, 0o755); err != nil {
		return fmt.Errorf("mkdir baseDir: %w", err)
	}

	// Try to attach to an existing branch first.
	if err := r.run("worktree", "add", path, branch); err != nil {
		// Branch does not exist — create it.
		if err2 := r.run("worktree", "add", "-b", branch, path); err2 != nil {
			return fmt.Errorf("worktree add: %w (new-branch also failed: %v)", err, err2)
		}
	}
	return nil
}

func (r *WorktreeRegistry) run(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.repoPath
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (r *WorktreeRegistry) runOutput(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.repoPath
	return cmd.Output()
}

// sanitizeUserID replaces characters that are unsafe in git branch names with '_'.
func sanitizeUserID(id string) string {
	var b strings.Builder
	for _, c := range id {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}
