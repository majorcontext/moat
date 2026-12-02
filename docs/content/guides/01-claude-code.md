---
title: "Running Claude Code"
navTitle: "Claude Code"
description: "Run Claude Code in an isolated container with credential injection."
keywords: ["moat", "claude code", "anthropic", "ai agent", "coding assistant"]
---

# Running Claude Code

This guide covers running Claude Code in a Moat container.

## Prerequisites

- Moat installed
- Claude Code installed on your host machine with an active subscription (Claude Pro or Max), OR an Anthropic API key

## Granting credentials

Moat uses two separate credential providers for Claude Code:

- `moat grant claude` -- OAuth tokens for Claude Pro/Max subscribers
- `moat grant anthropic` -- API keys from console.anthropic.com

### Claude subscription (OAuth)

Run `moat grant claude` to authenticate with a Claude subscription. If the Claude CLI is installed, you see a menu:

```bash
$ moat grant claude

Choose authentication method:

  1. Claude subscription (OAuth token)
     Runs 'claude setup-token' to get a long-lived token.

  2. Existing OAuth token
     Paste a token from a previous 'claude setup-token' run.

  3. Import existing Claude Code credentials
     Import OAuth tokens from your local Claude Code installation.

Enter choice [1-3]:
```

Option 3 only appears if Claude Code credentials are found on your machine. Option 1 only appears if the Claude CLI is installed.

**Option 1** runs `claude setup-token`, which may open a browser:

```bash
Running 'claude setup-token' to obtain authentication token...
This may open a browser for authentication.

Validating OAuth token...
OAuth token is valid.

Claude credential acquired via setup-token.
You can now run 'moat claude' to start Claude Code.
```

**Option 2** prompts you to paste an OAuth token you already obtained.

**Option 3** imports credentials from your local Claude Code installation:

```bash
Found Claude Code credentials.
  Subscription: claude_pro
  Expires: 2026-02-15T10:30:00Z

Validating OAuth token...
OAuth token is valid.

Claude Code credentials imported.
```

Note: Imported tokens do not auto-refresh. When the token expires, run a Claude Code session on your host machine to refresh it, then run `moat grant claude` again to import the new token.

### Anthropic API key

Run `moat grant anthropic` to use an API key. This goes straight to the API key prompt:

```bash
$ moat grant anthropic

Enter your Anthropic API key.
You can find or create one at: https://console.anthropic.com/settings/keys

API Key: sk-ant-api...

Validating API key...
API key is valid.
```

You can also set `ANTHROPIC_API_KEY` in your environment before running the command.

### Using both grants

Grant `claude` and `anthropic` together when Claude Code should run on your
subscription while scripts, SDK calls, and agent-authored subagents use a
metered API key.

The two credentials are kept apart by scope. `ANTHROPIC_API_KEY` is not placed
in the container environment — Claude Code prefers it over the OAuth login and
would move the whole session onto API billing. Instead Moat stages a file and
sets `BASH_ENV` to point at it, so every shell command receives the key while
Claude Code, a native binary that ignores `BASH_ENV`, does not. A `claude()`
guard function keeps nested `claude` invocations on OAuth.

Inside the container, send the key explicitly so the proxy injects the API key
rather than the OAuth token:

```bash
curl https://api.anthropic.com/v1/messages \
  -H "x-api-key: $ANTHROPIC_API_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -H "content-type: application/json" \
  -d '{"model":"claude-sonnet-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}'
```

The Anthropic SDKs read `ANTHROPIC_API_KEY` themselves and need no changes. Two
limits are worth knowing: `sh`/dash ignores `BASH_ENV`, so a command launched
with `sh -c` will not see the key; and the guard function is a convenience, not
a boundary — invoking `claude` by absolute path bypasses it.

Granting `anthropic` on its own is unaffected: the key is exported normally and
Claude Code uses it.

### How credentials are injected

The actual credential is never in the container environment. Moat's proxy intercepts requests to Anthropic's API and injects the real token at the network layer. See [Credential management](../concepts/02-credentials.md) for details.

## Generating moat.yaml

Use `moat init` to auto-generate a `moat.yaml` for your project:

```bash
moat init ./my-project
```

This scans the project, detects its dependencies and tools, and generates a configuration file using AI. Requires at least one credential granted (e.g., `moat grant claude` or `moat grant anthropic`).

## Running Claude Code

### Interactive mode

Start Claude Code in the current directory:

```bash
moat claude
```

Start in a specific project:

```bash
moat claude ./my-project
```

Claude Code launches in interactive mode with full access to the mounted workspace.

### Non-interactive mode

Run with a prompt:

```bash
moat claude -p "explain this codebase"
moat claude -p "fix the failing tests"
moat claude -p "add input validation to the user registration form"
```

Claude Code executes the prompt and exits when complete.

