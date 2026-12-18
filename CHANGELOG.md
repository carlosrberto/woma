# Changelog

All notable changes to this project will be documented in this file.

## [0.3.0] - 2026-12-18

### Features

- list each repository's main worktree

### Internal improvements

- the tap moved to carlosrberto/homebrew-tap


## [0.2.0] - 2026-11-28

### Features

- **new:** copy the files a repository's .worktreeinclude lists

### Bug Fixes

- **clean:** keep copy-pattern files in ignored folders, don't walk node_modules
- **clean:** keep .worktreeinclude files inside ignored folders
- **screenshots:** a server of their own, no outside git env, waits that fail loudly

### Internal improvements

- the tap moved to makeinstall-dev/homebrew-tap
- screenshots generated from made-up repos


## [0.1.1] - 2026-10-22

### Internal improvements

- the formula installs prebuilt binaries from the release


## [0.1.0] - 2026-10-22

### Features

- **pick:** pick one worktree by default, --multi for several
- woma, a git worktree manager

### Bug Fixes

- **status:** branches without commits no longer show as merged
- safer deletes and inspection, from a code review

### Performance

- **scan:** show worktrees as soon as they are found

### Internal improvements

- AGENTS.md for every coding agent, CLAUDE.md links to it
- CLAUDE.md, staticcheck in make check, a test for the package layering
- make-driven releases, pre-push tests, no binaries
- **releasing:** the repos exist; just clone the tap
- **readme:** installing from a clone
- Homebrew formula built from source

