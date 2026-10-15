# Advanced usage

All flags precede commands. CLI output and stdio MCP messages go to stdout; diagnostics go to stderr. Never redirect secret setup input to shared logs.

## MCP tools

- `drivelah_status`: modes, capability gates and session presence.
- `drivelah_list_bookings`, `drivelah_list_threads`, `drivelah_list_enquiries`: host transactions.
- `drivelah_list_messages`: requires `thread_id` for live mode.
- `drivelah_list_blocks`: requires `car_id`, `start`, `end` in live mode.
- `drivelah_list_audit`: local operation records.
- `drivelah_live_query`: `resource` = listings/transactions/messages/availability, with page/per_page. Messages and availability require `id`; availability needs RFC3339 start/end (at most 90 days).
- `drivelah_preview_action`, `drivelah_get_draft`, `drivelah_execute_approved`, `drivelah_reconcile`.

List limit defaults to 25, maximum 100. Live offsets must be multiples of limit. Follow next_offset while has_more, including empty filtered pages. Use overlapping inclusive since timestamps and deduplicate message IDs. Do not advance a watermark until all pages complete. There is no webhook receiver.

## Controlled acceptance testing

Examples contain synthetic IDs only. To preview in demo mode:

```powershell
./drivelah-host.exe --mode demo --input examples/message.json call drivelah_preview_action
./drivelah-host.exe --mode demo approve DRAFT_ID
```

Human approval prints the exact proposal and requires typing APPROVE plus the draft ID in an interactive terminal. It is never exposed as an MCP tool. Piped approval is rejected. Create an input JSON file with `{"id":"DRAFT_ID"}`, then execute with `--mode demo --allow-writes --input execute.json call drivelah_execute_approved`.

Live preview and approval additionally need --enable-live-reads. Live execution remains gated by the release constant. A controlled acceptance run requires --acceptance-test AND --allow-writes, in addition to exact interactive approval. Never enable those in ordinary user setup.

Actions use kind (send_message/add_block/remove_block), idempotency_key (8–128 characters), and thread_id/body or car_id/start/end/block_id. Removal requires exact block ID and date range. Dates are end-exclusive. Live availability supports exactly one future full Singapore day. Hourly overrides and overlap replacement are rejected. Booking conflicts reject changes; unknown transaction states reject sends. Potential contact-sharing messages are conservatively rejected; use the website for its normal moderation workflow.

## Recovery and storage

Approvals expire after 15 minutes. Account, ownership, conversation and calendar state are rechecked. A changed state invalidates approval.

The bbolt journal records in_flight before sending a network mutation. Lost responses or crashes become uncertain and are never blindly retried. Other actions on the same target are blocked. Reconcile using the draft ID: it reads provider evidence without resending. Inconclusive reconciliation requires manual website investigation. Do not force a retry with a different key. Notification delivery has its own outcome.

Use one active manager and one state directory on a local disk. Independent desktops do not share idempotency history; concurrent token refresh is unsupported. Back up the complete state directory only after stopping all instances. Ledger and audit are private local plaintext; credentials and tokens are encrypted separately. Secure the entire directory with OS permissions.

--state-dir overrides the OS config directory. Windows credentials are machine/user-bound. Unix encrypted sessions use an external DRIVELAH_SESSION_KEY. No key is included in this project.

Requests use fixed HTTPS origins, refuse redirects, pace requests and stop on 401/403/429. No provider conditional-write guarantee has been verified, so external changes can race a final state check. The interactive approval mechanism is not an OS security boundary against an agent with shell access.

## Release procedure

Run race tests and vet, then build.ps1 and package.ps1. Validate manifest.json with the pinned MCPB CLI, inspect archive contents and scan tracked source with a secret scanner. Tag only the reviewed commit. Publish preview assets/checksums with a prerelease tag until all live acceptance gates in VERIFICATION.md pass. Do not publish local state, browser traces or account evidence.

