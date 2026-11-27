# Verification

Version 0.2.0-rc3 is a public preview, not production verified.

## Automated checks

Tests use synthetic data and mock HTTP. They cover:
- Real MCP client/server stdio initialization, discovery and tool calls.
- Preview, exact approval, expiry, stale state, ownership and write gates. A host-only chat approval path is scoped to one calendar and cannot authorize guest communication.
- Durable operation journaling, duplicate suppression, process locking, abrupt process exit and uncertain-result reconciliation.
- Simulated message/notification/readback, availability add/remove and weekly plan changes. Weekly plan tests cover preserved weekday entries, positive exception conflicts, existing bookings, and safe recovery when readback or the response is inconclusive.
- Fixed credential destinations, safe output projection, rate-limit stop behavior and cancellation.
- Encrypted session and credential roundtrip, tamper rejection, saved-session reuse after restart, refresh-token rotation and generated installer configuration.

Windows x64 binary smoke checks and cross-compilation for Windows/macOS/Linux x64/ARM64 are part of release validation. Compilation alone does not prove target runtime compatibility.

## Limited live check

On one authorized macOS host account, Google browser sign-in produced an encrypted session and the connector read the owned listing. The owner explicitly approved one recurring calendar action in chat. The official owner-listing update and an independent listing query both confirmed that the plan changed from seven daily entries to the same five weekday entries, with no booking, exception, or guest-message write. This does not verify every account, shopper flow, platform, or rollback; the release-wide write gate remains disabled.

## Not yet verified

- Successful real-account password grant or browser-login behavior beyond the above account and platform.
- Real message sends, enquiry replies, notifications and calendar mutations across supported accounts and platforms.
- Native setup-window usability on an end user's desktop.
- Installation in a real MCP bundle host or San client.
- macOS/Linux/ARM64 runtime behavior.
- Signed Windows installers or macOS notarization.

UI workflows and public frontend contracts were inspected during development. No account observations, personal identifiers, conversations or captured tokens are distributed. UI access is not proof the standalone adapter works.

## Before enabling production writes

Verify real sign-in and read results against the website. Review and approve each exact live test action, verify its outcome and notification behavior, then test a reversible calendar change and removal. Verify MCP polling recovery and target platform behavior. Retain explicit human approval. Change the release gate only after recording these checks with privacy-safe evidence.

