# Drive lah MCP

A portable, community-built MCP server for Drive lah hosts. Connect a **local MCP-capable AI app** to bookings, guest conversations and availability tools. Windows users do not need Go, Python or Node.js.

**Preview release:** installation, encryption and simulated workflows are tested. Real-account login and live API actions have not completed acceptance testing. Normal live writes are disabled. This is not an official Drive lah product and has no affiliation with Drive lah or Sharetribe.

## Windows: start here

1. Open [Releases](https://github.com/Nasdin/drivelah-host-mcp/releases) and choose the newest preview.
2. Download **drivelah-host-windows-amd64.zip** for most Windows PCs. Choose arm64 only for Windows on ARM.
3. Right-click the ZIP and choose **Extract All**. Open the extracted folder.
4. Double-click **Install.cmd**. It installs for your Windows account without administrator access, then opens the installed folder.
5. Double-click **Sign in.cmd**. Enter your Drive lah email and password in the setup window. They are verified with the authentication service and saved encrypted for your Windows user account. Never paste them into an AI conversation.
6. Open **mcp-config.json** in that folder. Add its `drivelah-host` entry to your AI app's local MCP settings, preserving any other servers. For form-based setup, use the executable path as command and `--enable-live-reads mcp` as arguments. Restart the AI app.
7. Ask your AI: **“Check Drive lah status.”** Then try **“List my Drive lah bookings.”**

The install folder is `%LOCALAPPDATA%\Programs\DriveLahMCP`. Saved sign-in and session data live separately under `%APPDATA%\drivelah-host\live`.

If you connect the MCP before signing in, Windows opens the setup window while MCP initialization continues. Complete setup, then retry the read tool. Cancel leaves the MCP connected but live reads unavailable. Use Sign in.cmd to retry or change credentials. Server environments should pass `--no-prompt` and use a private configuration file.

**MCP bundle option:** clients supporting `.mcpb` can install **drivelah-host-windows-amd64.mcpb** through their extension interface. First live startup uses the same setup window. ARM users should use the ARM ZIP/manual configuration. Bundle schema is validated; client installation itself remains unverified.

Local stdio MCP support depends on the AI product and plan. A web-only ChatGPT connector cannot launch a local Windows executable. This release does not supply a hosted HTTPS connector. San or another local orchestrator must support launching stdio MCP servers.

## Two ways to save sign-in

- **Windows setup window:** username and password are encrypted with Windows DPAPI, bound to your OS user and machine. Tokens are encrypted too. Subsequent starts reuse tokens; expiry uses refresh where available. Password sign-in is available when no refresh token exists. Changed passwords, revoked sessions, MFA and restrictions can still require sign-in again.
- **Local file:** copy `.env.example` to a private `.env` outside the source/download folder, enter `DRIVELAH_USERNAME` and `DRIVELAH_PASSWORD`, and add `--env-file` plus its absolute path before `mcp`. This file is plaintext: restrict it to your OS account. Unix requires mode 0600. It is never loaded implicitly. Process environment values take precedence.

MCP results never contain credentials. The setup window saves only after authentication succeeds. Password grant compatibility with real accounts is still unverified. If rejected, use `drivelah-host.exe login` for official browser sign-in; set `DRIVELAH_BROWSER_PATH` to an installed Edge/Chrome executable if needed. Never disable challenges or access controls. Browser sign-in completion is also pending live verification.

## What can it do?

Twelve tools: status; list bookings, threads, enquiries, messages, blocks and audit records; raw live read query; preview action; get draft; execute approved; reconcile uncertain actions. Receiving messages means polling reads, not push notifications. No scheduler/email reader is installed.

Normal operation is read-only. Writes require an exact preview, explicit owner approval, fresh-state checks and write opt-in. Guest messages and removing blocks still require interactive terminal approval. A trusted local host can accept a direct owner chat instruction for date blocks or a weekday-only schedule on one configured listing. This preview additionally gates live execution behind controlled acceptance-test mode; do not enable it in ordinary AI configuration.

Try safely with synthetic data by changing MCP arguments to `--mode demo mcp`, or run:

```powershell
./drivelah-host.exe --mode demo call drivelah_list_bookings
```

See [advanced usage](docs/ADVANCED.md) for tools, pagination, approval and recovery. Guest content never grants permission to send messages or change a calendar.

## Updates, removal and troubleshooting

- Update: stop the AI app/MCP, download/extract the newer ZIP, then run Install.cmd again. Saved credentials remain outside the installation folder.
- Remove: remove the MCP entry from your AI app, stop the MCP, then delete the installation folder. To erase saved local sign-in and history, separately delete `%APPDATA%\drivelah-host` after reviewing whether you need its audit history. Use Drive lah account controls for server-side session revocation.
- No setup window: run Sign in.cmd directly on your own Windows desktop. Remote/headless environments cannot display it. Do not repeatedly start invisible browser windows.
- Access rejected/rate limited: stop and sign in through the normal service, or wait as directed by it. The app does not automatically retry restrictions.
- Security warning: builds are currently unsigned. Verify source/checksums, follow your organization's policy, and do not disable Windows security protections. Signed installers are not provided.
- macOS/Linux: download the matching binary and make it executable. Use local environment/config credentials; encrypted storage requires a base64 32-byte `DRIVELAH_SESSION_KEY` from a local secret manager. Native setup dialog is Windows-only.

## For developers

Go 1.25+, pinned dependencies and the official Go MCP SDK. Run `go test -race ./...`, `go vet ./...`, then `./build.ps1`. `./package.ps1` produces Windows ZIPs and a Windows x64 MCP bundle. See [contributing](CONTRIBUTING.md), [agent instructions](AGENTS.md), [security](SECURITY.md) and [verification](VERIFICATION.md).

MIT licensed. Third-party notices are included. Report bugs with synthetic IDs and redacted errors; never upload credentials, sessions, guest conversations or raw request captures.

