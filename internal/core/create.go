package core

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/carlosrberto/woma/internal/config"
	"github.com/carlosrberto/woma/internal/git"
)

// CreateOptions configure CreateWorktree.
type CreateOptions struct {
	Branch    string
	Base      string // create the branch from this ref instead of HEAD
	Path      string // override the configured location
	NoCopy    bool
	NoInstall bool
	Log       io.Writer // progress messages and install output
}

// WorktreeName turns a branch into a folder name: "feat/login" -> "feat-login".
func WorktreeName(branch string) string {
	return strings.ReplaceAll(branch, "/", "-")
}

// IncludeFile is the file in a repository that lists, in .gitignore syntax,
// the ignored files to copy into its new worktrees.
const IncludeFile = ".worktreeinclude"

// CreateWorktree adds a worktree for opts.Branch to the repository that dir
// belongs to, copies env files and the files its .worktreeinclude lists from
// the main worktree and installs dependencies. It returns the new
// worktree's path.
func CreateWorktree(ctx context.Context, dir string, cfg config.Config, opts CreateOptions) (string, error) {
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	if opts.Branch == "" {
		return "", fmt.Errorf("a branch name is required")
	}
	repo, err := git.LoadRepo(ctx, dir)
	if err != nil {
		return "", fmt.Errorf("not inside a git repository: %w", err)
	}

	// For bare repositories {repo} is the folder holding the git dir, so
	// worktrees don't end up inside it.
	bare := isBare(repo)
	repoDir := repo.Path
	if bare {
		repoDir = filepath.Dir(repo.Path)
	}
	// --path is relative to dir (like running there); worktree_dir is
	// relative to the repository.
	path, base := config.ExpandHome(opts.Path), dir
	if path == "" {
		path = config.ExpandHome(strings.NewReplacer(
			"{repo}", repoDir,
			"{repo_name}", repo.Name,
			"{name}", WorktreeName(opts.Branch),
		).Replace(cfg.WorktreeDir))
		base = repoDir
	}
	if !filepath.IsAbs(path) {
		if base, err = filepath.Abs(base); err != nil {
			return "", err
		}
		path = filepath.Join(base, path)
	}
	path = filepath.Clean(path)
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}

	if !bare {
		if err := excludeFromRepo(repo, path); err != nil {
			fmt.Fprintf(opts.Log, "warning: could not update .git/info/exclude: %v\n", err)
		}
	}

	from := opts.Base
	if from == "" && !git.BranchExists(dir, opts.Branch) {
		from = "HEAD"
	}
	if err := git.AddWorktree(dir, path, opts.Branch, from); err != nil {
		return "", err
	}
	fmt.Fprintf(opts.Log, "created worktree %s (branch %s)\n", path, opts.Branch)

	if !opts.NoCopy && !bare {
		patterns := cfg.Copy
		if cfg.WorktreeincludeOnly {
			patterns = nil
		}
		for _, rel := range copyFiles(repo.Path, path, patterns) {
			fmt.Fprintf(opts.Log, "copied %s\n", rel)
		}
	}
	if !opts.NoInstall {
		install(ctx, path, cfg.Install, opts.Log)
	}
	return path, nil
}

func isBare(repo git.Repo) bool {
	info, err := os.Lstat(filepath.Join(repo.Path, ".git"))
	return err != nil || !info.IsDir()
}

// excludeFromRepo keeps a worktree nested inside the main worktree from
// showing up as untracked, via the local (uncommitted) .git/info/exclude.
func excludeFromRepo(repo git.Repo, path string) error {
	rel, err := filepath.Rel(repo.Path, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil
	}
	entry := "/" + filepath.ToSlash(rel) + "/"
	exclude := filepath.Join(repo.CommonDir, "info", "exclude")
	b, err := os.ReadFile(exclude)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if slices.Contains(strings.Split(string(b), "\n"), entry) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return err
	}
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		entry = "\n" + entry
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(entry + "\n")
	return err
}

