package queue

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	lockPollInterval = 1 * time.Second
	lockTimeout      = 30 * time.Second
)

// GitCommitter is the only code path that runs git commands in the queue worker.
// gitMu serializes all git calls — concurrent invocations are impossible by construction.
// The single-goroutine CentralQueue provides the primary serialization; the mutex guards
// against any future parallel paths (e.g. the remote-sync goroutine in F7.5).
//
// Forbidden operations are simply absent from this type — reset, checkout, clean,
// force-push, and rebase are never called here.
type GitCommitter struct {
	repoPath string
	gitMu    sync.Mutex
}

func NewGitCommitter(repoPath string) *GitCommitter {
	return &GitCommitter{repoPath: repoPath}
}

// Commit stages the given files and creates a commit, returning the full commit hash.
// Returns ("", nil) if files is empty or if there is nothing to commit.
// Waits up to 30s for .git/index.lock to clear before aborting.
func (g *GitCommitter) Commit(files []string, message string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}

	g.gitMu.Lock()
	defer g.gitMu.Unlock()

	if err := g.awaitLockClear(); err != nil {
		return "", err
	}

	addArgs := append([]string{"add", "--"}, files...)
	if out, err := g.run(addArgs...); err != nil {
		return "", fmt.Errorf("git add: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	out, err := g.run("commit", "-m", message)
	if err != nil {
		if strings.Contains(string(out), "nothing to commit") {
			return "", nil
		}
		return "", fmt.Errorf("git commit: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	hashOut, err := g.run("rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	return strings.TrimSpace(string(hashOut)), nil
}

// CommitMessage builds the standard pipeline commit message.
// Format: "pipeline: <operation> [<entryID[:8]>]"
func CommitMessage(op Operation, entryID string) string {
	short := entryID
	if len(short) > 8 {
		short = short[:8]
	}
	return fmt.Sprintf("pipeline: %s [%s]", op, short)
}

// awaitLockClear waits until .git/index.lock disappears or lockTimeout elapses.
// Never removes the lock file — that belongs to whoever holds it.
func (g *GitCommitter) awaitLockClear() error {
	lockPath := filepath.Join(g.repoPath, ".git", "index.lock")
	deadline := time.Now().Add(lockTimeout)
	for {
		if _, err := os.Stat(lockPath); os.IsNotExist(err) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("git: index.lock held for >%s — aborting commit", lockTimeout)
		}
		log.Printf("queue: git index.lock present — retrying in %s", lockPollInterval)
		time.Sleep(lockPollInterval)
	}
}

// CommitAt is like Commit but runs the git operations in the given directory.
// Used for worktree commits where the working tree is not the main repo root.
// The index.lock check is skipped — the worktree has its own index, and any
// lock contention surfaces as a git error, which triggers the normal retry path.
func (g *GitCommitter) CommitAt(repoPath string, files []string, message string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}

	g.gitMu.Lock()
	defer g.gitMu.Unlock()

	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoPath
		return cmd.CombinedOutput()
	}

	addArgs := append([]string{"add", "--"}, files...)
	if out, err := run(addArgs...); err != nil {
		return "", fmt.Errorf("git add: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	out, err := run("commit", "-m", message)
	if err != nil {
		if strings.Contains(string(out), "nothing to commit") {
			return "", nil
		}
		return "", fmt.Errorf("git commit: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	hashOut, err := run("rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	return strings.TrimSpace(string(hashOut)), nil
}

func (g *GitCommitter) run(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = g.repoPath
	return cmd.CombinedOutput()
}
