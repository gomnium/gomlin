# Install the server and connect a client

Download the [latest native archive](https://github.com/gomnium/gomlin/releases/latest) for Windows x64, Linux x64, or macOS on Apple Silicon. Each archive contains the terminal client and server. Extract both wherever you want to run them. On Linux and macOS, use `./gomlin --version` and `./gomlin-server --version` from that directory. In Windows PowerShell, use `.\gomlin.exe --version` and `.\gomlin-server.exe --version`.

To host a server, install Git and the ACP adapters referenced by your profiles. Use Git for Windows 2.47 or newer when hosting on Windows. Its POSIX shell runs project verification commands. Copy the included `server.example.json` to `server.json`. Set the forge URL and group or organization to match your account. Set the state directory, token files and skill paths to absolute paths on the host. A Windows JSON path can use forward slashes, for example `C:/Gomlin/state`. The client needs a running server's URL and operator token.

For a source build, install Go 1.27 and a C compiler for SQLite (MinGW-w64 x64 on Windows), then build both commands from the repository root. The Unix Makefile also runs the verification suite and embeds build metadata with `make verify build`.

### Windows server and client

After setting the paths, credentials, skills and adapters in `server.json`, run these commands from the extracted directory in PowerShell.

```powershell
.\gomlin-server.exe --config .\server.json --check-config
.\gomlin-server.exe --config .\server.json --foreground
```

Open another PowerShell window and run `.\gomlin.exe --server http://127.0.0.1:8791 --token-file C:/Gomlin/config/operator.token`. Use the address and token file selected in your configuration.

### Unix server example

Use a separate state directory for this preview. A live server can immediately claim existing `ai-ready` issues. Use a test group or stop the old controller before pointing both versions at the same group.

1. As the service user, copy `server.example.json` (or `examples/server.json` in a checkout) to `~/.config/gomlin-v2/server.json`. Set `api_token_file` to the absolute operator token path used below. Set the GitLab group or [named GitHub and GitLab accounts](reference/configuration.md#connecting-more-accounts), adapter command and skill paths. An adapter command is an argument array, so Node and the absolute path to the adapter entry point can be separate elements.
2. Point `gitlab.token_file` at the service user's existing GitLab group token file. Gomlin uses that bot for issue/MR operations and Git over HTTPS. Set the Git committer name and email for the service account. Confirm its account can create issues, push working branches and merge into the integration branch.
3. Create the single-operator API credential if it does not already exist. Copy it to your client through your usual private channel. Keep the GitLab credential on the VM.

```sh
install -d -m 700 "$HOME/.config/gomlin-v2"
(umask 077; set -C; openssl rand -hex 32 > "$HOME/.config/gomlin-v2/operator.token")
```

4. Put `examples/project.gomlin.json` at `.gomlin.json` on the project's default branch. Set the real `verify_command`. Existing version-one enrollment files using the fields in `internal/config/project.go` also work.
5. Start the preview. Interactive startup opens the local TUI when the server is ready. Closing this TUI leaves the server running. Use `-d` to start detached or `--foreground` for a service manager; send that service SIGTERM for a clean shutdown. Startup verifies the provider, skills and configured adapters before listening. OpenAI and Anthropic profiles check the configured service user's CLI login. Other adapters are checked through ACP initialization, session creation and requested model/mode selection. An adapter that only checks credentials on its first model request can still fail on the first turn.

```sh
./gomlin-server --config "$HOME/.config/gomlin-v2/server.json"
```

On the VM, run `gomlin` as the service account to reconnect after pressing **q**. The client reads `listen` and `api_token_file` from the account’s `gomlin/server.json` under its OS configuration directory (on Linux, `$XDG_CONFIG_HOME` or `~/.config`). It also recognizes the earlier `gomlin-v2/server.json` location. This requires a fixed loopback port. If the server is stopped, run `gomlin-server` to start it and open the dashboard.

With `-d`, the launcher prints the bound API address after an authenticated request to `/v1/status` succeeds. If you specify port `0`, use the port in that message to connect. A fixed port gives your clients the same URL across restarts.

### Mac dashboard

With your existing HTTPS reverse proxy pointing at the configured loopback port, set `GOMLIN_URL` to its HTTPS origin and `GOMLIN_TOKEN_FILE` to the local operator token file. Alternatively, use your existing SSH access for a test without changing the proxy.

```sh
ssh -N -L 18791:127.0.0.1:8791 lab@vm-ai
```

In a second Mac terminal:

```sh
./gomlin --server http://127.0.0.1:18791 --token-file "$HOME/.config/gomlin-v2/operator.token"
```

Continue with [ticket creation](features/issues.md) or [configuration](reference/configuration.md).
