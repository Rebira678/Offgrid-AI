// Package releasecheck holds tests that keep the release setup honest: every CI action pinned to a commit, the
// GoReleaser file consistent with the files it names, the release workflow with the permissions it needs and no
// more, and the helper scripts behaving as documented. It contains no code that runs in the program.
package releasecheck
