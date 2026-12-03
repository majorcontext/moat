---
title: "CLI reference"
navTitle: "CLI"
description: "Complete reference for all Moat CLI commands and flags."
keywords: ["moat", "cli", "commands", "reference", "flags"]
---

# CLI reference

Complete reference for Moat CLI commands.

## Global flags

These flags apply to all commands:

| Flag | Description |
|------|-------------|
| `-v`, `--verbose` | Enable verbose output (debug logs) |
| `--dry-run` | Show what would happen without executing |
| `--json` | Output in JSON format |
| `--profile NAME` | Credential profile to use (env: `MOAT_PROFILE`). A profile can also carry [environment variables](./03-environment.md#profile-environment-variables) applied to every run using it |
| `-h`, `--help` | Show help for command |

## Run identification

Commands that operate on a run (`stop`, `destroy`, `logs`, `trace`, `audit`, `snapshot`) accept a run ID or a run name:

```bash
moat stop run_a1b2c3d4e5f6   # by full ID
moat stop run_a1b2                # by ID prefix
moat stop my-agent                # by name
```

Resolution priority: exact ID > ID prefix > exact name.

If a name matches multiple runs, batch commands (`stop`, `destroy`) prompt for confirmation while single-target commands (`logs`) list the matches and ask you to specify a run ID. `stop` considers only runs that have not finished when a name matches more than one.

## Common agent flags

The agent commands (`moat claude`, `moat copilot`, `moat codex`, `moat gemini`, `moat pi`) share the following flags. These flags work identically across `moat claude`, `moat copilot`, `moat codex`, `moat gemini`, and `moat pi`.

| Flag | Description |
|------|-------------|
| `-g`, `--grant PROVIDER` | Inject credential (repeatable). See [Grants reference](./04-grants.md) for available providers. |
| `-e`, `--env KEY=VALUE` | Set environment variable (repeatable) |
| `-m`, `--mount SOURCE:TARGET[:MODE]` | Additional mount (repeatable). See [Mounts reference](./05-mounts.md). |
| `-n`, `--name NAME` | Run name (default: from `moat.yaml` or random) |
| `--rebuild` | Force rebuild of container image |
| `--allow-host HOST` | Additional hosts to allow network access to (repeatable) |
| `--runtime RUNTIME` | Container runtime to use (`apple`, `docker`) |
| `--keep` | Keep container after run completes |
| `--workspace-mode bind\|volume` | Workspace mode: `bind` (default) or `volume` (isolated Docker named volume). Overrides `workspace.mode` in `moat.yaml`. Docker-only for `volume`. |
| `--no-clipboard` | Disable host clipboard bridging for this run |
| `--no-sandbox` | Disable gVisor sandbox (Docker only) |
| `--no-prompt` | Never prompt to grant missing credentials; fail with the missing-grants error instead. Also set via `MOAT_NO_PROMPT=1`. Prompting only happens on an interactive terminal. |
| `--tty-trace FILE` | Capture terminal I/O to file for debugging (e.g., `session.json`) |
| `--worktree BRANCH` | Run in a git worktree for this branch (alias: `--wt`) |

Agent commands run interactively by default, owning the terminal with stdin/stdout/stderr connected. Use `-p`/`--prompt` for non-interactive mode (output streams to the terminal). Each agent command also accepts command-specific flags documented in their own sections.

All agent commands support passing an initial prompt after `--`. Unlike `-p`, which runs non-interactively and exits when done, arguments after `--` start an interactive session with the prompt pre-filled:

```bash
moat claude -- "is this thing on?"
moat copilot -- "explain this codebase"
moat codex -- "explain this codebase"
```

---

## moat init

Auto-generate a `moat.yaml` configuration file for an existing project.

```
moat init [workspace]
```

Scans the project workspace to detect file types, manifest files, and CI configurations, then runs an AI agent in a bootstrap container to generate an appropriate `moat.yaml`.

### Auto-detection

`moat init` automatically detects which agent credentials are available, in order: Claude, Codex, Gemini. It uses the first agent with valid credentials.

If no credentials are found, the command prints instructions for granting credentials.

### Arguments

| Argument | Description |
|----------|-------------|
| `workspace` | Project directory to analyze (default: current directory) |

### Examples

```bash
# Generate moat.yaml for the current directory
moat init

# Generate moat.yaml for a specific project
moat init /path/to/project
```

---

## moat run

Run an agent in a container.

```
moat run [flags] [path] [-- command]
```

### Arguments

| Argument | Description |
|----------|-------------|
| `path` | Workspace directory (default: current directory) |
| `command` | Command to run (overrides moat.yaml) |

### Flags

| Flag | Description |
|------|-------------|
| `-n`, `--name NAME` | Set run name (used for hostname routing) |
| `-g`, `--grant PROVIDER` | Inject credential (repeatable) |
| `-e`, `--env KEY=VALUE` | Set environment variable (repeatable) |
| `-m`, `--mount SOURCE:TARGET[:MODE]` | Additional mount (repeatable). See [Mounts reference](./05-mounts.md). |
| `-i`, `--interactive` | Enable interactive mode (stdin + TTY) |
| `--rebuild` | Force rebuild of container image |
| `--runtime RUNTIME` | Container runtime to use (apple, docker) |
| `--keep` | Keep container after run completes |
| `--no-clipboard` | Disable host clipboard bridging for this run |
| `--workspace-mode bind\|volume` | Workspace mode: `bind` (default) mounts the host directory at `/workspace`; `volume` copies it into an isolated Docker named volume. Overrides `workspace.mode` in `moat.yaml`. Docker-only for `volume`. |
| `--no-sandbox` | Disable gVisor sandboxing (Docker only) |
| `--no-prompt` | Never prompt to grant missing credentials; fail with the missing-grants error instead. Also set via `MOAT_NO_PROMPT=1`. Prompting only happens on an interactive terminal. |
| `--tty-trace FILE` | Capture terminal I/O to file for debugging (e.g., `session.json`) |

`--grant` **replaces** `moat.yaml`'s configured grants rather than adding to them — this includes grants derived from [`agents:`](./02-moat-yaml.md#agents). `moat run --grant github` with `agents: [claude, codex]` runs with only the `github` grant; neither agent's credential is injected, so an agent that needs one fails to authenticate inside the container. Pass every grant you need explicitly (`--grant github --grant claude --grant codex`), or omit `--grant` to use `moat.yaml`'s grants (including `agents:`-derived ones) unmodified.

### Execution modes

**Non-interactive (default):** Output streams to the terminal. Press `Ctrl+C` to stop.

```bash
moat run ./my-project
```

**Interactive (`-i`):** The run owns the terminal with stdin/stdout/stderr connected and a TTY allocated. `Ctrl+C` is forwarded to the container process. The Ctrl-/ menu offers the following actions:

| Key | Action |
| --- | --- |
| `Ctrl-/ s` | Take a manual workspace snapshot |
| `Ctrl-/ k` | Stop the run |
| `Ctrl-/ d` | Dump the in-memory TTY history to `~/.moat/runs/<id>/tui-debug-<unix-ts>.json` for offline analysis with `moat tty-trace analyze` |
| `Ctrl-/ r` | Soft-reset the terminal (recover from rendering corruption) |
| `Ctrl-/ Ctrl-/` | Cancel the menu |

The TTY history is captured into a bounded ring buffer (default 8 MB, override with `MOAT_TTY_RING_BYTES`) for every interactive session, so `Ctrl-/ d` can be used retroactively after a rendering bug appears.

```bash
moat run -i -- bash
```

### Examples

```bash
# Run in current directory
moat run

# Run in specific directory
moat run ./my-project

# Run with credentials
moat run --grant github ./my-project

# Run with custom command
moat run -- npm test

# Run shell command
moat run -- sh -c "npm install && npm test"

# Interactive shell
moat run -i -- bash

# Multiple credentials
moat run --grant github --grant anthropic ./my-project

# Environment variable
moat run -e DEBUG=true ./my-project

# Named run for hostname routing
moat run --name my-feature ./my-project

# Disable gVisor sandbox (when needed for compatibility)
moat run --no-sandbox ./my-project
```

### --no-clipboard

Disables host clipboard bridging for this run. Overrides `clipboard: true` in moat.yaml.

```bash
moat run --no-clipboard ./my-project
```

### --no-sandbox

Disables gVisor sandboxing for Docker containers. By default, Moat runs Docker containers with gVisor (`runsc`) for additional isolation. This flag disables gVisor and uses the standard Docker runtime (`runc`).

**When to use:** Some workloads use syscalls that gVisor doesn't support. If your agent fails with syscall-related errors, try `--no-sandbox`.

**Note:** This flag only affects Docker containers. Apple containers use macOS virtualization and are unaffected.

```bash
moat run --no-sandbox ./my-project
```

---

## moat claude

Run Claude Code in a container.

```
moat claude [workspace] [flags] [-- initial-prompt]
```

In addition to the command-specific flags below, `moat claude` accepts all [common agent flags](#common-agent-flags).

### Arguments

| Argument | Description |
|----------|-------------|
| `workspace` | Workspace directory (default: current directory) |
| `initial-prompt` | Text after `--` is passed to Claude as an initial prompt (interactive mode) |

### Command-specific flags

| Flag | Description |
|------|-------------|
| `-p`, `--prompt TEXT` | Run non-interactive with prompt |
| `-c`, `--continue` | Continue the most recent conversation |
| `-r`, `--resume RUN\|UUID` | Resume a specific session by moat run name/ID or raw Claude session UUID |
| `--noyolo` | Restore Claude Code's per-operation confirmation prompts. By default, `moat claude` runs with `--dangerously-skip-permissions` because the container provides isolation. Use `--noyolo` to re-enable permission prompts. |

### Examples

```bash
# Interactive Claude Code
moat claude

# In specific directory
moat claude ./my-project

# Interactive with initial prompt (Claude stays open)
moat claude -- "is this thing on?"
moat claude ./my-project -- "explain this codebase"

# Non-interactive with prompt (exits when done)
moat claude -p "fix the failing tests"

# Continue the most recent conversation
moat claude --continue
moat claude -c

# Resume a specific session by run name
moat claude --resume my-feature

# Resume by raw Claude session UUID
moat claude --resume ae150251-d90a-4f85-a9da-2281e8e0518d

# With GitHub access
moat claude --grant github

# Named run
moat claude --name feature-auth ./my-project

# Run in a git worktree (non-interactive with prompt)
moat claude --worktree=dark-mode --prompt "implement dark mode"

# Require manual approval for each tool use
moat claude --noyolo
```

---

## moat copilot

Run GitHub Copilot CLI in a container.

```
moat copilot [workspace] [flags] [-- initial-prompt]
```

In addition to the command-specific flags below, `moat copilot` accepts all [common agent flags](#common-agent-flags).

`moat copilot` uses the `github` grant. Before creating the run, Moat checks that the stored GitHub credential can use Copilot. The container receives only Copilot/GitHub token placeholders; Moat's proxy injects the real GitHub token for GitHub API, Copilot API, and HTTPS git requests.

### Arguments

| Argument | Description |
|----------|-------------|
| `workspace` | Workspace directory (default: current directory) |
| `initial-prompt` | Text after `--` is passed to Copilot as an initial prompt (interactive mode) |

### Command-specific flags

| Flag | Description |
|------|-------------|
| `-p`, `--prompt TEXT` | Run non-interactive with prompt |
| `--allow-all` | Allow all Copilot tools, paths, and URLs without prompting. Default: `true`. |
| `--model MODEL` | Select the model to use. Overrides `copilot.model`. |
| `--context TIER` | Set context window tier (`default` or `long_context`). Overrides `copilot.context`. |
| `--reasoning-effort LEVEL` | Set reasoning effort level (`none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`). Overrides `copilot.reasoning_effort`. |
| `--experimental` | Enable Copilot CLI experimental features. |
| `--autopilot` | Start Copilot CLI in autopilot mode. |

### Examples

```bash
# One-time credential setup
moat grant github

# Interactive Copilot CLI
moat copilot

# In specific directory
moat copilot ./my-project

# Interactive with initial prompt
moat copilot -- "explain this codebase"

# Non-interactive with prompt
moat copilot -p "fix the failing tests"

# Select a model
moat copilot --model gpt-5.4

# Run in a git worktree
moat copilot --worktree=dark-mode --prompt "implement dark mode"
```

---

## moat codex

Run OpenAI Codex CLI in a container.

```
moat codex [workspace] [flags] [-- initial-prompt]
```

In addition to the command-specific flags below, `moat codex` accepts all [common agent flags](#common-agent-flags).

### Arguments

| Argument | Description |
|----------|-------------|
| `workspace` | Workspace directory (default: current directory) |
| `initial-prompt` | Text after `--` is passed to Codex as an initial prompt (interactive mode) |

### Command-specific flags

| Flag | Description |
|------|-------------|
| `-c`, `--continue` | Continue the most recent saved conversation for this workspace. Requires session persistence; see the agent guide. |
| `-p`, `--prompt TEXT` | Run non-interactive with prompt |
| `--noyolo` | Keep Codex's own approval prompts and sandbox enabled. By default moat turns both off (`approval_policy = "never"`, `sandbox_mode = "danger-full-access"` in the generated `~/.codex/config.toml`), because the container is already the isolation boundary and Codex's sandbox blocks the network the moat proxy provides. Same meaning as `--noyolo` on `moat claude`. |
| `--full-auto` | Deprecated, hidden. `--full-auto=false` is treated as `--noyolo`; `--full-auto=true` is a no-op. The Codex CLI removed this flag from its interactive mode and deprecated it on `codex exec`. |

### Examples

```bash
# Interactive Codex CLI
moat codex

# In specific directory
moat codex ./my-project

# Interactive with initial prompt (Codex stays open)
moat codex -- "testing"
moat codex ./my-project -- "explain this codebase"

# Non-interactive with prompt (exits when done)
moat codex -p "explain this codebase"
moat codex -p "fix the bug in main.py"

# With GitHub access
moat codex --grant github

# Named run
moat codex --name my-feature

# Run in a git worktree (non-interactive with prompt)
moat codex --worktree=dark-mode --prompt "implement dark mode"

# Force rebuild
moat codex --rebuild

# Require manual approval for each action
moat codex --noyolo
```

---

## moat gemini

Run Google Gemini CLI in a container.

```
moat gemini [workspace] [flags]
```

In addition to the command-specific flags below, `moat gemini` accepts all [common agent flags](#common-agent-flags).

### Arguments

| Argument | Description |
|----------|-------------|
| `workspace` | Workspace directory (default: current directory) |

### Command-specific flags

| Flag | Description |
|------|-------------|
| `-p`, `--prompt TEXT` | Run non-interactive with prompt |

Gemini does not have a `--noyolo` equivalent. The Gemini CLI does not expose a flag to skip confirmation prompts.

### Examples

```bash
# Interactive Gemini CLI
moat gemini

# In specific directory
moat gemini ./my-project

# Non-interactive with prompt
moat gemini -p "explain this codebase"
moat gemini -p "fix the bug in main.py"

# With GitHub access
moat gemini --grant github

# Named run
moat gemini --name my-feature

# Run in a git worktree (non-interactive with prompt)
moat gemini --worktree=dark-mode --prompt "implement dark mode"

# Force rebuild
moat gemini --rebuild
```

---

## moat pi

Run the [Pi coding agent](https://github.com/earendil-works/pi) in a container.

```
moat pi [workspace] [flags] [-- initial-prompt]
```

In addition to the command-specific flags below, `moat pi` accepts all [common agent flags](#common-agent-flags).

Pi has no credential of its own — it runs against your `anthropic`, `openai`, or `lunaroute` grant. When exactly one of those grants is configured it is used automatically; when more than one is configured you must choose one with `--provider` (or `pi.provider` in moat.yaml). Only the `anthropic`, `openai`, and `lunaroute` backends are supported today; any other value fails hard. If no supported grant is configured, `moat pi` exits before creating a container and tells you which grant to add. The `lunaroute` backend installs LunaRoute's Pi extension into the image; see [Running Pi](../guides/16-pi.md#lunaroute).

### Arguments

| Argument | Description |
|----------|-------------|
| `workspace` | Workspace directory (default: current directory) |
| `initial-prompt` | Text after `--` is passed to Pi as an initial prompt (interactive mode) |

### Command-specific flags

| Flag | Description |
|------|-------------|
| `-c`, `--continue` | Continue the most recent saved conversation for this workspace. Requires session persistence; see the agent guide. |
| `-p`, `--prompt TEXT` | Run non-interactive with prompt |
| `--provider NAME` | Model backend: `anthropic`, `openai`, or `lunaroute`. Overrides `pi.provider`; required when more than one of those grants is configured. |
| `--model PATTERN` | Model pattern to use (overrides `pi.model`). When unset, Moat selects the first available model for the chosen backend, ordered by model ID. |
| `--sync-logs` | Persist Pi session transcripts in `~/.moat/pi/sessions/<workspace-slug>/`. Off by default; enabled by `--continue` unless explicitly disabled. Overrides `pi.sync_logs`. Use `--sync-logs=false` to disable. |

### Examples

```bash
# Grant a backend, then run Pi (backend inferred from the single grant)
moat grant anthropic
moat pi

# In a specific directory
moat pi ./my-project

# Non-interactive with prompt
moat pi -p "explain this codebase"

# Force the OpenAI backend (e.g. when several grants are configured)
moat pi --provider openai

# Use LunaRoute
moat grant lunaroute
moat pi --provider lunaroute

# Pin a model
moat pi --provider anthropic --model claude-opus-4-8

# With GitHub access
moat pi --grant github

# Run in a git worktree (non-interactive with prompt)
moat pi --worktree=dark-mode --prompt "implement dark mode"

# Force rebuild
moat pi --rebuild
```

---

## moat wt

Create or reuse a git worktree for a branch and start a run in it.

```
moat wt <branch> [-- command]
```

The branch is created from HEAD if it doesn't exist. The worktree is created at `~/.moat/worktrees/<repo-id>/<branch>`.

Configuration is read from `moat.yaml` in the repository root. If a run is already active in the worktree, returns an error with instructions to stop it.

### Arguments

| Argument | Description |
|----------|-------------|
| `branch` | Branch name to create or reuse a worktree for |
| `command` | Command to run (overrides moat.yaml) |

### Flags

| Flag | Description |
|------|-------------|
| `-n`, `--name NAME` | Override auto-generated run name |
| `-g`, `--grant PROVIDER` | Inject credential (repeatable) |
| `-e KEY=VALUE` | Set environment variable (repeatable) |
| `--rebuild` | Force image rebuild |
| `--keep` | Keep container after completion |
| `--runtime` | Container runtime to use (`apple`, `docker`) |
| `--no-clipboard` | Disable host clipboard bridging for this run |
| `--no-sandbox` | Disable gVisor sandbox (Docker only) |
| `--no-prompt` | Never prompt to grant missing credentials; fail instead. Also set via `MOAT_NO_PROMPT=1`. |
| `--tty-trace FILE` | Capture terminal I/O to file for debugging |

`--grant` **replaces** `moat.yaml`'s configured grants rather than adding to them — this includes grants derived from [`agents:`](./02-moat-yaml.md#agents), the same as `moat run` (see above).

### Run naming

The run name is `{name}-{branch}` when `moat.yaml` has a `name` field, otherwise just `{branch}`.

### Worktree base path

Override the default worktree base path (`~/.moat/worktrees/`) with the `MOAT_WORKTREE_BASE` environment variable.

### Examples

```bash
# Start a run in a worktree for the dark-mode branch
moat wt dark-mode

# Run a specific command in the worktree
moat wt dark-mode -- make test

# List worktree-based runs
moat wt list

# Clean all stopped worktrees
moat wt clean

# Clean a specific worktree
moat wt clean dark-mode
```

### Subcommands

#### moat wt list

List worktree-based runs for the current repository. Equivalent to `moat list` filtered to worktree runs in the current repo.

```bash
moat wt list
```

#### moat wt clean

Remove worktree directories for stopped runs. Without arguments, cleans all stopped worktrees for the current repository. Never deletes branches.

`moat clean` also removes worktree directories as part of its broader cleanup. Use `moat wt clean` to target a specific branch or limit cleanup to worktrees.

```bash
moat wt clean [branch]
```

**Examples:**

```bash
# Clean all stopped worktrees for the current repo
moat wt clean

# Clean a specific worktree
moat wt clean dark-mode
```

---

## moat grant

Store credentials for injection into runs. See [Grants reference](./04-grants.md) for details on each provider, host matching rules, and credential sources.

```
moat grant <provider>[:<scopes>]
```

### Providers

| Provider | Description |
|----------|-------------|
| `github` | GitHub (gh CLI, env var, or PAT) |
| `claude` | Claude Code OAuth token |
| `anthropic` | Anthropic API key |
| `openai` | OpenAI (API key) |
| `gemini` | Google Gemini (Gemini CLI OAuth or API key) |
| `lunaroute` | LunaRoute API key (for `moat pi`) |
| `npm` | npm registries (.npmrc, `NPM_TOKEN`, or manual) |
| `aws` | AWS (IAM role assumption) |
| `oauth` | OAuth 2.0 (authorization code flow with PKCE) |

### moat grant github

GitHub credentials are obtained from multiple sources, in order of preference:

1. **Environment variable** -- Uses `GITHUB_TOKEN` or `GH_TOKEN` if set
2. **gh CLI** -- Uses token from `gh auth token` if available
3. **Personal Access Token** -- Interactive prompt for manual entry

```bash
moat grant github
```

### moat grant claude

Stores a Claude Code OAuth token. Presents a menu of OAuth token sources (setup-token, paste existing, or import from local Claude Code).

OAuth tokens are stored as `claude.enc`. See [Grants reference](./04-grants.md#anthropic--claude) for details.

```bash
moat grant claude
```

### moat grant anthropic

Stores an Anthropic API key. Reads from `ANTHROPIC_API_KEY` environment variable, or prompts interactively.

API keys are stored as `anthropic.enc`. Both credentials can coexist with `claude`.

```bash
moat grant anthropic
```

| Flag | Description |
|------|-------------|
| `--base-url <url>` | The key belongs to an Anthropic-compatible gateway at this endpoint, not to Anthropic |

`--base-url` changes three things: the `sk-ant-` prefix check is skipped (gateways issue keys in their own format), the key is validated against `<url>/v1/messages` instead of `api.anthropic.com` (only 401 and 403 count as failures, since a gateway serves its own model catalog), and the endpoint is recorded on the credential.

Any run using that credential is then pointed at the endpoint — `ANTHROPIC_BASE_URL` is set from it and the key is injected for its host, so the key never enters the container. A `claude.base_url` in `moat.yaml` overrides it. The key is deliberately not injected for `api.anthropic.com`, which Claude Code contacts regardless.

Pair it with `--profile` to keep a gateway key separate from a real Anthropic key:

```bash
moat grant anthropic --base-url https://gw.lunaroute.com --profile lunaroute
moat run --profile lunaroute -- claude
```

The models the gateway serves can live with the profile too, so they do not have to be repeated per project — see [Profile environment variables](./03-environment.md#profile-environment-variables).

### moat grant codex

Starts a separate ChatGPT/Codex login owned by Moat. The host Codex CLI must be
version 0.146.x or newer; Moat has verified 0.146.x through 0.160.x and warns,
but continues, on a newer 0.x release. A 1.x release is rejected. Moat does not
copy the user's normal Codex credential cache.

The login always uses Codex's device-code flow, which prints a link and a
one-time code rather than redirecting to a localhost callback, so the same
command works locally, over SSH, and on headless hosts.

```bash
moat grant codex
```

Revoke it with `moat revoke codex`. The credential is stored under an internal
versioned key, but `moat grant list` and `moat revoke` both use the name you
granted.

### moat grant openai

Stores an OpenAI API key. Reads from the `OPENAI_API_KEY` environment variable, or prompts interactively.

```bash
moat grant openai
```

### moat grant gemini

Stores a Google Gemini credential. Supports two authentication methods:

1. **Gemini CLI OAuth (recommended)** -- Imports OAuth tokens from your local Gemini CLI installation (`gemini`). Refresh tokens are stored for automatic access token renewal. If Gemini CLI credentials are detected, you are prompted to choose between OAuth import and API key.
2. **API key** -- Uses an API key from `aistudio.google.com/apikey`. Reads from `GEMINI_API_KEY` environment variable, or prompts interactively.

If no Gemini CLI credentials are found, falls directly to the API key prompt.

```bash
# Import from Gemini CLI or enter API key
moat grant gemini
```

### moat grant lunaroute

Stores a LunaRoute API key (`lr_...`) for [Pi](../guides/16-pi.md#lunaroute). Reads from the `LUNAROUTE_API_KEY` environment variable, or prompts interactively, then validates the key against `gw.lunaroute.com`.

```bash
moat grant lunaroute
```

### moat grant npm

Grant npm registry credentials. Auto-discovers registries from `~/.npmrc` and `NPM_TOKEN` environment variable.

```
moat grant npm [flags]
```

### Flags

| Flag | Description |
|------|-------------|
| `--host HOSTNAME` | Specific registry host (e.g., `npm.company.com`) |

### Examples

```bash
# Auto-discover registries from .npmrc
moat grant npm

# Add a specific registry
moat grant npm --host=npm.company.com
```

### moat grant mcp \<name\>

Store a credential for an MCP server.

```bash
moat grant mcp context7
```

The credential is stored as `mcp:<name>` (e.g., `mcp:context7`), mirroring the `oauth:<name>` convention, and can be referenced in moat.yaml. The deprecated `mcp-<name>` (hyphen) form is still accepted for existing grants.

**Interactive prompts:**
- Credential (hidden input)

**Storage:**
- `~/.moat/credentials/mcp:<name>.enc`

### moat grant oauth

Grant OAuth credentials for a service. Acquires tokens via a browser-based authorization code flow with PKCE.

```
moat grant oauth <name> [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `--url` | MCP server URL for OAuth discovery |
| `--auth-url` | OAuth authorization endpoint |
| `--token-url` | OAuth token endpoint |
| `--client-id` | OAuth client ID |
| `--client-secret` | OAuth client secret |
| `--scopes` | OAuth scopes (space-separated) |

Config resolution order: CLI flags, then `~/.moat/oauth/<name>.yaml`, then MCP discovery from `--url`.

#### Examples

```bash
# Auto-discover OAuth endpoints from an MCP server
moat grant oauth notion --url https://mcp.notion.com/mcp

# Provide endpoints directly
moat grant oauth linear \
    --auth-url https://linear.app/oauth/authorize \
    --token-url https://linear.app/api/oauth/token \
    --client-id your-client-id \
    --scopes "read write"
```

After a successful grant for a well-known server, the command prints a ready-to-paste shorthand:

```yaml
mcp:
  - linear
```

**Storage:**
- `~/.moat/credentials/oauth-<name>.enc`

### moat grant ssh

Grant SSH access to a specific host.

```
moat grant ssh --host <hostname>
```

### Flags

| Flag | Description |
|------|-------------|
| `--host HOSTNAME` | Host to grant access to (required) |

### Examples

```bash
moat grant ssh --host github.com
moat grant ssh --host gitlab.com
```

### moat grant aws

Grant AWS credentials via IAM role assumption.

```
moat grant aws --role=<ARN> [flags]
```

### Flags

| Flag | Description | Default |
|------|-------------|---------|
| `--role ARN` | IAM role ARN to assume (required) | -- |
| `--region REGION` | AWS region for API calls | `us-east-1` |
| `--session-duration DURATION` | Session duration (e.g., `1h`, `30m`, `15m`) | `15m` |
| `--external-id ID` | External ID for cross-account role assumption | -- |
| `--aws-profile PROFILE` | AWS shared config profile for role assumption (falls back to `AWS_PROFILE` env var) | -- |

### Examples

```bash
# Basic role assumption
moat grant aws --role arn:aws:iam::123456789012:role/AgentRole

# With explicit region
moat grant aws --role arn:aws:iam::123456789012:role/AgentRole --region us-west-2

# With custom session duration
moat grant aws --role arn:aws:iam::123456789012:role/AgentRole --session-duration 2h

# Cross-account with external ID
moat grant aws --role arn:aws:iam::987654321098:role/CrossAccountRole --external-id abc123

# Full example
moat grant aws \
    --role arn:aws:iam::123456789012:role/AgentRole \
    --region eu-west-1 \
    --session-duration 30m
```

### moat grant list

List effective credentials, including inherited grants. Shows each credential's source profile in the `SOURCE` column (`source` in JSON); `(default)` means the unscoped store. Uses the active profile, or the default store if no profile is set.

```
moat grant list
```

#### Examples

```bash
moat grant list
moat grant list --json
moat grant list --profile work
```

### moat grant show

Show details of a stored credential. Displays the provider, type, source, scopes, expiration, and a redacted token.

```
moat grant show <provider>
```

For SSH credentials, use `ssh:<host>` format.

#### Flags

| Flag | Description |
|------|-------------|
| `--show-token` | Reveal the full credential value (redacted by default) |

#### Examples

```bash
moat grant show github                    # Show GitHub credential details
moat grant show github --show-token       # Reveal the full token
moat grant show aws                       # Show AWS role configuration
moat grant show ssh:github.com            # Show SSH key details
moat grant show github --json             # Output as JSON
moat grant show github --profile myproj   # Show profile credential
```

#### Output fields

| Field | Description |
|-------|-------------|
| **Provider** | Provider name |
| **Type** | Credential type (token, oauth, api-key, role, key) |
| **Source** | How the credential was obtained (cli, env, pat, oauth) |
| **Scopes** | OAuth scopes, if applicable |
| **Granted** | When the credential was stored |
| **Expires** | Expiration time, or "never" |
| **Token** | Last 4 characters shown by default; full value with `--show-token` |

Provider-specific fields (AWS role ARN, region, session duration; SSH fingerprint and key path; npm registries) are shown when applicable.

### moat grant providers

List all available credential providers.

```bash
moat grant providers          # List all providers
moat grant providers --json   # Output as JSON
```

Output columns:

| Column | Description |
|--------|-------------|
| **PROVIDER** | Provider name (used with `moat grant <name>`) |
| **DESCRIPTION** | Brief description |
| **TYPE** | `builtin` or `custom` |

---

## moat revoke

Remove stored credentials. Operates on the active profile, or the default store if no profile is set.

For an inheriting profile, deletes any local credential and excludes the grant from inheritance. The parent's credential remains unchanged. Re-grant to enable the credential locally again.

```
moat revoke <provider>
```

### Examples

```bash
moat revoke github
moat revoke claude          # revokes OAuth token
moat revoke anthropic       # revokes API key
moat revoke npm
moat revoke ssh:github.com

# Revoke from a specific profile
moat revoke github --profile work
```

---

## moat profile list

List configured profiles and profiles created by granting credentials. Includes the unscoped store as `(default)` and marks the active profile for this invocation with `*`.

```bash
moat profile list
moat profile list --json
```

The table shows `NAME`, `ACTIVE`, `INHERITS`, and `STATUS`. Broken inheritance is reported per row so other profiles remain visible. Listing does not unlock credentials or print environment values. A named profile called `default` is distinct from the unscoped `(default)` store.

## moat profile show

Inspect a profile's parent, full inheritance lookup order, and effective environment variable names. Values and credential secrets are omitted. Without a name, inspect the active profile selected by `--profile` or `MOAT_PROFILE`, or the unscoped store when neither is set.

```bash
moat profile show work
moat profile show --profile work --json
moat grant list --profile work  # Inspect effective grants and their sources
```

Aliases: `profile ls` for list and `profile inspect` for show.

## moat profile reset

Clear a named profile's local credentials, SSH mappings, and inheritance exclusions. Keep its environment and inheritance settings. Inherited grants remain available; clearing exclusions makes previously excluded parent grants available again.

```bash
moat profile reset work
moat profile reset work --force  # Skip confirmation
```

Reset preserves profiles that have no explicit configuration entry, so they remain visible after their credentials are cleared.

## moat profile remove

Remove a named profile's settings and local credential store. Refuses to remove a profile that another profile inherits from; update or remove those children first.

```bash
moat profile remove work
moat profile remove work --force
```

Aliases: `profile rm`, `profile delete`. Remove and reset require an explicit name; `--profile` does not select the deletion target. Both prompt for confirmation unless `--force` is supplied and support `--dry-run`. Closed or empty stdin cancels without `--force`; scripts should pass that flag explicitly to skip the prompt. The prompt identifies an active target profile. A named profile called `default` can be removed; the unscoped store cannot be removed with these commands. They change local storage only, without revoking upstream tokens or changing existing runs.

Interrupted operations can leave private `.profile-clear-*` recovery directories under `~/.moat/credentials/profiles/` (or the corresponding `MOAT_HOME` location). These are omitted from profile listings. Inspect them before manual cleanup: a failed rollback may leave the only copy of the credentials there.

---

## moat profile create

Create a credential profile, optionally inheriting grants and environment variables from a parent.

```bash
moat profile create <name> [--inherit <parent> | --inherit-default]
```

| Flag | Description |
|------|-------------|
| `--inherit NAME` | Inherit from an existing named profile |
| `--inherit-default` | Inherit from the default credential store |

The flags are mutually exclusive. Without either flag, the profile is isolated. Existing destination names, unknown parents, and inheritance cycles are errors. `--profile` and `MOAT_PROFILE` do not choose the parent.

```bash
moat profile create client --inherit-default
moat grant oauth sentry --profile client
moat grant list --profile client
```

See [Inherit and override](./04-grants.md#inherit-and-override) for lookup, refresh, and revocation behavior.

---

## moat logs

View container logs.

```
moat logs [flags] [run]
```

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name (default: most recent) |

### Flags

| Flag | Description |
|------|-------------|
| `-n`, `--lines N` | Show last N lines (default: 100) |
| `-f`, `--follow` | Stream new log lines as they are written (exit with `Ctrl+C`) |

### Examples

```bash
# Most recent run
moat logs

# By name
moat logs my-agent

# By ID
moat logs run_a1b2c3d4e5f6

# Last 50 lines
moat logs -n 50

# Follow logs from a running container
moat logs -f my-agent

# Show last 20 lines, then follow
moat logs -n 20 -f my-agent
```

---

## moat trace

View execution traces and network requests.

```
moat trace [flags] [run]
```

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name (default: most recent) |

### Flags

| Flag | Description |
|------|-------------|
| `--network` | Show network requests instead of spans |
| `-v`, `--verbose` | Show headers and bodies (requires `--network`) |

### Examples

```bash
# Execution spans
moat trace

# Network requests
moat trace --network

# Network with details
moat trace --network -v

# By name or ID
moat trace --network my-agent
moat trace --network run_a1b2c3d4e5f6
```

---

## moat audit

Verify audit log integrity.

```
moat audit [flags] <run>
```

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name |

### Flags

| Flag | Description |
|------|-------------|
| `-e`, `--export FILE` | Export proof bundle |
| `--trusted-key FILE` | Public key of the trusted signer (PEM `PUBLIC KEY`, hex Ed25519 key, or the signer's key file). Attestations not signed by this key fail verification. |

### Examples

```bash
# Verify by name or ID
moat audit my-agent
moat audit run_a1b2c3d4e5f6

# Export proof bundle
moat audit run_a1b2c3d4e5f6 --export proof.json
```

---

### moat audit verify

Verify an exported proof bundle.

```
moat audit verify [flags] <file>
```

Attestations are valid only when signed by the key given with `--trusted-key`. The key stored inside an attestation is not a trust source. Without `--trusted-key`, a bundle that has attestations fails verification.

### Flags

| Flag | Description |
|------|-------------|
| `--trusted-key <file>` | Public key of the trusted signer. Accepts a PEM `PUBLIC KEY` file, a hex-encoded Ed25519 public key, or the signer's key file. |

### Examples

```bash
moat audit verify proof.json --trusted-key signer.pub
```

---

## moat list

List all runs.

```
moat list
```

### Output columns

| Column | Description |
|--------|-------------|
| NAME | Run name |
| RUN ID | Unique identifier |
| RUNTIME | Container runtime (docker, apple) |
| STATE | running, stopped, failed |
| AGE | Time since run was created |
| WORKTREE | Branch name (appears when any run has a worktree) |
| ENDPOINTS | Exposed services (from ports) |

The WORKTREE column appears when any run has a worktree branch. To show only worktree runs for the current repository, use `moat wt list`.

---

## moat open

Open a running agent's endpoint in your browser.

```
moat open [agent] [endpoint] [flags]
```

With no arguments, opens the discovery index listing every running agent and its endpoints. With an agent name, opens that agent's page; add an endpoint name to open a specific endpoint directly.

When no agent is given, moat uses the agent named in the current directory's `moat.yaml`, or the only running agent if there's exactly one.

The resolved URL is always printed, so it still works on a headless or SSH session where no browser is available.

### Arguments

| Argument | Description |
|----------|-------------|
| `agent` | Agent name. Optional — defaults from the current directory's `moat.yaml`, or the sole running agent. |
| `endpoint` | Endpoint name from `ports:`. Optional. |

### Flags

| Flag | Description |
|------|-------------|
| `-p`, `--print` | Print the URL without opening a browser |

### Examples

```bash
# Index of every running agent and endpoint
moat open

# The "my-app" agent (its endpoint index, or its sole endpoint)
moat open my-app

# my-app's "web" endpoint
moat open my-app web

# Print the URL without launching a browser
moat open --print my-app
```

---

## moat status

Show high-level system status summary.

```
moat status
```

### Output sections

- **Runtime**: Available container runtimes (shows all available, e.g., "docker, apple")
- **Active Runs**: Currently running containers with age, disk usage, and endpoints
- **Summary**: Counts and disk usage for stopped runs and cached images
- **Health**: Warnings about stopped runs and orphaned containers

### Active Runs columns

| Column | Description |
|--------|-------------|
| NAME | Run name |
| RUN ID | Unique run identifier |
| RUNTIME | Container runtime (docker or apple) |
| AGE | Time since run was created |
| DISK | Disk usage in MB |
| ENDPOINTS | Exposed services (from ports) |

### JSON output

With `--json`, emits a single object:

| Field | Type | Description |
|-------|------|-------------|
| runtimes | string[] | Available container runtimes |
| active_runs | object[] | Currently active runs |
| active_runs[].name | string | Run name |
| active_runs[].id | string | Run ID |
| active_runs[].runtime | string | Container runtime (empty for legacy runs) |
| active_runs[].state | string | Run state |
| active_runs[].age | string | Human-readable age |
| active_runs[].disk_mb | integer | Disk usage in MB (-1 if unknown) |
| active_runs[].endpoints | string | Comma-separated endpoint names (omitted when empty) |
| images | object[] | Cached container images |
| images[].tag | string | Image tag |
| images[].runtime | string | Container runtime |
| images[].size | integer | Image size in bytes |
| images[].created | string | RFC 3339 timestamp |
| health | object[] | Health warnings |
| health[].status | string | "ok" or "warning" |
| health[].message | string | Description |
| total_disk_bytes | integer | Total disk usage in bytes |

For detailed information about all runs, use `moat list`.
For image details, use `moat system images`

---

## moat stop

Stop a running container.

```
moat stop [run]
```

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name (default: most recent running) |

If a name matches multiple runs, runs that have already stopped or failed are ignored. If one active run remains, it is stopped; if several remain, you'll be prompted to confirm stopping all of them.

### Examples

```bash
# Stop most recent
moat stop

# Stop by name
moat stop my-agent

# Stop by ID
moat stop run_a1b2c3d4e5f6
```

---

## moat exec

Run a command inside a running container.

```
moat exec <run> -- <command> [args...]
```

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name |
| `command` | Command and arguments to execute (after `--`) |

The exit code from the executed command is forwarded to the caller. If stdin is piped, it is forwarded to the command.

### Examples

```bash
# Run a command
moat exec run_a1b2c3d4e5f6 -- echo hello

# List workspace files
moat exec run_a1b2c3d4e5f6 -- ls /workspace

# Pipe data to a command
echo "data" | moat exec run_a1b2c3d4e5f6 -- cat

# Run a shell command
moat exec run_a1b2c3d4e5f6 -- sh -c "ps aux"
```

---

## moat join

Launch a second agent inside a running container, reusing its workspace, grants, and credentials.

```
moat join [run] <agent> [flags]
```

`moat join` is the run-first counterpart to `moat exec`: where `exec` runs an arbitrary command, `join` resolves an agent provider by name, constructs its standard in-container invocation, and execs it into the existing container. The original run owns the container lifecycle — stopping the run tears down the container and any joined agents.

The agent must be one moat actually provisioned into the target container — either the agent the run was started with, or one listed in that project's `agents:` (see [`agents:`](./02-moat-yaml.md#agents)). `moat join run_a1b2c3d4e5f6 codex` works against a container started by `moat claude` only when that project's `moat.yaml` also lists `codex` in `agents:`.

Interactive Codex joins use `--no-daemon` when the installed Codex CLI supports it. Each joined client runs its own embedded server, avoiding feature mismatches with the primary session's background server. Older Codex versions launch without this flag; headless joins use `codex exec`.

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name of the target (must be in the running state). May be omitted — see below. |
| `agent` | Agent to launch (`claude`, `codex`, …) |

#### Inferring the run

When `run` is omitted, `moat join <agent>` picks it for you:

1. Only runs in the `running` state are candidates.
2. Candidates are narrowed to runs that can host `<agent>` — the run's provisioned-agent set includes it.
3. If any candidate's workspace matches the current directory, only those are offered. Otherwise every running, capable run is offered, and moat says so — attaching outside the current workspace uses that run's grants and network policy.
4. One remaining candidate in the current workspace attaches directly. Otherwise moat prints a numbered table (newest run first) and prompts for a choice; the table and prompt are written to stderr, so `moat join claude | tee log` still shows the picker even though stdin is a TTY. Piped or non-interactive input with more than one candidate is an error listing the run IDs, rather than a prompt.

If the single positional argument names both a known agent and a run, it resolves as the agent — moat warns and shows the two-argument form to target the run instead.

### Flags

| Flag | Description |
|------|-------------|
| `-c`, `--continue` | Continue the most recent conversation |
| `-r`, `--resume ID` | Resume a specific session by ID |
| `-p`, `--prompt TEXT` | Run with a prompt (non-interactive; exits when done) |

`--continue` and `--resume` are mutually exclusive.

Without `--prompt`, the join session is interactive: stdin, stdout, and stderr are connected to the terminal, and the status footer shows `joined · N` to indicate the session role and index.

### Examples

```bash
# Interactive join — second claude session in the same workspace
moat join run_a1b2c3d4e5f6 claude

# Join and continue the most recent conversation
moat join run_a1b2c3d4e5f6 claude --continue

# Headless join — run a prompt and exit
moat join run_a1b2c3d4e5f6 claude -p "summarize the diff"

# Identify the run by name
moat join my-feature claude

# Infer the run from the current workspace
moat join claude

# Join codex into a container provisioned with agents: [claude, codex]
moat join run_a1b2c3d4e5f6 codex
```

---

## moat destroy

Remove a stopped run and its artifacts.

```
moat destroy [run] [flags]
```

### Arguments

| Argument | Description |
|----------|-------------|
| `run` | Run ID or name (default: most recent stopped) |

### Flags

| Flag | Description |
|------|-------------|
| `-f`, `--force` | Destroy even if a volume-mode run has no extraction snapshot |

If a name matches multiple runs, you'll be prompted to confirm destroying all of them.

For volume-mode runs, the workspace lives only in the Docker named volume. Destroying such a run without first capturing a snapshot permanently deletes the agent's work. The command refuses unless an extraction snapshot exists; pass `-f`/`--force` to override.

### Examples

```bash
# Destroy by name
moat destroy my-agent

# Destroy by ID
moat destroy run_a1b2c3d4e5f6

# Destroy a volume-mode run even without an extraction snapshot
moat destroy --force run_a1b2c3d4e5f6
```

---

## moat clean

Clean up stopped runs, unused images, and worktree directories.

```
moat clean [flags]
```

Removes stopped runs, unused moat images, orphaned networks, and worktree directories for stopped runs. Worktree cleanup requires running from inside a git repository.

### Flags

| Flag | Description |
|------|-------------|
| `-f`, `--force` | Skip the confirmation prompt. Does **not** remove volume-mode runs that lack an extraction snapshot — those are skipped to protect un-extracted work. |
| `--force-volumes` | Also remove volume-mode runs that have no extraction snapshot. This deletes the workspace volume and loses all agent changes. |
| `--dry-run` | Show what would be removed |

Volume-mode runs hold the agent's only copy of its work in a Docker named volume. `moat clean` skips such runs unless they have an extraction snapshot, even with `--force`, and **exits non-zero** when it skips any (so scripts can detect it). Snapshot them first (`moat snapshot <run>`), or pass `--force-volumes` to discard them.

### Examples

```bash
# Interactive cleanup
moat clean

# Skip the confirmation prompt (still protects un-extracted volume runs)
moat clean -f

# Also remove un-extracted volume runs (destroys their workspace volumes)
moat clean --force-volumes

# Preview cleanup
moat clean --dry-run
```

To clean a single branch's worktree, use `moat wt clean <branch>`.

---

## moat volumes

Manage persistent volumes.

These commands manage **`type: bind`** volumes (the default): host directories at `~/.moat/volumes/<agent-name>/<volume-name>/` that persist across runs for the same agent name, created automatically when `moat.yaml` specifies a `volumes:` section.

A `type: volume` entry is a native Docker named volume (`moat_<agent-name>_<volume-name>`) and is **not** managed by these commands — list it with `docker volume ls` and remove it with `docker volume rm`. See [moat.yaml › Volumes](./02-moat-yaml.md#volumes) for the difference.

### moat volumes ls

List managed volumes.

```
moat volumes ls
```

### moat volumes rm

Remove all volumes for an agent.

```
moat volumes rm <agent-name> [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `-f`, `--force` | Skip confirmation prompt |

#### Examples

```bash
moat volumes rm my-agent
moat volumes rm my-agent --force
```

### moat volumes prune

Remove all managed volumes.

```
moat volumes prune [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `-f`, `--force` | Skip confirmation prompt |

#### Examples

```bash
moat volumes prune
moat volumes prune --force
```

---

## moat snapshot

Create and manage workspace snapshots.

When called with a run argument, creates a manual snapshot. Use subcommands to list, prune, or restore snapshots. All snapshot commands accept a run ID or name.

```
moat snapshot <run> [flags]
```

### Flags

| Flag | Description |
|------|-------------|
| `--label TEXT` | Optional label for the snapshot |

### Volume-mode behavior

For volume-mode runs (`workspace.mode: volume`), `moat snapshot` captures `/workspace` from the Docker named volume rather than from the host directory. The snapshot includes `.git` (so commits the agent made inside the container are preserved). This is the primary way to extract changes from a volume-mode run.

### Examples

```bash
moat snapshot my-agent
moat snapshot run_a1b2c3d4e5f6
moat snapshot run_a1b2c3d4e5f6 --label "before refactor"
```

### moat snapshot list

List snapshots for a run.

```
moat snapshot list <run>
```

#### Examples

```bash
moat snapshot list my-agent
moat snapshot list run_a1b2c3d4e5f6 --json
```

### moat snapshot prune

Remove old snapshots, keeping the newest N. The pre-run snapshot is always preserved.

```
moat snapshot prune <run> [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `--keep N` | Keep N most recent (default: 5) |
| `--dry-run` | Preview what would be deleted |

#### Examples

```bash
moat snapshot prune my-agent --keep 3
moat snapshot prune run_a1b2c3d4e5f6 --dry-run
```

### moat snapshot restore

Restore workspace from a snapshot. If no snapshot ID is given, restores the most recent. A safety snapshot is created before in-place restores.

```
moat snapshot restore <run> [snapshot-id] [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `--to DIR` | Extract to a different directory instead of restoring in-place |

#### Volume-mode restriction

In-place restore is blocked for volume-mode runs. The purpose of volume mode is to prevent writes back to the host, so restoring directly would defeat it. Use `--to` to extract the snapshot to a directory outside the run:

```bash
moat snapshot restore run_a1b2c3d4e5f6 --to ~/output
```

Then fetch the agent's commits into your repository:

```bash
git -C ~/myrepo fetch ~/output
```

#### Examples

```bash
moat snapshot restore my-agent
moat snapshot restore run_a1b2c3d4e5f6 snap_abc123
moat snapshot restore run_a1b2c3d4e5f6 --to /tmp/recovery
```

---

## moat proxy

Manage the proxy daemon. The proxy daemon is a long-lived process that handles credential injection, MCP relay, and hostname routing for all runs. It starts automatically when you run `moat run` and shuts down after 5 minutes idle (no active runs).

When called without a subcommand, shows the current proxy status.

### moat proxy start

Start the proxy daemon in the foreground. The daemon serves both the credential-injecting proxy and the routing reverse proxy on a single port.

This is primarily useful for debugging. In normal use, the daemon auto-starts on `moat run`.

```
moat proxy start [flags]
```

### Flags

| Flag | Description |
|------|-------------|
| `-p`, `--port N` | Proxy listen port (default: 8080) |

### Examples

```bash
moat proxy start
moat proxy start --port 9000
```

### moat proxy stop

Send a shutdown request to the proxy daemon via its Unix socket (`~/.moat/proxy/daemon.sock`). The daemon drains active connections before exiting.

```
moat proxy stop
```

### moat proxy status

Show daemon status: PID, proxy port, uptime, active run count, and registered routes.

```
moat proxy status
```

### moat proxy restart

Stop the running proxy daemon and start a fresh one from the current binary. Use this to adopt a newer `moat` binary without waiting for the idle timeout.

The restart holds the daemon spawn lock across the entire stop and start sequence. Health monitors from active runs block on that lock until the new daemon is healthy, so an active run cannot resurrect the old daemon in the gap. The proxy port is preserved so existing containers keep working.

```
moat proxy restart
```

---

## moat github

Manage the GitHub repositories the current project's runs may change when `moat.yaml` sets [`github.scope: workspace`](./02-moat-yaml.md#githubscope). See [Scoping GitHub access to the workspace](../guides/19-github-scope.md).

These commands act on the current project: the nearest directory at or above the current one that has recorded approvals, else the nearest one that contains `moat.yaml`, else the current directory. They make no network requests.

### moat github / moat github repos

```
moat github
moat github repos
```

Show the project's scope and its repositories: approved, pending (found but not approved), and approved but no longer in the workspace.

```
$ moat github
Project: /Users/me/code/moat
Scope:   workspace (since 2026-11-02)
Other repositories: read-only

REPOSITORY         STATUS    FOUND IN
acme/payments      pending   ./scratch/payments (origin)
majorcontext/keep  approved  ./keep (origin)
majorcontext/moat  approved  ./ (origin)

Pending repositories are read-only. Approve one with: moat github allow OWNER/REPO
```

When the project is not scoped, it lists the repositories a scoped run would approve.

### moat github allow

```
moat github allow <owner/repo>...
```

Approve repositories for the project. An approved repository is writable by scoped runs whether or not it is checked out in the workspace. Approving does not turn the scope on.

### moat github forget

```
moat github forget <owner/repo>...
moat github forget --all
```

Revoke approved repositories; the project stays scoped. With `--all`, delete the project's approvals and its lock. If `moat.yaml` still sets `github.scope: workspace`, the next run approves the repositories it finds, as on a first run.

| Flag | Description |
|------|-------------|
| `--all` | Forget every approval and unlock the project |

### moat github policy

```
moat github policy
```

Print the Keep rule file the proxy evaluates for the project's runs, with the approved repositories and their cached GitHub IDs filled in. A run merges any `network.keep_policy` rules into the same file; they are not shown.

---

## moat device

Inspect serial devices attached to this machine and manage which ones runs may use. See
[Serial devices](../guides/18-serial-devices.md). With no subcommand, `moat device` lists.

### moat device list

List attached serial devices with their USB IDs and pin state.

```bash
moat device list
```

```
DEVICE                   USB ID     IFACE  SERIAL NUMBER  PIN    DESCRIPTION
/dev/cu.usbserial-14220  10c4:ea60  -      0001           esp32  CP2102 USB to UART Bridge
```

The `IFACE` column shows the USB interface number for a port of a multi-UART bridge —
the value for `match.interface` in moat.yaml — and `-` for single-UART devices.

The `PIN` column shows the device name a device is approved under, `-` if it is not
pinned, or `MISMATCH (<name>)` when a device of the same model as a pin is attached but is
not the pinned unit — the case a run rejects.

Pins whose device is not attached are listed separately.

USB devices with no serial interface (SDR dongles, keyboards, storage) are listed in a
separate section — they cannot go through `devices:`, which only brokers serial hardware.
The section exists so a plugged-in device is visibly detected rather than appearing to be
missed; it does not imply an alternative route into the container.

### moat device forget

Forget a device pin so the next run approves whatever is attached.

```bash
moat device forget <name>
```

Use after deliberately swapping hardware.

### moat device rename

Move a pin to a different name, keeping the approved hardware.

```bash
moat device rename <old> <new>
```

Use after changing a `name:` under `devices:` in moat.yaml. Without it the new name is
unpinned — the next run approves the device again under that name, and the old pin stays
behind for the same hardware.

Renaming onto a name that is already pinned fails; `moat device forget` that name first if
you mean to replace it.

---

## moat deps

Manage dependencies. See [Dependencies](./06-dependencies.md) for details on the dependency system.

### moat deps list

List available dependencies from the registry.

```
moat deps list [flags]
```

### Flags

| Flag | Description |
|------|-------------|
| `--type TYPE` | Filter by dependency type (runtime, npm, apt, github-binary, go-install, uv-tool, custom, meta) |

### moat deps info

Show detailed information about a dependency.

```
moat deps info <name>
```

### Examples

```bash
# List all dependencies
moat deps list

# List only runtimes
moat deps list --type runtime

# List npm packages
moat deps list --type npm

# Show details for node
moat deps info node

# Show details for a meta dependency
moat deps info go-extras
```

---

## moat system

Low-level system commands.

### moat system images

List moat-managed container images across all available runtimes.

```
moat system images
```

#### Output columns

| Column | Description |
|--------|-------------|
| IMAGE ID | Short image identifier |
| TAG | Image tag |
| RUNTIME | Container runtime (docker, apple) |
| SIZE | Image size in MB |
| CREATED | Time since image was created |

#### JSON output

With `--json`, emits an array of objects:

| Field | Type | Description |
|-------|------|-------------|
| id | string | Full image ID |
| tag | string | Image tag |
| size | integer | Image size in bytes |
| created | string | RFC 3339 timestamp |
| runtime | string | Container runtime (docker, apple) |

### moat system containers

List moat containers across all available runtimes.

```
moat system containers
```

#### Output columns

| Column | Description |
|--------|-------------|
| CONTAINER ID | Container identifier |
| NAME | Container name |
| RUNTIME | Container runtime (docker, apple) |
| STATUS | Container status (running, exited, etc.) |
| CREATED | Time since container was created |

#### JSON output

With `--json`, emits an array of objects:

| Field | Type | Description |
|-------|------|-------------|
| id | string | Container ID |
| name | string | Container name |
| image | string | Image name |
| status | string | Container status (running, exited, created) |
| created | string | RFC 3339 timestamp |
| runtime | string | Container runtime (docker, apple) |

### moat system clean-temp

Clean up orphaned temporary directories.

```
moat system clean-temp [flags]
```

Moat creates temporary directories in `/tmp` for AWS credentials, Claude configuration, and Codex configuration. These are normally cleaned up when a run completes, but may accumulate if moat crashes.

This command scans for and removes temporary directories matching these patterns:
- `moat-aws-*` - AWS credential helper directories
- `agentops-aws-*` - AWS credential helper directories (legacy)
- `moat-claude-staging-*` - Claude configuration staging directories
- `moat-codex-staging-*` - Codex configuration staging directories
- `moat-npm-*` - npm credential configuration directories

Only directories older than `--min-age` are removed.

#### Flags

| Flag | Description |
|------|-------------|
| `--min-age DURATION` | Minimum age of temp directories to clean (default: 1h) |
| `--dry-run` | Show what would be cleaned without removing anything |
| `-f`, `--force` | Skip confirmation prompt |

#### Examples

```bash
# Show orphaned temp directories (dry run)
moat system clean-temp --dry-run

# Clean directories older than 24 hours
moat system clean-temp --min-age=24h

# Clean with automatic confirmation
moat system clean-temp --force

# Clean directories older than 1 week
moat system clean-temp --min-age=168h
```

---

## moat doctor

Diagnostic information about the Moat environment.

```
moat doctor [flags]
```

Shows version, container runtime status, credential status, Claude Code configuration, and recent runs. All sensitive information is automatically redacted.

### Flags

| Flag | Description |
|------|-------------|
| `-v`, `--verbose` | Show verbose output including JWT claims |

### Examples

```bash
moat doctor
moat doctor --verbose
```

### Subcommands

#### moat doctor claude

Diagnose Claude Code authentication and configuration issues in moat containers.

```
moat doctor claude [flags]
```

Compares your host Claude Code configuration against what's available in moat containers to identify authentication problems. Checks host `~/.claude.json` fields, credential status (OAuth vs API key, expiration), and field mapping via the host config allowlist.

With `--test-container`, runs three progressive validation levels that short-circuit on failure:

1. **Direct API call** -- verifies the stored token is valid by calling the Anthropic API from the host
2. **Proxy injection** -- spins up a TLS-intercepting proxy and verifies it replaces placeholder credentials with real ones
3. **Container test** -- launches a real moat container for full end-to-end verification

If level 1 fails (bad token), levels 2 and 3 are skipped. If level 2 fails (proxy issue), level 3 is skipped. This tells you exactly which layer is broken.

**Flags:**

| Flag | Description |
|------|-------------|
| `--verbose` | Show full configuration diff and all checked fields |
| `--json` | Output results as JSON for scripting |
| `--test-container` | Run progressive token validation and container auth test (~$0.0001 per level) |

**Exit codes:**

| Code | Meaning |
|------|---------|
| 0 | All checks passed |
| 1 | Configuration issues detected |
| 2 | Token validation or container authentication test failed (`--test-container` only) |

**Examples:**

```bash
# Basic diagnostics
moat doctor claude

# Full field-level diff
moat doctor claude --verbose

# JSON output for scripting
moat doctor claude --json

# End-to-end container auth test
moat doctor claude --test-container

# Combine flags
moat doctor claude --test-container --verbose
```

---

## moat version

Print the version of moat.

```
moat version
```

---

## moat tty-trace

Capture and analyze terminal I/O for debugging TUI rendering issues.

Use the `--tty-trace` flag with `moat claude`, `moat run -i`, or `moat wt` to capture traces, then analyze them with `moat tty-trace analyze`.

### moat tty-trace analyze

Analyze a terminal I/O trace file.

```
moat tty-trace analyze <trace-file> [flags]
```

#### Flags

| Flag | Description |
|------|-------------|
| `--decode` | Decode and display all control sequences |
| `--find-clears` | Find screen clear operations |
| `--find-resize-issues` | Find potential resize timing issues |
| `--resize-window N` | Time window in ms for resize issue detection (default: 100) |

#### Examples

```bash
# Capture a trace during a Claude session
moat claude --tty-trace=session.json

# Decode all control sequences
moat tty-trace analyze session.json --decode

# Find resize timing issues
moat tty-trace analyze session.json --find-resize-issues
```
