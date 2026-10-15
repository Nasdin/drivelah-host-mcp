# Security and privacy

Never post credentials, access/refresh tokens, guest conversations, addresses, raw API bodies or session files in issues. For a suspected vulnerability, use GitHub's private vulnerability reporting when available; otherwise contact the maintainer privately before sharing details.

Windows saves credentials and tokens with DPAPI under the current OS account. Anyone who can run code as that user may be able to decrypt them. Local .env files are plaintext and optional. Ledger/audit files are not encrypted. Keep state on private local storage, never in a shared repository.

The server is local stdio only, with no listening HTTP port. It contacts fixed Drive lah/Sharetribe HTTPS services. The browser-login helper opens isolated Chrome/Edge with loopback debugging only while signing in. No browser profiles are distributed.

There is no telemetry added by this app. Third-party websites have their own policies. Authentication failure, forbidden access and rate limits stop requests; no challenges are bypassed.

Known limitations: unsigned binaries, unverified live integration, no distributed locking, no provider exactly-once guarantee, and terminal approval is not protection against arbitrary shell access by the same OS user.

