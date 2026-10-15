# 0.2.0-rc2 — Windows-first public preview

Download **drivelah-host-windows-amd64.zip** for most Windows PCs. Extract it and double-click Install.cmd. No development runtime or administrator access is required. Windows ARM users should choose the arm64 ZIP.

Supports a first-run username/password window or private .env configuration. Window-entered credentials and session tokens are encrypted for the Windows user. Future starts reuse saved sign-in. Also includes a Windows x64 MCP bundle for compatible clients, six platform builds, source, tests and checksums.

**Preview limitations:** real account authentication, live sends/calendar changes and MCP host installation are not yet verified. Normal live writes remain disabled. The UI is implemented but has not been validated on an end user's desktop. Binaries are unsigned. A local stdio-capable MCP client is required; this is not a hosted ChatGPT connector.

See README for setup and VERIFICATION for acceptance gates. Never upload credentials or guest data in bug reports.

