package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// emptyTreeSHA is the well-known SHA of git's empty tree object.
const emptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

const worktreeRev = "WORKTREE"

func gitOutput(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}

	return stdout.Bytes(), nil
}

func resolveRepoRoot(ctx context.Context, repo string) (string, error) {
	if repo == "" {
		repo = "."
	}

	inside, err := gitOutput(ctx, repo, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return "", fmt.Errorf("%s is not a git repository: %w", repo, err)
	}
	if strings.TrimSpace(string(inside)) != "true" {
		return "", errors.New("not inside a git work tree")
	}

	root, err := gitOutput(ctx, repo, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(root)), nil
}

func normalizeRev(rev string) string {
	switch strings.ToUpper(strings.TrimSpace(rev)) {
	case "", "HEAD":
		return "HEAD"
	case "EMPTY":
		return emptyTreeSHA
	case worktreeRev:
		return worktreeRev
	default:
		return strings.TrimSpace(rev)
	}
}

// listGoFiles returns repo-root-relative Go file paths for the given revision.
// For the working tree it includes tracked and untracked files that are not ignored.
func listGoFiles(ctx context.Context, repoRoot, rev string) ([]string, error) {
	var out []byte
	var err error

	if rev == worktreeRev {
		out, err = gitOutput(ctx, repoRoot, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--full-name")
	} else {
		out, err = gitOutput(ctx, repoRoot, "ls-tree", "-r", "-z", "--name-only", rev)
	}
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var files []string

	for _, raw := range strings.Split(string(out), "\x00") {
		path := strings.TrimSpace(raw)
		if path == "" || !strings.HasSuffix(path, ".go") {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		if rev == worktreeRev {
			if _, statErr := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(path))); statErr != nil {
				continue
			}
		}
		seen[path] = struct{}{}
		files = append(files, path)
	}

	return files, nil
}

func readFileAt(ctx context.Context, repoRoot, rev, path string) ([]byte, error) {
	if rev == worktreeRev {
		return os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(path)))
	}
	return gitOutput(ctx, repoRoot, "show", rev+":"+path)
}