### Permission handling

By default, `moat claude` runs with `--dangerously-skip-permissions` enabled. This skips Claude Code's per-tool confirmation prompts that normally ask before each file edit, command execution, or network request.

**Security properties:**

The container runs as a non-root user with filesystem access limited to the mounted workspace. Credentials are injected at the network layer and never appear in the container environment. See [Security model](../concepts/08-security.md) for the full threat model.

**Restoring manual approval:**

If you prefer Claude Code's default confirmation behavior, use the `--noyolo` flag:

```bash
moat claude --noyolo ./my-project
```

With `--noyolo`, Claude Code prompts for confirmation before each potentially destructive operation, just as it would when running directly on your host machine.

Note that a default `moat claude` run sets `permissions.defaultMode` to `bypassPermissions` in the container settings, overriding any `defaultMode` you set in `~/.moat/claude/settings.json`. Use `--noyolo` to keep your own `permissions` settings instead.

### Resuming sessions

When Claude Code exits, Moat captures the session ID from the Claude projects directory on the host filesystem. You can resume a previous session by run name:

```bash
moat claude --resume my-feature
```

This looks up the stored Claude session UUID for the run named `my-feature` and passes it to Claude Code. You can also pass a raw Claude session UUID directly:

```bash
moat claude --resume ae150251-d90a-4f85-a9da-2281e8e0518d
```

To continue the most recent conversation without specifying a session:

```bash
moat claude --continue
```

### Named runs

Give your run a name for reference:

```bash
moat claude --name feature-auth ./my-project
```

The name appears in `moat list` and makes it easier to manage multiple runs.

### Non-interactive runs

Run Claude Code non-interactively with a prompt:

```bash
moat claude -p "fix the failing tests" ./my-project
```

Monitor progress:

```bash
$ moat list
NAME          RUN ID              STATE    AGE
feature-auth  run_a1b2c3d4e5f6   running  5m ago

$ moat logs -f run_a1b2c3d4e5f6
```

## Pinning the Claude Code version

By default, Moat installs the latest published Claude Code release when it builds
the image. To pin a specific version, add `claude-code@<version>` to your
`dependencies`:

```yaml
agent: claude-code
dependencies:
  - node@22
  - git
  - claude-code@2.1.139
```

The version can be a release number (for example `2.1.139`), `stable`, or `latest` —
the value is passed straight to the official installer. Moat installs it the same way
regardless of how `claude-code` reached the dependency list, but a version specifier
must be present: `agent: claude-code` on its own does **not** pin a version. Changing
the version triggers an image rebuild on the next run.

`moat claude` and `agent: claude-code` inject an unversioned `claude-code` dependency,
so they install the latest release. To pin, add an explicit `claude-code@<version>`
to `dependencies` as shown above.

## Python interpreter

Running the Claude agent automatically adds `python` to the container
dependencies. Claude Code's security-guidance feature shells out to `python3`,
and without an interpreter it reports `python3: not found`. The dependency is
implied — you don't need to list it. To control the version, add an explicit
`python@<version>` to `dependencies` and Moat uses that instead.

## Adding GitHub access

Grant GitHub access so Claude Code can interact with repositories:

```bash
moat claude --grant github ./my-project
```

This injects GitHub credentials alongside Anthropic credentials. Claude Code can:

- Clone repositories
- Push commits
- Create pull requests
- Access private repositories

Configure in `moat.yaml` for repeated use:

```yaml
name: my-claude-project

grants:
  - anthropic
  - github
```

Then:

```bash
moat claude ./my-project
```

## Using a custom LLM endpoint

`claude.base_url` sets `ANTHROPIC_BASE_URL` inside the container, sending Claude Code's API traffic somewhere other than `api.anthropic.com`. Two things use it: a host-side proxy for caching, logging, or policy enforcement, and an Anthropic-compatible gateway.

### A host-side proxy