// copyFiles copies files from src into the same relative location in dst,
// when missing there, and returns the copied paths: untracked files whose
// name matches patterns, then the ignored files src's .worktreeinclude
// lists. git lists the candidates, so large ignored folders aren't walked.
// A pattern match in a folder without any tracked file is skipped, since a
// fresh checkout doesn't have that folder; the folders of a
// .worktreeinclude file are created.
func copyFiles(src, dst string, patterns []string) []string {
	var copied []string
	seen := map[string]bool{}
	copyOne := func(rel string, mkdir bool) {
		rel = filepath.FromSlash(rel)
		if seen[rel] {
			return
		}
		seen[rel] = true
		source, target := filepath.Join(src, rel), filepath.Join(dst, rel)
		if info, err := os.Lstat(source); err != nil || !info.Mode().IsRegular() {
			return
		}
		if _, err := os.Lstat(target); err == nil {
			return // already there
		}
		if mkdir {
			// Not through a symlink out of the worktree either.
			parent := filepath.Dir(target)
			for !exists(parent) {
				parent = filepath.Dir(parent)
			}
			if !inside(parent, dst) || os.MkdirAll(filepath.Dir(target), 0o755) != nil {
				return
			}
		}
		if !inside(filepath.Dir(target), dst) {
			return // missing, or a symlink out of the worktree
		}
		if copyFile(source, target) == nil {
			copied = append(copied, rel)
		}
	}
	if len(patterns) > 0 {
		files, _ := git.UntrackedFiles(src)
		for _, rel := range files {
			if !strings.HasSuffix(rel, "/") && matchesAny(path.Base(rel), patterns) {
				copyOne(rel, false)
			}
		}
	}
	included, _ := includedFiles(src)
	for _, rel := range included {
		copyOne(rel, true)
	}
	return copied
}

// includedFiles lists the ignored files dir's .worktreeinclude matches,
// leaving out dependency folders (node_modules), which installing fills.
func includedFiles(dir string) ([]string, error) {
	include := filepath.Join(dir, IncludeFile)
	if info, err := os.Stat(include); err != nil || !info.Mode().IsRegular() {
		return nil, nil
	}
	files, err := git.IncludedFiles(dir, include)
	return slices.DeleteFunc(files, func(rel string) bool {
		return slices.Contains(strings.Split(rel, "/"), "node_modules")
	}), err
}

// inside reports whether dir exists and, symlinks resolved, is root or
// within it.
func inside(dir, root string) bool {
	d, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(r, d)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// KeepPatterns are the patterns artifact cleaning keeps in the worktree at
// path: the copy setting's, and the ones in its .worktreeinclude (but its
// negations, so it keeps too much rather than too little).
func KeepPatterns(cfg config.Config, path string) []string {
	keep := slices.Clone(cfg.Copy)
	b, err := os.ReadFile(filepath.Join(path, IncludeFile))
	if err != nil {
		return keep
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "!") {
			keep = append(keep, line)
		}
	}
	return keep
}

// CleanArtifacts removes the git-ignored files (dependencies, build output)
// of the worktree at path, keeping the ones that match the keep patterns
// (KeepPatterns) and the ones its .worktreeinclude lists, wherever they
// are. With dryRun it only returns what would be removed. When the listed
// files can't be told, nothing is removed.
func CleanArtifacts(path string, keep []string, dryRun bool) ([]string, error) {
	files, err := includedFiles(path)
	if err != nil {
		return nil, err
	}
	return git.CleanIgnored(path, keep, files, dryRun)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func matchesAny(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, _ := filepath.Match(p, name); ok {
			return true
		}
	}
	return false
}

func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// lockfiles maps lockfiles to the command that installs dependencies.
var lockfiles = []struct{ file, cmd string }{
	{"pnpm-lock.yaml", "pnpm install"},
	{"bun.lock", "bun install"},
	{"bun.lockb", "bun install"},
	{"yarn.lock", "yarn install"},
	{"package-lock.json", "npm install"},
}

// InstallCommand returns the command to install dependencies in dir: the
// configured one, or one detected from lockfiles. Empty means none.
func InstallCommand(dir, configured string) string {
	switch configured {
	case "none":
		return ""
	case "":
		for _, l := range lockfiles {
			if _, err := os.Stat(filepath.Join(dir, l.file)); err == nil {
				return l.cmd
			}
		}
		return ""
	}
	return configured
}

func install(ctx context.Context, dir, configured string, log io.Writer) {
	command := InstallCommand(dir, configured)
	if command == "" {
		return
	}
	if fields := strings.Fields(command); configured == "" {
		if _, err := exec.LookPath(fields[0]); err != nil {
			fmt.Fprintf(log, "skipping install: %s not found\n", fields[0])
			return
		}
	}
	fmt.Fprintf(log, "running %s\n", command)
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(log, "warning: %s failed: %v\n", command, err)
	}
}
