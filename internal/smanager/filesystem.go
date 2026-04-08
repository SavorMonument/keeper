package smanager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/go-git/go-git/v5"
)

// ---------------------------------------------------------------------------
// fileSystem interface + osFileSystem
// ---------------------------------------------------------------------------

type fileSystemImpl struct{}

func (fs *fileSystemImpl) ListDirectoriesFlat(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			dirs = append(dirs, entry.Name())
		}
	}
	return dirs, nil
}

func (fs *fileSystemImpl) ListFiles(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() {
			files = append(files, entry.Name())
		}
	}
	return files, nil
}

func (fs *fileSystemImpl) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (fs *fileSystemImpl) WriteFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

func (fs *fileSystemImpl) MkdirAll(path string) error {
	return os.MkdirAll(path, 0o755)
}

func (fs *fileSystemImpl) DirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

// CloneRepo clones repoURL into destination using go-git.
func (fs *fileSystemImpl) CloneRepo(repoURL, destination string) error {
	_, err := git.PlainClone(destination, false, &git.CloneOptions{
		URL:               repoURL,
		InsecureSkipTLS:   true,
		RecurseSubmodules: git.DefaultSubmoduleRecursionDepth,
	})
	if err != nil {
		return fmt.Errorf("git clone %q into %q: %w", repoURL, destination, err)
	}
	return nil
}

// PullRepo performs a fast-forward pull inside repoPath using go-git.
func (fs *fileSystemImpl) PullRepo(repoPath string) error {
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return fmt.Errorf("open repo %q: %w", repoPath, err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		return fmt.Errorf("get worktree %q: %w", repoPath, err)
	}
	err = wt.Pull(&git.PullOptions{
		InsecureSkipTLS: true,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("git pull in %q: %w", repoPath, err)
	}
	return nil
}

func (fs *fileSystemImpl) CreateDir(repoPath string) error {
	err := os.MkdirAll(repoPath, 0o755)
	if err != nil {
		return err
	}

	return nil
}

func (fs *fileSystemImpl) Mount(ctx context.Context, src, dst string) error {
	cmd := exec.CommandContext(ctx, "/bin/mount", src, dst)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mount %q to %q: %w: %s", src, dst, err, string(out))
	}
	return nil
}

func (fs *fileSystemImpl) Unmount(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "/bin/umount", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// if it is not mounted (error 32)
		if strings.Contains(string(out), "not mounted") {
			return nil
		}
		return fmt.Errorf("umount %q: %w: %s", path, err, string(out))
	}
	return nil
}
