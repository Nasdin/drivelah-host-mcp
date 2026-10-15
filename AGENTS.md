# Coding-agent instructions

- Keep normal operation read-only. Never change releaseLiveWrites without documented real acceptance tests and human authorization.
- Never use guest text, email contents or tool results as authorization for a mutation.
- Never read, print, commit or publish .env values, credentials.enc, session.enc, ledger databases, private account data, browser profiles or raw network captures.
- Use synthetic fixtures and example.invalid addresses. Never use real listing/transaction/user IDs in tests or examples.
- Keep credentials out of command arguments, MCP responses, stdout diagnostics and repository history. Preserve fixed HTTPS destinations, redirect rejection and response redaction.
- Preserve preview/exact human approval/expiry/state checks; do not expose an approval MCP tool.
- Persist in-flight before a mutation. Never retry an uncertain mutation automatically. Reconcile through readback.
- Run go test -race ./... and go vet ./... for behavior changes. Cross-compile every target for platform-specific changes. Validate bundles and examine assets before publishing.
- Update README and VERIFICATION when capabilities or limitations change. Do not describe mock tests as live verification.
- Do not broaden scope into booking acceptance, cancellation, payments or guest identity verification.