Tools like [Headroom](https://github.com/chopratejas/headroom) sit between Claude Code and the Anthropic API.

Install and start Headroom:

```bash
pip install "headroom-ai[all]"
headroom proxy --port 8787
```

Configure `claude.base_url` in `moat.yaml`:

```yaml
grants:
  - claude

claude:
  base_url: http://localhost:8787
```

Moat handles the details:

- Sets `ANTHROPIC_BASE_URL` inside the container
- Rewrites `localhost` to the container's host-gateway address and allows that port, since the container cannot reach a host service at its own loopback address
- Injects the `claude` (or `anthropic`) credential for the endpoint, so the key never enters the container

Start the proxy on your host, then run as usual:

```bash
moat claude ./my-project
```

### An Anthropic-compatible gateway

A gateway that serves the Anthropic Messages API — [LunaRoute](https://lunaroute.com), an internal router, anything that speaks the same protocol — works the same way, but its key is its own credential rather than an Anthropic one. Grant it with `--base-url`:

```bash
moat grant anthropic --base-url https://gw.lunaroute.com --profile lunaroute
```

That validates the key against the gateway (rather than against `api.anthropic.com`, which would reject it) and records the endpoint on the credential. `--profile` keeps it separate from a real Anthropic key you may already have granted.

Every run using that profile is then routed to the gateway, in any project:

```bash
moat run --profile lunaroute -- claude
```

The key stays on the host: the container gets a placeholder `ANTHROPIC_API_KEY`, the proxy swaps in the real key for the gateway's host, and the run's `network.jsonl` shows the header as `[REDACTED]`. The key is never sent to `api.anthropic.com` — Claude Code contacts it regardless of `ANTHROPIC_BASE_URL` for telemetry and bootstrap checks, and those requests keep the placeholder.

You still have to name the models the gateway serves. Put them with the profile in `~/.moat/config.yaml` so every project using the gateway inherits them:

```yaml
profiles:
  lunaroute:
    env:
      ANTHROPIC_MODEL: "glm-5.3"
      ANTHROPIC_DEFAULT_HAIKU_MODEL: "glm-5.3-flash"
      CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: "1"
```

Or in a single project's `moat.yaml` under `env:`, which overrides the profile. See [Profile environment variables](../reference/03-environment.md#profile-environment-variables).

`ANTHROPIC_DEFAULT_HAIKU_MODEL` matters: Claude Code uses it for background work (titles, summaries, compaction) and otherwise falls back to a hardcoded Anthropic model id the gateway will not serve. `CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY` lets `/model` list what the gateway actually offers.

Claude Code assumes a 200k context window for a model it does not recognize. Set `CLAUDE_CODE_MAX_CONTEXT_TOKENS` to the real window if the gateway's model accepts more.

A working example is in [`examples/agent-claude-lunaroute`](https://github.com/majorcontext/moat/tree/main/examples/agent-claude-lunaroute).

To override the endpoint for one project, set `claude.base_url` — it wins over the credential's recorded endpoint.

Pi uses LunaRoute through a separate `lunaroute` grant, not this one. See [Running Pi](./16-pi.md#lunaroute).

## LLM response policy

Enforce policy on what Claude Code can do by evaluating tool_use blocks in Anthropic API responses. The proxy buffers each response, checks tool_use blocks against [Keep](https://github.com/majorcontext/keep) rules, and denies responses that violate the policy before they reach the container.

```yaml
claude:
  llm-gateway:
    policy: .keep/llm-rules.yaml
```

Inline rules work the same way as MCP policy:

```yaml
claude:
  llm-gateway:
    policy:
      deny: [Edit, Write, Bash]
      mode: enforce
```

This blocks Claude Code from editing files, writing new files, or running shell commands. The agent receives a policy denial error and can adapt its approach.

The LLM gateway supports both JSON and SSE (streaming) responses and handles gzip-compressed bodies transparently. It is mutually exclusive with `claude.base_url` -- both redirect LLM traffic, so only one can be active.

See the [Keep documentation](https://github.com/majorcontext/keep) for the full rule format. See [moat.yaml reference](../reference/02-moat-yaml.md#claudellm-gateway) for configuration details.

## Adding SSH access

For SSH-based git operations:

```bash
moat grant ssh --host github.com
moat claude --grant ssh:github.com ./my-project
```

Claude Code can use `git@github.com:...` URLs for cloning and pushing.

## User settings

`~/.moat/claude/settings.json` is your personal Claude Code settings layer for moat containers. Any field you add to this file is forwarded into the container's `~/.claude/settings.json` as-is -- you do not need to wait for moat to add explicit support for new Claude Code settings.

```json
{
  "enabledPlugins": {
    "my-plugin@marketplace": true
  },
  "statusLine": {
    "command": "node ~/.claude/moat/statusline.js"
  }
}
```

In contrast, moat reads only plugin, marketplace, and `tui` (renderer) fields from your host `~/.claude/settings.json`. This prevents host-specific settings from leaking into containers.

### Terminal renderer

moat sets Claude Code's renderer (`tui`) to match your host's choice, defaulting to the classic renderer when the host has no preference. To override it for moat runs, set `tui` (`"fullscreen"` or `"default"`) in `~/.moat/claude/settings.json`.

## Plugin management

Moat supports Claude Code plugins, with automatic discovery of plugins installed on your host machine.

### Host plugin inheritance

Plugins you install via Claude Code on your host machine are automatically available in Moat containers:

```bash
# Install a plugin on your host
claude plugin marketplace add owner/repo
claude plugin enable plugin-name@repo
```

The next time you run `moat claude`, the plugin is available inside the container. Moat reads:

- `~/.claude/plugins/known_marketplaces.json` — Marketplaces registered via `claude plugin marketplace add`
- `~/.claude/settings.json` — Plugin enable/disable settings

No additional configuration required. Moat detects plugin changes and rebuilds the image automatically on the next run.

### Explicit plugin configuration

For reproducible builds or CI environments, configure plugins explicitly in `moat.yaml`:

```yaml
claude:
  plugins:
    "plugin-name@marketplace": true
```

Settings in `moat.yaml` override host settings, giving you control over exactly which plugins are available.

### Marketplaces

Configure additional plugin marketplaces:

```yaml
claude:
  marketplaces:
    custom:
      source: github
      repo: owner/repo
```

Marketplace repos are cloned on the host before image build, using your local git credentials (`gh auth`, SSH keys, credential helpers).
This means private marketplace repos work without leaking credentials into the Docker image. Moat detects marketplace changes 
and rebuilds the image automatically on the next run.

## Language servers

Moat includes prepackaged language server configurations that give Claude Code access to code intelligence features like go-to-definition, find-references, and diagnostics. Language servers are installed as Claude Code plugins during image build.

Add `language_servers` to your `moat.yaml`:

```yaml
agent: claude
language_servers:
  - go
grants:
  - anthropic
```

Moat installs the language server binary and its runtime dependencies during image build, then enables the corresponding Claude Code plugin. No additional setup is needed.

### Available language servers

| Name | Language | Description | Dependencies installed |
|------|----------|-------------|----------------------|
| `go` | Go | Code intelligence, refactoring, diagnostics | `go`, `gopls` |
| `typescript` | TypeScript/JavaScript | Code intelligence, diagnostics | `node`, `typescript`, `typescript-language-server` |
| `python` | Python | Code intelligence, type checking, diagnostics | `python`, `uv`, `pyright` |

### How it works

When you add a language server to `language_servers`:

1. Moat adds required dependencies to the image build (e.g., `go` and `gopls` for the Go language server)
2. The corresponding Claude Code plugin is enabled and baked into the container image
3. Claude Code discovers and manages the language server through its plugin system

Runtime dependencies are added automatically -- listing them in `dependencies:` is not required. Each runtime uses Moat's default version. To use a different one, pin it in `dependencies:` (for example `go@1.26`); the language server uses the version you pin. Moat detects language server changes and rebuilds the image automatically on the next run.

### Multiple language servers

You can enable multiple language servers for polyglot projects:

```yaml
language_servers:
  - go
  - typescript
  - python
```

## MCP servers

Moat supports both remote and local MCP servers with credential injection. See [MCP servers](./09-mcp.md) for configuration and usage.

## Workspace snapshots

Moat captures workspace snapshots for recovery and rollback. See [Snapshots](./07-snapshots.md) for configuration and usage.

## Example: Code review workflow

1. Grant credentials:
   ```bash
   moat grant anthropic
   moat grant github
   ```

2. Create `moat.yaml`:
   ```yaml
   name: code-review

   grants:
     - anthropic
     - github

   snapshots:
     triggers:
       disable_pre_run: false
   ```

3. Run Claude Code with a review prompt:
   ```bash
   moat claude -p "Review the changes in the last 3 commits. Focus on security issues and suggest improvements."
   ```

4. View what Claude Code did:
   ```bash
   moat logs
   moat trace --network
   ```

## Troubleshooting

### "No Claude Code credentials found"

Claude Code is not installed or not logged in on your host machine. Either:

1. Install Claude Code and log in, then run `moat grant anthropic` again
2. Use an API key: `export ANTHROPIC_API_KEY="sk-ant-..." && moat grant anthropic`

### "Credential expired"

OAuth credentials have an expiration time. Re-grant:

```bash
moat grant claude
```

### Claude Code hangs on startup

Check that you're not running in a directory without a `moat.yaml` that specifies a conflicting configuration. Try:

```bash
moat claude --name test ~/empty-dir
```

### "Failed to install Anthropic marketplace"

Claude Code needs SSH access to GitHub to clone the official Anthropic plugin marketplace. Grant SSH access:

```bash
moat grant ssh --host github.com
```

Then add the grant to your `moat.yaml`:

```yaml
grants:
  - anthropic
  - ssh:github.com
```

Or pass it on the command line:

```bash
moat claude --grant ssh:github.com ./my-project
```

### Network errors

Verify the Anthropic credential is granted:

```bash
moat run --grant anthropic -- curl -s https://api.anthropic.com/v1/models
```

## Related guides

- [SSH access](./04-ssh.md) — Set up SSH for git operations
- [Snapshots](./07-snapshots.md) — Protect your workspace with snapshots
- [MCP servers](./09-mcp.md) — Extend Claude Code with remote and local MCP servers
- [Exposing ports](./06-ports.md) — Access services running inside containers
- [Security model](../concepts/08-security.md) — Container isolation and credential injection
