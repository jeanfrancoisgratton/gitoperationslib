// Package local reads a git working copy straight from its .git directory:
// branches, upstreams, worktrees and remotes. It needs neither the git client
// nor a server.
//
// It writes to the clone in one place only: the remotes. AddRemote,
// SetRemoteURL and RemoveRemote change the config's [remote] sections (and the
// settings and refs that depend on them), under git's own lock, and nothing
// else. Everything else in the package is read-only.
//
// Open finds the working copy a directory is part of:
//
//	repo, err := local.Open(".")
//	branches, err := repo.Branches()
//
// Linked worktrees and submodules, whose .git is a file, are followed. Git
// config includes ([include], [includeIf]) are not read.
package local
