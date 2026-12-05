package apps

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gavindsouza/weg/internal/fsutil"
)

// CloneRepo clones a git repository to the specified path.
// If quiet is true, output is suppressed unless an error occurs.
func CloneRepo(url, branch, destPath string, quiet bool) error {
	if _, err := os.Stat(destPath); err == nil {
		return fmt.Errorf("destination already exists: %s", destPath)
	}

	args := []string{"clone", "--depth", "1"}
	if quiet {
		args = append(args, "--quiet")
	}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, url, destPath)

	cmd := exec.Command("git", args...)
	if quiet {
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("git clone failed: %w\n%s", err, string(output))
		}
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git clone failed: %w", err)
		}
	}

	return nil
}

// runGit runs git in dir and keeps its output in the error.
func runGit(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s failed: %w\n%s", args[0], err, out)
	}
	return nil
}

// Checkout switches to a different branch or tag.
// weg clones with --depth 1 (single-branch): fetch into a real ref, not just
// FETCH_HEAD, and keep a shallow clone shallow.
func Checkout(repoPath, branch string) error {
	fetch := []string{"fetch", "origin"}
	if fsutil.FileExists(filepath.Join(repoPath, ".git", "shallow")) {
		fetch = []string{"fetch", "--depth", "1", "origin"}
	}
	err := runGit(repoPath, append(fetch, "+refs/heads/"+branch+":refs/remotes/origin/"+branch)...)
	if err != nil {
		if tagErr := runGit(repoPath, append(fetch, "+refs/tags/"+branch+":refs/tags/"+branch)...); tagErr != nil {
			// Last resort: a commit SHA, fetched by name and checked out detached.
			if shaErr := runGit(repoPath, append(fetch, branch)...); shaErr != nil {
				return fmt.Errorf("%s is not a branch, tag or commit on origin: %w", branch, err)
			}
			return runGit(repoPath, "checkout", "--detach", "FETCH_HEAD")
		}
		return runGit(repoPath, "checkout", branch)
	}
	if runGit(repoPath, "checkout", branch) == nil {
		return nil
	}
	// A single-branch clone cannot guess origin/<branch>; widen the remote so
	// checkout creates a tracking branch.
	if err := runGit(repoPath, "remote", "set-branches", "--add", "origin", branch); err != nil {
		return err
	}
	return runGit(repoPath, "checkout", branch)
}

// Pull updates the repository
func Pull(repoPath string) error {
	cmd := exec.Command("git", "pull", "--ff-only")
	cmd.Dir = repoPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git pull failed: %w\n%s", err, string(output))
	}
	return nil
}

// GetCurrentBranch returns the current branch name
func GetCurrentBranch(repoPath string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = repoPath
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("failed to get branch: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

// IsGitRepo checks if a path is a git repository
func IsGitRepo(path string) bool {
	gitDir := filepath.Join(path, ".git")
	info, err := os.Stat(gitDir)
	return err == nil && info.IsDir()
}
