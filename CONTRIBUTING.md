# Contributing

Use Go 1.25 or later. Run `go test -race ./...` and `go vet ./...`. Tests must be offline with synthetic data; never require real credentials in CI.

Prefer small changes with explicit failure behavior. Review AGENTS.md before modifying authentication or writes. Include tests for uncertain outcomes, state changes and credential redaction when those paths change.

Do not upload raw account logs or screenshots with guest data. Report reproducible problems using fake IDs. Live acceptance runs need separately approved actions and are never part of ordinary CI.

Windows releases are built with build.ps1 and packaged with package.ps1. Dependencies are pinned in go.mod/go.sum. Third-party license notices accompany binaries.

