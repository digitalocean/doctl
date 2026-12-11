/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/digitalocean/doctl/internal/agentproxy/opencode"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
)

// Primary cobra command name and user-facing CLI prefix for Managed Agents
// Runtime Services (M.A.R.S). Viper keys stay under agents.* via agentsNS.
const (
	agentCmdName = "harness-runtime"
	agentCLI     = "doctl " + agentCmdName

	// agentPublicPreviewTermsURL is the Public Preview Terms link shown next to
	// create/launch, matching the console "Public Preview Terms" affordance.
	// ACK is not required; creating a session is enough. Shown when ListSessions
	// is empty (first Harness session), then remembered locally per account UUID
	// so it is not repeated.
	agentPublicPreviewTermsURL = "https://www.digitalocean.com/legal/managed-agents-runtime-services-public-preview"

	// agentPublicPreviewTermsSeenKey is a config.yaml string-slice of user keys
	// (user:<uuid> or context:<name>) that have already been shown the notice.
	agentPublicPreviewTermsSeenKey = "agents-public-preview-terms-seen"
)

const agentsRootHelpMD = `**Managed Agents Runtime Services (M.A.R.S)** — run a coding agent (Claude Code, OpenCode, Codex, …) in a DigitalOcean sandbox.

Currently in **public preview**. [Public Preview Terms](` + agentPublicPreviewTermsURL + `).

Two verbs cover the lifecycle, split on whether you want to watch:

- ` + "`launch`" + ` puts you in a session — creating it first if you gave it something to create from, or attaching to one you already have.
- ` + "`create`" + ` makes a session and leaves it alone, for scripts and agents.

Create a session and land in the chat:
` + "```bash\n" + agentCLI + ` launch \
  --harness claude-code \
  --gh-repo owner/repo \
  --prompt "Review the README"
` + "```\n\n" + `Or create without attaching, then open it later:
` + "```bash\n" + agentCLI + ` create \
  --harness claude-code \
  --gh-repo owner/repo \
  --prompt "Review the README"
` + agentCLI + ` launch my-session
` + "```\n\n" + `Session commands accept a session ID or an exact unique name.

**Renamed in recent betas.** ` + "`open-harness-runtime`" + ` is now ` + "`harness-runtime`" + ` (also ` + "`agent`" + `, ` + "`agents`" + `, ` + "`ohr`" + `). ` + "`start`" + ` / ` + "`run`" + ` are now ` + "`create`" + ` (both still work). ` + "`attach`" + ` is now ` + "`launch`" + ` (also ` + "`up`" + ` / ` + "`chat`" + ` / ` + "`attach`" + `; interactive only — scripts should use ` + "`create`" + `). ` + "`destroy`" + ` is now ` + "`remove`" + ` (still accepted as ` + "`destroy`" + ` / ` + "`rm`" + `).`

const agentsCreateHelpMD = `Create a hosted session, wait until it is ready, optionally send ` + "`--prompt`" + `, and print a ready summary. It never opens the chat — that is ` + "`" + agentCLI + " launch`" + `, which is the only difference between the two commands. Open the session later with ` + "`" + agentCLI + " launch <session>`" + `.

Provide exactly one of:

- a **manifest** — as a positional path, or with ` + "`--spec`" + ` / ` + "`-f`" + ` / ` + "`--file`" + ` (` + "`-`" + ` reads stdin). With none of these, ` + "`./agents.yaml`" + ` is used when it exists.
- ` + "`--harness`" + ` — opencode, claude-code, codex, codex-agentapi, openhands, hermes, or minimax-code (builds the manifest for you). ` + "`codex`" + ` is the Codex CLI, with the agent loop run by DigitalOcean; ` + "`codex-agentapi`" + ` is OpenAI's sandbox-provider model, where the loop and session state live at OpenAI and DigitalOcean supplies only the sandbox (and which checkpoint, fork, and rollback do not cover).
- ` + "`--from-config`" + ` — an existing Agent Config, by name or ID (` + "`--name`" + ` required)

These four are equivalent:
` + "```bash\n" + agentCLI + ` create                       # uses ./agents.yaml
` + agentCLI + ` create agents.yaml
` + agentCLI + ` create -f agents.yaml
` + agentCLI + ` create --spec agents.yaml
` + "```\n\n" + `**How the session is created.** A manifest or ` + "`--harness`" + ` creates the session's sandbox with ` + "`POST /v2/sandboxes`" + ` and its ` + "`agent`" + ` object, on the template that carries the agent (` + "`coding-<harness>`" + ` unless the manifest sets ` + "`template`" + `). The sandbox ID is the session ID. The manifest is split into the agent object (` + "`model`, `permissions`, `secrets`, `tools`, `skills`, `system_prompt`, ...`" + `) and the sandbox fields (` + "`template`, `size_slug`, `env`, `egress`, `network`, `workspace_id`, `ingress_ports`" + `). A manifest key with no home in that request is refused by name rather than dropped: ` + "`name`" + ` (a sandbox has no name, so ` + "`--name`" + ` is refused too), ` + "`repos`" + ` (so ` + "`--gh-repo`" + ` too) and the legacy ` + "`apiVersion`" + ` envelope. ` + "`env`" + ` values are handed to the agent as secrets. Two kinds stay on the harness API: ` + "`--from-config`" + ` (a config is a harness resource, and it is the only source that takes ` + "`--name`" + ` and ` + "`--workspace`" + `), and a session with no agent (` + "`--template sandbox`" + `). So does a manifest that sets ` + "`HARNESS_INFERENCE_MODEL`" + ` without a key, for which the harness mints a DigitalOcean Inference key: ` + "`--harness openhands`" + ` and ` + "`--harness hermes`" + ` by default. ` + "`doctl sandbox create`" + ` makes the same sandbox without ` + "`agent`" + `.

With a manifest or ` + "`--harness`" + `, optionally pass ` + "`--gh-repo`" + ` (only where the harness API creates the session, as above) and ` + "`--prompt`" + `. Example:
` + "```bash\n" + agentCLI + ` create --harness claude-code --gh-repo owner/repo --prompt "Review the README"
` + "```\n\n" + `With ` + "`--gh-repo`" + `, doctl clones the repository (shallow, over HTTPS) into ` + "`/workspace/<repo>`" + ` once the session is ready and before ` + "`--prompt`" + ` is sent, waiting up to 10 minutes. If the clone fails the command exits non-zero, the prompt is not sent and the session is left running. An existing clone of the same repository at ` + "`/workspace/<repo>`" + ` is reused; another repository there fails the command. A public repository needs nothing else. A private one needs GitHub connected (` + "`" + agentCLI + " auth github`" + `) and ` + "`" + githubTokenOptIn + "`" + `, which gives the session, and so the agent, your GitHub token as ` + "`GITHUB_TOKEN`" + `; the agent can also push with it, and an Agent Config saved from the session keeps the reference.
` + "```\n\n" + `With the default ` + "`--permission ask`" + `, the run waits at the first tool call that needs approval; approve it with ` + "`" + agentCLI + ` approve` + "`" + `, or pass ` + "`--on-hitl approve`" + ` or ` + "`--permission allow`" + ` for an unattended run.

` + "```\n\n" + `Flat manifests use a top-level ` + "`harness`" + `. ` + "`name`" + ` (or ` + "`--name`" + `, which writes that field) is accepted only where the harness API creates the session. Minimal example:
` + "```yaml\n" + `name: my-session
harness: opencode
` + "```\n\n" + `**Egress** (optional). Omitting ` + "`egress`" + ` leaves destinations unrestricted. Exactly one form:

- ` + "`egress: unrestricted`" + `
- ` + "`egress: none`" + ` — deny all outbound traffic. An allowlist written empty (` + "`egress: []`, `allow_hosts: []`, `allow_ips: []`" + `) means the same; it cannot be combined with ` + "`vpc_uuid`" + ` / ` + "`subnet_uuid`" + `, and the API rejects it with URL-bound credentials (` + "`validate`" + ` does not check that). A null ` + "`egress`" + ` or allowlist key (for example a fully commented-out list) is rejected — write ` + "`egress: none`" + ` instead
- host allowlist: ` + "`egress: [api.github.com, pypi.org]`" + `
- object: ` + "`allow_hosts`" + `, ` + "`allow_ips`" + ` (exact IPv4/IPv6 literals — not CIDRs), and optional ` + "`vpc_uuid`" + ` / ` + "`subnet_uuid`" + ` (` + "`subnet_uuid`" + ` requires ` + "`vpc_uuid`" + `; VPC attachment is create-time immutable)

` + "```yaml\n" + `egress:
  allow_hosts: [api.github.com]
  allow_ips: ["203.0.113.10"]
  vpc_uuid: <uuid>
` + "```\n\n" + `${VAR} in a manifest is expanded from your environment (prompted in a terminal when missing). For ` + "`codex`" + ` and ` + "`codex-agentapi`" + `, doctl prompts for ` + "`$OPENAI_API_KEY`" + ` when unset; with ` + "`--harness codex --model`" + `, it does not, because the session runs on DigitalOcean Inference.

**Secrets.** ` + "`--secret NAME=VALUE`" + ` fills a secret slot the manifest declares, overriding any value written in the file — so a checked-in ` + "`agents.yaml`" + ` can name the credentials it needs without carrying them. ` + "`NAME=@path`" + ` reads the value from a file and ` + "`NAME=-`" + ` from stdin, neither of which leaves it in shell history. Repeat the flag per secret. A ` + "`${NAME}`" + ` reference outside its own slot is refused — escape a literal with ` + "`$${NAME}`" + ` — so a secret value can never be copied into another field. For ` + "`claude-code`" + `, ` + "`--secret ANTHROPIC_API_KEY=@path`" + ` (or ` + "`=-`" + `) is enough — the key need not also be in the process environment; the same holds for ` + "`minimax-code`" + ` and ` + "`MINIMAX_API_KEY`" + `. ` + "`NAME=-`" + ` cannot be combined with a manifest on stdin (` + "`--spec -`" + `). Not needed with ` + "`--from-config`" + `: that config captured its values when it was created, and keeps them server-side.

When the resolved manifest sets ` + "`HARNESS_INFERENCE_MODEL`" + ` without ` + "`HARNESS_INFERENCE_API_KEY`" + `, ` + "`OPENAI_API_KEY`" + `, or ` + "`ANTHROPIC_API_KEY`" + `, doctl asks the platform to issue a DigitalOcean Inference key for the session, and the session's model usage is billed to your DigitalOcean team. Supply one of those secrets to bring your own key instead. With ` + "`--harness claude-code`" + ` or ` + "`--harness codex`" + `, ` + "`--model`" + ` selects DigitalOcean Inference, billed to your team, and leaves the vendor key slot out; pass ` + "`--secret ANTHROPIC_API_KEY=...`" + ` (or ` + "`OPENAI_API_KEY`" + `) to use and be billed on your own vendor account. A key exported in your shell is ignored, so a ` + "`--model`" + ` session that used to run on an exported vendor key now runs on DigitalOcean Inference.

**Inspect before creating.** ` + "`--dry-run`" + ` prints the fully-resolved manifest — name applied, ` + "`${VAR}`" + ` expanded, secret values redacted — and exits without calling the API. That makes a working ` + "`--harness`" + ` invocation reusable, with no file ever touching disk:
` + "```bash\n" + agentCLI + ` create --harness claude-code --gh-repo owner/repo --dry-run \
  | ` + agentCLI + ` config create --spec - --name reviewer --secret ANTHROPIC_API_KEY=@~/.secrets/anthropic.key
` + "```\n\n" + `**Unattended runs.** ` + "`--on-hitl approve|reject|defer`" + ` stays attached headlessly after the session is ready — no TUI, no keyboard input, one log line per event — and resolves every approval request that way until the run finishes. Ctrl-C detaches and leaves the session running. Combined with the global ` + "`--interactive=false`" + `, an agent can drive a whole run with no human present:
` + "```bash\n" + agentCLI + ` create --spec agents.yaml --prompt "Fix the failing test" \
  --on-hitl approve --interactive=false
` + "```\n\n" + `From another shell, poll with ` + "`show <session> -o json`" + `, move files with ` + "`upload`" + ` / ` + "`download`" + `, and tear down with ` + "`remove`" + ` (also ` + "`destroy`" + ` / ` + "`rm`" + `).

**Surviving a prepayment-gate pause.** When a team's prepayment and credit no longer cover its usage, running sessions are paused. ` + "`--resume-on-topoff`" + ` opts this session in to being resumed automatically once funds are added, so an unattended run picks up where it stopped instead of waiting for someone to notice:
` + "```bash\n" + agentCLI + ` create --spec agents.yaml --prompt "Fix the failing test" \
  --on-hitl approve --resume-on-topoff` + "```\n\n" + `It is off by default and is spending consent, so it is deliberately narrow: per-session (never inherited from an Agent Config, and never by a fork) and honoured only for a session paused for low balance whose last run had not finished. A session you paused yourself, or one that idled out, stays paused. It is not an ` + "`agents.yaml`" + ` field — pass the flag on each create (it is set on the session right after the sandbox is created), or change it later with ` + "`" + agentCLI + " update <session> --resume-on-topoff[=false]`" + `.
**Keeping files between sessions.** ` + "`--workspace <id>`" + ` gives a new session a persistent workspace made with ` + "`" + agentCLI + " workspace create`" + `, so the ` + "`/workspace`" + ` folder starts with what the last session saved. It works only with ` + "`--from-config`" + `: save the manifest as an Agent Config first with ` + "`" + agentCLI + " config create`" + `, then create the session from it. It is not an ` + "`agents.yaml`" + ` field, so pass it on each create. A workspace is held by one session at a time, so a new session can ask for it only once the previous one has been removed and its files are saved.
` + "```bash\n" + agentCLI + ` config create --spec agents.yaml --name reviewer
` + agentCLI + ` create --from-config reviewer --name review-2 --workspace <workspace-id>
` + "```\n\n" + `Creating through the harness API from a manifest (the cases listed above) also persists an Agent Config named after the session (shown as Config on the ready card). A sandbox created with ` + "`agent`" + ` does not; save the manifest with ` + "`" + agentCLI + " config create`" + ` to start later sessions from it with ` + "`create --from-config`" + ` or ` + "`config start-session`" + `.

Use ` + "`-o json`" + ` for machine-readable create output without waiting. Combined with ` + "`--prompt`" + `, doctl still waits until the session is ready and delivers the prompt before printing JSON — otherwise the prompt would be dropped.`

const agentsValidateHelpMD = `Check an agents.yaml / JSON manifest client-side without creating a session.

Catches a missing ` + "`harness`" + ` (or its original name ` + "`agent`" + `, or legacy ` + "`spec.runtime.adapter`" + `), unknown adapters, reserved env keys, credentials placed in ` + "`env`" + ` instead of ` + "`secrets`" + `, conflicting model env keys (` + "`MODEL`" + ` / ` + "`HARNESS_INFERENCE_MODEL`" + ` / ` + "`ANTHROPIC_MODEL`" + `), and egress policy shape (` + "`unrestricted`" + `, ` + "`none`" + `, host list, or object with ` + "`allow_hosts`" + ` / ` + "`allow_ips`" + ` / ` + "`vpc_uuid`" + `). Rejects null ` + "`egress`" + ` or allowlist keys (write ` + "`egress: none`" + ` to deny all). The API remains the authoritative validator for the full contract.

Name the manifest as a positional path or with ` + "`--spec`" + ` / ` + "`-f`" + ` / ` + "`--file`" + ` (` + "`-`" + ` reads stdin); with none of these, ` + "`./agents.yaml`" + ` is used when it exists.

Example:
` + "```bash\n" + agentCLI + ` validate            # checks ./agents.yaml
` + agentCLI + ` validate agent.yaml
` + "```"

const agentsLaunchHelpMD = `Open an interactive chat on a session, creating it first when you give it something to create from. Aliases: ` + "`up`" + `, ` + "`chat`" + `, ` + "`attach`" + `.

**Attach to a session that exists.** Pass its name or ID and nothing else:
` + "```bash\n" + agentCLI + ` launch my-session
` + agentCLI + ` launch sess_abc123
` + "```\n\n" + `A paused session is resumed on the way in, so waking one up and looking at it is a single command. A destroyed or failed session is an error rather than something to resume.

**Create a session, then attach.** Pass a manifest, ` + "`--harness`" + `, or ` + "`--from-config`" + ` — every creation flag works exactly as it does on ` + "`" + agentCLI + " create`" + `:
` + "```bash\n" + agentCLI + ` launch                       # uses ./agents.yaml
` + agentCLI + ` launch agents.yaml
` + agentCLI + ` launch --harness opencode --gh-repo owner/repo --prompt "Review the README"
` + agentCLI + ` launch --from-config reviewer --name my-session
` + "```\n\n" + `With ` + "`--gh-repo`" + `, the repository is cloned into ` + "`/workspace/<repo>`" + ` once the session is ready and before ` + "`--prompt`" + ` is sent; a private repository also needs GitHub connected (` + "`" + agentCLI + " auth github`" + `) and ` + "`" + githubTokenOptIn + "`" + `, which gives the agent your GitHub token as ` + "`GITHUB_TOKEN`" + `.
` + "```\n\n" + `With the default ` + "`--permission ask`" + `, the run waits at the first tool call that needs approval; approve it in the chat. ` + "`launch`" + ` cannot auto-approve, so for an unattended run use ` + "`create --on-hitl approve`" + ` or ` + "`--permission allow`" + `.

**How the positional argument is read.** One rule: *does a readable file exist at that path?* If yes it is a manifest and a new session is created; if no it is treated as a session name or ID. An argument that is neither reports both possibilities. Naming a creation flag settles it without consulting the filesystem.

Type messages and press Enter. Ctrl-C cancels the turn in progress and leaves the session ready for the next message; so does Esc on an empty prompt (Esc with text typed clears the text first). Agents that cannot cancel a turn say so. Ctrl-D detaches without removing the session, and so does Ctrl-C when no turn is running or once a cancel has been sent — reattach later, or run ` + "`" + agentCLI + " remove`" + ` to tear it down. If the connection drops, doctl reconnects automatically. For OpenAI sandbox sessions, doctl prompts for ` + "`$OPENAI_API_KEY`" + ` when it is unset.

When approval is required: ` + "`y`" + `/` + "`a`" + ` approve, ` + "`n`" + `/` + "`r`" + ` reject, ` + "`d`" + ` defer. Type ` + "`/help`" + ` for slash commands. To resolve approvals with no human at all, see ` + "`" + agentCLI + " create --on-hitl`" + `.

This command always ends in a terminal chat, so it has no ` + "`-o json`" + ` form and needs a TTY; use ` + "`" + agentCLI + " create`" + ` in scripts and pipelines. For the native Codex desktop/CLI UI instead of doctl chat, see ` + "`" + agentCLI + " start-proxy --help`" + `.`

const agentsListHelpMD = `List sessions visible to your team. Filter with ` + "`--status`" + `, ` + "`--name`" + `, or ` + "`--parent-session-id`" + `. Paginate with ` + "`--page-size`" + ` and ` + "`--page-token`" + `.`

const agentsShowHelpMD = `Print details for one session. Pass the session ID or name.`
const agentsLogsHelpMD = `Replay the session's event history, then exit.

With ` + "`-o json`" + `, prints newline-delimited JSON, one object per line, so the history can be read as data (for example with ` + "`jq`" + `). Token chunks are not merged. ` + "`--pretty`" + ` implies ` + "`-o json`" + ` and indents each object, so its output is not one object per line. An empty history prints nothing on stdout.

Each object holds a subset of the API's event fields: ` + "`event_id`" + `, ` + "`run_id`" + `, ` + "`session_id`" + `, ` + "`timestamp`" + `, ` + "`seq`" + `, ` + "`source_event_id`" + `, ` + "`source_event_type`" + `, ` + "`type`" + ` and ` + "`data`" + `. It leaves out ` + "`tenant_id`" + `, ` + "`config_id`" + ` and ` + "`trace_parent`" + `. Empty ` + "`session_id`" + `, ` + "`source_event_id`" + ` and ` + "`source_event_type`" + ` are omitted, and a missing ` + "`timestamp`" + ` or ` + "`data`" + ` prints as ` + "`null`" + `.

With ` + "`-o json`" + `, an error before the first event prints doctl's standard ` + "`errors`" + ` object on stdout. An error after the first event goes to stderr, so stdout holds only events.

Very old or long histories may show only recent events. When older events are dropped, the output has no marker.

JSON output includes the full prompt, tool arguments and log fields, which text output leaves out.`
const agentsApproveHelpMD = `Resolve a pending approval without attaching: ` + "`approve`" + `, ` + "`reject`" + `, or ` + "`defer`" + `. For an MCP elicitation that asks for values (a data form), pass ` + "`--content`" + ` with a JSON object matching what it requested — a plain ` + "`approve`" + ` with no ` + "`--content`" + ` is only correct for a yes/no approval or an OAuth link, not a form.`

const agentsRemoveHelpMD = `Remove a session and delete its sandbox (` + "`DELETE /v2/sandboxes/{id}`" + `). The agent config the session was created from, if any, is not deleted. Aliases: ` + "`destroy`" + `, ` + "`rm`" + `.

A persistent workspace the session held is saved and kept. Removing a session never deletes a workspace; attach it to a new session with ` + "`--workspace`" + `, or delete it with ` + "`" + agentCLI + " workspace delete`" + `.`

const agentsPauseHelpMD = `Pause a running session by pausing its sandbox. The workspace is preserved — resume with ` + "`" + agentCLI + " resume`" + `.`

const agentsResumeHelpMD = `Resume a previously paused session by resuming its sandbox.`

const agentsCancelHelpMD = `Stop the turn a session's agent is running and leave the session up and ready for the next prompt — what Ctrl-C does in ` + "`" + agentCLI + " attach`" + ` and ` + "`" + agentCLI + " prompt`" + `, from any terminal.

Without ` + "`--run-id`" + `, cancels whichever turn is running when the request arrives and prints its run id. With ` + "`--run-id`" + `, cancels only that turn: if it already finished, nothing is stopped — in particular not a turn someone started after it — so pass it when you have it.

Nothing running is not an error: the command says so and exits 0, so it is safe to run unconditionally. With ` + "`-o json`" + ` it prints ` + "`{\"session_id\", \"run_id\", \"outcome\"}`" + `, where ` + "`outcome`" + ` is ` + "`acked`" + `, ` + "`no_turn`" + ` or ` + "`unsupported`" + ` and ` + "`run_id`" + ` is absent when nothing was running. An agent that cannot cancel a turn is an error, since the turn keeps running. Cancel undoes nothing the turn already did; a half-written file stays half-written. It never pauses the session — use ` + "`" + agentCLI + " pause`" + ` for that.`

const agentsUpdateHelpMD = `Change a session that already exists. Only what you pass is changed; everything else is left alone. Two kinds of change, which cannot be combined in one call.

**Live config** (` + "`--spec`" + `, alias ` + "`--file`" + `): send a partial manifest holding only the sections to change, ` + "`tools`, `env`, `secrets`, `egress`, `permissions` and `skills`" + `. Sections you leave out are untouched. ` + "`tools`" + ` is the full replacement list. Action Gateway (` + "`do.actions`" + `) entries can change. A custom MCP server can be added, modified or removed only where the session allows it (` + "`mutability.custom_tools`" + ` in the API's session JSON, false for every agent until its update is supported); otherwise the update is refused with a 409 and the change needs a new session. Include the session's other custom MCP servers exactly as they are. A custom MCP server change restarts the agent when it alters the agent's environment (an allowlist-only edit does not). A server with ` + "`auth`" + ` that is added, moved to another URL or given another secret slot must carry its credential: set the secret's value in ` + "`secrets`" + `, or use a URL-bound secret whose ` + "`url`" + ` covers the server's URL (host, path prefix, default port), or the update is a 400. On a session without custom MCP servers, ` + "`tools: []`" + ` detaches every Action Gateway tool. ` + "`env`" + ` and ` + "`secrets`" + ` are full sets: a key you leave out is removed, and a secret is a string to set or rotate, or ` + "`{}`" + ` to keep its current value. The model is set in ` + "`env`" + ` (see **Model** below); a top-level ` + "`model`" + ` section is rejected.
` + "```bash\n" + agentCLI + ` update my-session --spec tools.yaml
` + agentCLI + ` update my-session --file - < tools.yaml
` + "```\n\n" + `**URL-bound secrets.** The egress proxy sends a URL-bound secret only to requests that match its ` + "`url`" + `; the agent never receives the value. In ` + "`secrets`" + `, set a new value as a string to rotate one (its ` + "`url`" + ` and ` + "`scheme`" + ` stay the same); set ` + "`{value, url, scheme}`" + ` to move one; set ` + "`{value, url}`" + ` to add one (` + "`scheme`" + ` defaults to ` + "`bearer`" + `); set ` + "`{url}`" + ` to bind an existing plain secret to a URL with its current value; set ` + "`{}`" + ` to keep one; or leave one out to remove it. Moving a secret to a new host or path, or to ` + "`scheme: raw`" + `, requires ` + "`value`" + `. The ` + "`url`" + ` must use ` + "`https://`" + ` and an exact hostname, with an optional path and no port, query or fragment. A URL-bound secret cannot be changed back to a plain secret.

**Egress.** ` + "`egress`" + ` replaces the session's allowlist. Write it as an object with ` + "`allow_hosts`" + ` (hostnames) and ` + "`allow_ips`" + ` (exact IPv4/IPv6 addresses, not CIDRs); only this form is supported in an update. A host or IP address you leave out is removed. The VPC cannot change: leave out ` + "`vpc_uuid`" + ` and ` + "`subnet_uuid`" + `, or set them to their current values.
` + "```yaml\n" + `secrets:
  GITHUB_TOKEN: {}
  JIRA_API_TOKEN:
    value: ${JIRA_API_TOKEN}
    url: https://example.atlassian.net/rest/api/3
egress:
  allow_hosts: [api.github.com, example.atlassian.net]
  allow_ips: ["203.0.113.10"]
` + "```\n\n" + `URL-bound secret and egress changes do not restart the agent; they take effect on the session's next outbound connection, and connections that are already open stay open. They require URL-bound secret and egress updates to be enabled for your team. A session created with unrestricted egress and no URL-bound secrets cannot gain either one; create a new session instead.

**Model.** Set the model in the ` + "`env`" + ` key that matches the endpoint the session was created with: ` + "`HARNESS_INFERENCE_MODEL`" + ` for DigitalOcean Serverless Inference (a model id or ` + "`router:<name>`" + `); ` + "`MODEL`" + ` for the session's own OpenAI-compatible endpoint (` + "`OPENAI_BASE_URL`" + `; ` + "`MODEL`" + ` is read before ` + "`OPENAI_MODEL`" + `); ` + "`ANTHROPIC_MODEL`" + ` for its own Anthropic endpoint (` + "`ANTHROPIC_BASE_URL`" + `) or the Anthropic API (an ` + "`ANTHROPIC_API_KEY`" + ` secret). A session keeps the endpoint it was created with: send the base URL with its current value, and don't add or remove ` + "`HARNESS_INFERENCE_MODEL`" + `. On a session with its own endpoint, removing the model key selects the agent's default model, and the provider key (` + "`OPENAI_API_KEY`" + ` or ` + "`ANTHROPIC_API_KEY`" + `) can only be rotated: set a new value, or ` + "`{}`" + ` to keep it. It can't be removed or added, and its ` + "`url`" + ` and ` + "`scheme`" + ` can't change. A model name must be one line of at most 256 bytes, with no leading or trailing spaces.
` + "```yaml\n" + `env:
  OPENAI_BASE_URL: https://llm.example.com/v1
  MODEL: my-model-v2
secrets:
  OPENAI_API_KEY: ${OPENAI_API_KEY}
` + "```\n\n" + `**Permissions.** ` + "`permissions`" + ` is the full policy, written as at create: the ` + "`default`" + ` action and every rule, so a rule you leave out is removed. For native rules the last match wins, so the order is part of the policy; Action Gateway matches ` + "`do.actions`" + ` rules by specificity instead, but moving any rule still counts as a change. ` + "`permissions: {}`" + ` removes the policy (the agent's built-in default applies) only if the agent can change every rule in it, and ` + "`permissions: null`" + ` is rejected. New rules apply from the agent's next tool call, without a restart, except on ` + "`langgraph`" + `, where a change to ` + "`do.actions`" + ` rules or the default restarts the agent. What can change depends on the agent: ` + "`claude-code`" + ` and ` + "`opencode`" + ` take the default and ` + "`bash`" + `, ` + "`file.read`" + `, ` + "`file.write`" + `, ` + "`mcp`" + ` and ` + "`do.actions`" + ` rules; ` + "`openhands`" + ` takes the default and ` + "`bash`" + `, ` + "`file.read`" + `, ` + "`file.write`" + ` and ` + "`web.fetch`" + ` rules; ` + "`codex`" + ` takes the default and ` + "`bash`" + ` and ` + "`do.actions`" + ` rules, with ` + "`allow`" + `, ` + "`ask`" + ` or ` + "`deny`" + `; ` + "`hermes`" + ` and ` + "`langgraph`" + ` take only ` + "`do.actions`" + ` rules and a default of ` + "`allow`" + ` or ` + "`deny`" + `; other agents take none. On ` + "`openhands`" + `, while the session uses ` + "`do.actions`" + ` tools, the default cannot change. ` + "`permissions.filesystem`" + ` and ` + "`permissions.network`" + ` never change live: leave them out to keep the session's, and setting them to something else is refused. Only what differs from the current policy is checked, and a removed rule counts: a rule of a type the agent cannot change has to stay in every ` + "`permissions`" + ` section you send, so ` + "`permissions: {}`" + ` is refused while the policy has one (for example a ` + "`file.read`" + ` rule on ` + "`codex`" + `, or a ` + "`bash`" + ` rule on ` + "`hermes`" + `). If any of it cannot apply, the whole update is refused (nothing is applied, tools, env and secrets included) and the error names the changes to drop. A session created before live permission updates were released cannot change its permissions: create a new session.
` + "```yaml\n" + `permissions:
  default: ask
  rules:
    - tool: bash
      match: {command: "npm test"}
      action: allow
    - tool: bash
      match: {command: "rm -rf *"}
      action: deny
` + "```\n\n```bash\n" + agentCLI + ` update my-session --spec permissions.yaml
` + "```\n\n" + `**OAuth connection.** An OAuth secret that names a provider connection with ` + "`actor`" + ` can switch to another connection of the same provider while the session runs. In ` + "`secrets`" + `, set it to ` + "`{source: oauth, provider, actor}`" + ` with the new connection's ` + "`user_id`" + ` as ` + "`actor`" + ` (run ` + "`" + agentCLI + " connections list`" + ` to see them), and keep every other secret as ` + "`{}`" + `. The new connection must be active and owned by you; another team member's connection is refused, even when it's active. Switching back to the connection the agent config names doesn't need that. The agent restarts, and its next ` + "`git`" + ` operation uses the new connection. Sending the connection the secret already uses changes nothing. The switch applies to this session only: new sessions from the same config start on the config's connection, and a rollback or fork uses the connection the session had when the checkpoint was taken. Action Gateway (` + "`do.actions`" + `) tools keep using the connection Action Gateway picks for the session, so ` + "`git`" + ` and those tools can act as different accounts. A token the agent already read stays valid with the provider until the old connection is revoked. Adding or removing an OAuth secret, changing its provider, or switching one that has no ` + "`actor`" + ` needs a new session. Your team must be enrolled in OAuth connection switching.
` + "```yaml\n" + `secrets:
  GITHUB_TOKEN:
    source: oauth
    provider: github
    actor: github2
` + "```\n\n" + `**Skills.** ` + "`skills`" + ` is the full list of inline skills, written as at create (` + "`name`" + `, ` + "`description`" + `, ` + "`instructions`" + `, and optionally ` + "`license`" + `, ` + "`metadata`" + ` and ` + "`allowed_tools`" + `), so a skill you leave out is removed. ` + "`skills: []`" + ` removes every skill, ` + "`skills: null`" + ` is rejected, and the list is checked with the same rules and limits as at create. The same skills in another order are not a change. The agent reloads its skills without a restart, so the conversation continues. Only ` + "`claude-code`" + `, ` + "`codex`" + ` and ` + "`opencode`" + ` sessions take skills; any other agent, or a session created before live updates were tracked, is refused. If the agent refuses the new skills (for example, a skill named like one the session's repository already ships), the update fails with ` + "`update_failed`" + ` and the session keeps its previous skills: rename the skill and send the update again. Only an agent that cannot reload skills on a running session fails with ` + "`requires_new_session`" + `. When the same update also changes ` + "`permissions`" + `, the failure cannot say which of the two the agent refused; send them as separate updates to find out.
` + "```yaml\n" + `skills:
  - name: release-checklist
    description: Use when preparing a release.
    instructions: |
      1. Bump the version.
      2. Tag the release.
` + "```\n\n```bash\n" + agentCLI + ` update my-session --spec skills.yaml
` + "```\n\n" + `The change is applied while the session runs. An Action Gateway tool, URL-bound secret, egress, permissions or skills change usually takes seconds; an env or plain secret change, a custom MCP server change, or an OAuth connection switch, restarts the agent and can take about two minutes. doctl waits until it finishes (` + "`--wait-timeout`" + `), or returns at once with ` + "`--no-wait`" + ` or ` + "`-o json`" + `. If the update fails the server reverts to the previous config and doctl exits with an error saying so. Your team must be enrolled in the config-update feature, and a spec with a ` + "`permissions`" + ` section, even an unchanged one, also needs permission updates enabled for your team; likewise a spec with a ` + "`skills`" + ` section, even an unchanged one, needs skills updates enabled for your team. The session status must be ` + "`SESSION_STATUS_READY`" + `, ` + "`SESSION_STATUS_DETACHED`" + ` or ` + "`SESSION_STATUS_PAUSED`" + ` (a paused session is resumed for the update and paused again, unless the prepayment gate paused it), with no turn running and no approval pending. Any other status, including provisioning or already updating, is refused.

**Session settings** (` + "`--resume-on-topoff`, `--name`, `--keep-warm`" + `): the session's own fields, changed at once and in any combination:
` + "```bash\n" + agentCLI + ` update my-session --resume-on-topoff
` + agentCLI + ` update my-session --resume-on-topoff=false
` + agentCLI + ` update my-session --name my-refactor-session
` + agentCLI + ` update my-session --keep-warm=false
` + "```\n\n" + `Note the ` + "`=`" + `: boolean flags take a value only when it is attached, so ` + "`--resume-on-topoff false`" + ` would set the flag to true and leave ` + "`false`" + ` behind as an argument.

` + "`--resume-on-topoff`" + ` is the consent to be resumed automatically after the prepayment gate pauses the session. Revoking takes effect immediately for later top-offs, but granting it does **not** wake a session that is already paused — use ` + "`" + agentCLI + " resume`" + ` for that.

` + "`--name`" + ` renames the session. Use 1-64 letters, digits, ` + "`-`, `.`" + ` and ` + "`_`" + `, starting and ending with a letter or digit, and never a UUID. The name has to be free among your team's live sessions, and the rename is immediate: the session answers to the new name right away and the old one stops resolving, so update any script that names it. The Agent Config the session came from keeps its own name, and so do the session's billing records.

` + "`--keep-warm`" + ` decides whether the session is exempt from idle auto-pause, whatever its manifest or agent set at create. ` + "`--keep-warm=false`" + ` starts a full idle timeout from that moment, so the session pauses after that much inactivity. ` + "`--keep-warm`" + ` stops the next auto-pause but neither resumes a session that is already paused nor stops a pause already under way, and a session created with an idle timeout cannot be kept warm.

Renaming a session and changing ` + "`--keep-warm`" + ` must be enabled for your team. A session that has been destroyed or has failed cannot be updated at all.

` + "`" + agentCLI + " launch <session> --resume-on-topoff`" + ` applies the same change on the way into the chat, so enrolling a session and opening it stay one command.`

const agentsUploadHelpMD = `Copy a local file into the session workspace at ` + "`--workspace-path`" + ` (under ` + "`/workspace`" + `).

A relative path is resolved against ` + "`/workspace`" + `; an absolute path is used as it is. Use ` + "`--archive`" + ` when uploading an uncompressed tar to extract at the destination. Maximum size 50 GiB. The transfer uses the sandbox files API.`

const agentsDownloadHelpMD = `Copy a file from the session workspace to a local path (` + "`--save-to`" + `, or ` + "`--local-file`" + ` as on ` + "`upload`" + `).

A relative path is resolved against ` + "`/workspace`" + `. Use ` + "`--archive`" + ` to download a directory as a tar archive. Maximum size 50 GiB. The transfer uses the sandbox files API; the file is verified and only then moved to its destination.`

const agentsFilesRootHelpMD = `Look inside a session's workspace: ` + "`" + `ls` + "`" + ` to see what is there, ` + "`" + `cat` + "`" + ` to read a file. Both take a path relative to the workspace root (` + "`/workspace`" + `), same as ` + "`--workspace-path`" + ` on ` + "`" + agentCLI + " upload`" + ` and ` + "`" + agentCLI + " download`" + `; an absolute path works too.

These read the workspace through the sandbox files API (the same routes as ` + "`doctl sandbox files`" + `), so they need a session whose sandbox is running. Use ` + "`" + agentCLI + " download`" + ` to save a file or a whole directory to disk.`

const agentsFilesLsHelpMD = `List the contents of one directory in the session workspace. With no path, the workspace root is listed.

The ` + "`Path`" + ` column is the path inside the workspace, so it can be handed straight to a follow-up ` + "`" + agentCLI + " files ls`" + `, ` + "`" + agentCLI + " files cat`" + `, ` + "`" + agentCLI + " download`" + `, or ` + "`" + agentCLI + " exec --workdir`" + `:
` + "```bash\n" + agentCLI + ` files ls my-session          # the workspace root
` + agentCLI + ` files ls my-session src      # one directory down
` + agentCLI + ` files ls my-session src -R   # and everything under it
` + "```\n\n" + `Hidden entries are always included. ` + "`-R`" + ` lists up to 64 levels down. Use ` + "`-o json`" + ` for the same listing as an array of objects.`

const agentsFilesCatHelpMD = `Print a file from the session workspace to stdout.

The file's bytes pass through unchanged, so this composes in pipelines. A missing file is an error and prints nothing, not a partial read. The whole file is read into memory first, so use ` + "`" + agentCLI + " download`" + ` for a large one. With ` + "`-o json`" + ` the contents are wrapped in an object alongside the path and size.`

const agentsAuthHelpMD = `Connect an external provider (e.g. GitHub) so sessions can clone and push to private repositories.

Opens a browser to authorize unless ` + "`--no-browser`" + ` is set. The connection is shared by your team. Use ` + "`--no-wait`" + ` to print the URL and exit without waiting.`

const agentsForkHelpMD = `Create up to 4 independent child sessions from the current state of the session. Each child is a new sandbox with its own agent session and can be attached normally. The sandbox fork route starts from the current state only, so ` + "`--from-checkpoint`" + ` is refused: roll back first, or fork now.`

const agentsRollbackHelpMD = `Rewind a session to a prior checkpoint (a sandbox snapshot of the session). The session ID stays the same.`

const agentsStartProxyHelpMD = `Bridge a local coding-agent CLI to a hosted M.A.R.S session.

` + "`launch`" + ` is doctl's built-in chat. ` + "`start-proxy`" + ` is different: it runs a small local server that speaks the agent CLI's own protocol — a WebSocket JSON-RPC server for Codex, an HTTP+SSE opencode server for opencode — so you can keep using the agent's native UI while the sandbox lives on DigitalOcean.

Typical flow:
` + "```bash\n" + `# terminal 1 — keep this running
` + agentCLI + ` start-proxy --type codex --session my-session --port 1144

# terminal 2 — connect Codex to the proxy
codex --remote ws://127.0.0.1:1144
` + "```\n\n" + `With ` + "`--type opencode`" + `, the proxy prints a one-time Password. Set ` + "`OPENCODE_SERVER_PASSWORD`" + ` to that value (unset any existing ` + "`OPENCODE_SERVER_PASSWORD`" + ` / ` + "`OPENCODE_PASSWORD`" + ` first), then attach. Prefer the env var over ` + "`--password`" + ` on the command line — other local users can often read process argv. ` + "`--continue`" + ` resumes prior turns:
` + "```bash\n" + `# bash/zsh
export OPENCODE_SERVER_PASSWORD='<printed-secret>'
opencode attach http://127.0.0.1:1144 --continue

# PowerShell
$env:OPENCODE_SERVER_PASSWORD='<printed-secret>'
opencode attach http://127.0.0.1:1144 --continue
` + "```\n\n" + `The opencode bridge is tested against opencode ` + opencode.TestedVersion + `; other versions usually work, and the proxy logs any request it does not recognize.

Only one of ` + "`launch`" + ` and ` + "`start-proxy`" + ` can stream the same session from one machine at a time.

For an openhands session the native UI is Agent Canvas, served from the sandbox itself: ` + "`" + agentCLI + " canvas <session> --open`" + ` puts it on a local port with your token added, no agent CLI needed. Where sessions have no public URL, ` + "`" + agentCLI + " port-forward <session> 8000:8000`" + ` serves the same Canvas at ` + "`http://127.0.0.1:8000/canvas`" + `, and its Automate tab is answered by doctl through the triggers API (scheduled prompts bound to the session).`

const agentsConfigRootHelpMD = `Reusable agent manifests for your team. Create a config once, then start sessions from it — by name or by ID — with ` + "`" + agentCLI + " create --from-config`" + `, ` + "`" + agentCLI + " launch --from-config`" + `, or ` + "`" + agentCLI + " config start-session`" + `.

Configs are immutable — create a new config to change a manifest. Delete is blocked while sessions from the config are still active.`

const agentsSizesRootHelpMD = `List sandbox (microVM) sizes you can set as ` + "`spec.sandbox.sizeSlug`" + ` when creating a session.`

const agentsSizesListHelpMD = `Print the customer-selectable sandbox size catalog (slug, vCPUs, memory). Ordered smallest to largest. Every returned slug is accepted by CreateSession as ` + "`spec.sandbox.sizeSlug`" + `.`

const agentsRegionsRootHelpMD = `List the regions your team can create sessions and environments in, and which one you get by default.`

const agentsRegionsListHelpMD = `Print the regions your team may place sessions and environments in. The default region is always listed and marked ` + "`*`" + `; it is the one a create uses when you omit ` + "`--region`" + `. Other regions appear only once your team has been granted them, so every slug listed here is accepted by ` + "`--region`" + ` and a slug missing from this list is refused.

The catalog is the same whichever region you ask, so one call lists them all.`

const agentsConfigCreateHelpMD = `Create an immutable config from an agents.yaml manifest (same format as ` + "`" + agentCLI + " create --spec`" + `). ` + "`--name`" + ` must be unique within your team.

` + "`--secret NAME=VALUE`" + ` (also ` + "`NAME=@path`" + ` / ` + "`NAME=-`" + `, repeatable) fills a secret slot the manifest declares. For ` + "`claude-code`" + `, that also satisfies ` + "`${ANTHROPIC_API_KEY}`" + ` in the manifest (` + "`${MINIMAX_API_KEY}`" + ` for ` + "`minimax-code`" + `) — the process environment is not required. ` + "`NAME=-`" + ` cannot be combined with ` + "`--spec -`" + `. The value is captured server-side against this config and never returned, so sessions started from it need no secrets of their own.

When the manifest sets ` + "`HARNESS_INFERENCE_MODEL`" + ` and does not supply ` + "`HARNESS_INFERENCE_API_KEY`" + `, ` + "`OPENAI_API_KEY`" + `, or ` + "`ANTHROPIC_API_KEY`" + `, doctl asks the platform to mint a DigitalOcean Inference key for the config (delivered to sessions as ` + "`HARNESS_INFERENCE_API_KEY`" + `). Pass ` + "`--secret HARNESS_INFERENCE_API_KEY=...`" + ` (or a vendor key) to bring your own instead.`

const agentsConfigListHelpMD = `List configs for your team. Paginate with ` + "`--page-size`" + ` and ` + "`--page-token`" + `.`

const agentsConfigGetHelpMD = `Print one config, including its manifest. Secret values are redacted.`

const agentsConfigDeleteHelpMD = `Delete a config and free its name. Remove active sessions started from the config first (` + "`" + agentCLI + " config list-sessions`" + `).`

const agentsConfigListSessionsHelpMD = `List sessions started from a config. Filter with ` + "`--status`" + ` or ` + "`--name`" + `.`

const agentsConfigStartSessionHelpMD = `Start a new session from a config ID. ` + "`--name`" + ` is required and must be unique among active sessions.

` + "`--resume-on-topoff`" + ` opts the new session in to being resumed automatically once funds are added after the prepayment gate pauses it. It is per-session rather than config-scoped, so the config never confers it and one shared config cannot enrol every session started from it — pass the flag on each start, or change it afterwards with ` + "`" + agentCLI + " update <session> --resume-on-topoff[=false]`" + `.`

const agentsExecHelpMD = `Run one command in a session's sandbox and print its output.

Drives the sandbox directly rather than through its agent, using the sandbox exec route (the same one ` + "`doctl sandbox exec`" + ` uses), so it works on a bare sandbox created with ` + "`--template sandbox`" + ` as well as on a managed-agent session. The command runs as the sandbox's default user.

Separate the guest command from doctl's own flags with ` + "`--`" + `, or flags meant for the guest (` + "`ls -la`" + `) are parsed as doctl flags.

Guest stdout and stderr pass through unchanged as they arrive, and the guest's exit code becomes doctl's, so this composes in pipelines and ` + "`&&`" + ` chains. Each call is independent: there is no shell session between calls, so ` + "`cd`" + ` does not carry over — use ` + "`--workdir`" + `, or run a shell explicitly (` + "`-- sh -c 'cd src && make'`" + `).

` + "`--env KEY=VALUE`" + ` (repeatable) sets an environment variable for the command; a comma separates values, so a value cannot contain one. ` + "`--stdin`" + ` sends this terminal's standard input to the command, for example ` + "`cat data.txt | " + agentCLI + ` exec my-session --stdin -- wc -l` + "`" + `.

` + "`--timeout`" + ` bounds how long the guest command may run (seconds). ` + "`0`" + ` uses the server default. If the sandbox does not answer within that budget, doctl says so, and the command may still be running in the sandbox.

With ` + "`-o json`" + ` the whole run is collected and emitted as one object (` + "`exit_code`, `stdout`, `stderr`" + `) instead of the live streams.`

const agentsPromptHelpMD = `Send one prompt to an existing session, wait for the agent to finish, and print its answer. Headless execution: no TUI, no keyboard input.

The prompt is everything after the session, so it need not be quoted. Pass ` + "`-`" + ` to read it from stdin instead.

Only the agent's answer goes to stdout, so it can be captured directly (` + "`ANSWER=$(" + agentCLI + " prompt my-session 'What changed?')`" + `). Progress, tool calls, and the closing token and cost summary go to stderr, where they stay visible on a terminal without corrupting a pipe. Add ` + "`--include-reasoning`" + ` to also emit the model's thinking on stderr, or ` + "`--quiet`" + ` to silence stderr entirely. With ` + "`-o json`" + ` the answer, run ID, status, and usage are emitted as one object instead.

The exit code reports the run: 0 when it completed, 1 when it failed (including a cancel sent from elsewhere, which ` + "`-o json`" + ` reports as status ` + "`cancelled`" + `), 130 when this command's Ctrl-C cancelled it, and 124 when ` + "`--timeout`" + ` expired, so this composes in ` + "`&&`" + ` chains and ` + "`if`" + ` tests.

Ctrl-C cancels the run — the session stays up for the next prompt — and waits for it to stop, reporting status ` + "`cancelled`" + `. Press Ctrl-C again to stop waiting at once. Agents that cannot cancel a run say so, and the run keeps going. A timeout, a second Ctrl-C, or SIGTERM only stop waiting locally and do not stop the agent — the run continues and its output stays readable with ` + "`" + agentCLI + " logs`" + `.

A paused session is resumed on the way in. Because nothing here can ask a human, an approval request stops the command unless ` + "`--on-hitl`" + ` says how to answer.`

const agentsTemplatesRootHelpMD = `Team custom sandbox templates. Create a template from your own OCI image rebased onto a platform base (` + "`codex-base`" + `, ` + "`opencode-base`" + `, ` + "`claude-code-base`" + `, ` + "`hermes-base`" + `, ` + "`langgraph-base`" + `). Create and update kick a build; use ` + "`list-builds`" + ` to watch it.

The legacy bases ` + "`coding-codex`" + `, ` + "`coding-opencode`" + `, ` + "`coding-claude-code`" + `, ` + "`coding-hermes`" + ` and ` + "`langgraph`" + ` are still accepted and will be retired in a future release.

The team is taken from the authenticated principal — never from the request body or query.`

const agentsTemplatesCreateHelpMD = `Create a team custom template and kick a build. ` + "`--name`" + ` must be unique within your team. ` + "`--base-template`" + ` is the platform base to rebase onto. ` + "`--source-oci-ref`" + ` is the customer image (registry/repo:tag or digest).`

const agentsTemplatesListHelpMD = `List custom templates for your team. Paginate with ` + "`--page-size`" + ` and ` + "`--page-token`" + `.`

const agentsTemplatesGetHelpMD = `Print one team custom template. Accepts a template ID or the template's team-unique name.`

const agentsTemplatesUpdateHelpMD = `Update a template's source and kick a new build. Pass ` + "`--source-oci-ref`" + ` and/or ` + "`--base-template`" + `. Global catalog templates cannot be updated.`

const agentsTemplatesDeleteHelpMD = `Delete a team custom template. Global catalog templates cannot be deleted.`

const agentsTemplatesListBuildsHelpMD = `List build history for a template, newest first.`

const agentsTemplatesGetBuildHelpMD = `Print details for one template build.`

const agentsCheckpointRootHelpMD = `Save points for a hosted agent session. A checkpoint is a snapshot of the session's sandbox, so it also shows under ` + "`doctl sandbox snapshot list`" + `. Roll the same session back to one with ` + "`" + agentCLI + " rollback`" + `. A snapshot of an agent sandbox can only be used for rollback: it cannot be restored into a new sandbox.`

const agentsCheckpointCreateHelpMD = `Create a checkpoint (sandbox snapshot) for a session. Optional ` + "`--label`" + ` for a human-readable name, kept as the snapshot's name. The snapshot is taken in the background: check its status with ` + "`checkpoint get`" + `.`

const agentsCheckpointListHelpMD = `List the checkpoints (sandbox snapshots) of a session, newest first. All of them are listed; there is no paging.`

const agentsCheckpointGetHelpMD = `Print details for one checkpoint.`

const agentsCheckpointDeleteHelpMD = `Delete a checkpoint.`

const agentsWorkspaceRootHelpMD = `Persistent workspaces: a saved set of files that outlives your sessions. Inside a session it is the ` + "`/workspace`" + ` folder.

Create one, then give it to a new session with ` + "`--workspace <id>`" + ` on ` + "`" + agentCLI + " create --from-config`" + ` or ` + "`" + agentCLI + " launch --from-config`" + `. A workspace can only be attached to a session created from a saved Agent Config. Removing a session never deletes its workspace: the files are saved, and the next session can pick them up.
` + "```bash\n" + agentCLI + ` workspace create --size-limit-gib 10 --name notes
` + agentCLI + ` config create --spec agents.yaml --name reviewer
` + agentCLI + ` create --from-config reviewer --name review-2 --workspace <workspace-id>
` + "```\n\n" + `Limits in this beta:

- One session holds a workspace at a time.
- A workspace is attached when a session is created, not afterwards.
- The size limit is fixed when the workspace is created.
- Fork and rollback are not available for a session that has a workspace.`

const agentsWorkspaceCreateHelpMD = `Create a persistent workspace. ` + "`--size-limit-gib`" + ` is required: the size limit of the workspace in GiB, a whole number from 1 to 100, and your team's limit may be lower. The size limit cannot be changed later. ` + "`--name`" + ` is an optional label and is not unique.

**Safe to retry.** Each run sends one idempotency key, so a request that doctl repeats within the run cannot create a second workspace. doctl makes up a key unless you pass ` + "`--idempotency-key`" + `. A script that re-runs the whole command must pass its own key: without one, every run is a new workspace. Within 24 hours the same key with the same size and name returns the first workspace; the same key with different values is rejected. If the workspace that key created is being deleted, the retry is refused with a conflict; try again in a moment and the key then creates a new workspace.`

const agentsWorkspaceListHelpMD = `List persistent workspaces, newest first. Show only one state with ` + "`--state`" + ` (AVAILABLE, ATTACHING, ATTACHED, RELEASING, FAILED or DELETING); use ` + "`--state AVAILABLE`" + ` to see the workspaces a new session can use. Paginate with ` + "`--page-size`" + ` and ` + "`--page-token`" + `.

A page can hold fewer workspaces than ` + "`--page-size`" + `, even none, while a next page token is printed. Keep listing with that token until none is printed.`

const agentsWorkspaceGetHelpMD = `Print details for one persistent workspace: its state, size, how much is used, the session that holds it, and when it was last saved.`

const agentsWorkspaceDeleteHelpMD = `Permanently delete a persistent workspace and everything saved in it. This cannot be undone. In a terminal it asks first unless ` + "`--force`" + ` is given. With no terminal (a script, or ` + "`--interactive=false`" + `) there is nobody to ask, so pass ` + "`--force`" + `; without it the command stops and deletes nothing.

A workspace a session still holds cannot be deleted: remove the session, wait until the workspace is available again, then delete it. Removing a session never deletes its workspace. A workspace shows DELETING while its delete runs; once it finishes, the workspace no longer exists.`

const agentsTriggersRootHelpMD = `Webhook and cron triggers that start agent runs on external events or a schedule.

Webhook triggers get a signed URL for your external system. Cron triggers run on ` + "`--cron-expr`" + ` in the given timezone. Each trigger either creates a fresh session per run or reuses a paused session.`

const agentsTriggersListHelpMD = `List triggers for your team. Filter with ` + "`--kind`" + ` (webhook|cron) or ` + "`--status`" + ` (active|paused).`

const agentsTriggersCreateHelpMD = `Create a webhook or cron trigger.

` + "`--session-mode fresh`" + ` needs a session template, either ` + "`--spec`" + ` (agents.yaml) or ` + "`--from-config`" + ` (an existing Agent Config, by name or ID). ` + "`--session-mode reuse`" + ` needs ` + "`--bound-session-id`" + ` (a paused session — see ` + "`list-reusable-sessions`" + `).

Webhook: optional ` + "`--provider`" + ` (github|gitlab|custom). Cron: requires ` + "`--cron-expr`" + ` and ` + "`--timezone`" + `. Set ` + "`--output-mode`" + ` to none, email, or slack for run-result delivery.

**` + "`--from-config`" + ` copies, it does not link.** The config's manifest is read once, now, and stored on the trigger — replacing or editing the config later does not change triggers already created from it. Unlike ` + "`--spec`" + `, ` + "`${VAR}`" + ` references are left as stored and are not resolved from the local environment. A config's stored secret values are never returned to a client, so supply them again here with ` + "`--secret NAME=VALUE`" + ` (also ` + "`NAME=@path`" + ` / ` + "`NAME=-`" + `, repeatable), which works with ` + "`--spec`" + ` too. A value supplied this way lands in its slot only; a ` + "`${VAR}`" + ` reference to a declared secret outside its own slot is refused (escape a literal with ` + "`$${VAR}`" + `).`

const agentsTriggersUpdateHelpMD = `Update a trigger. Only flags you pass are changed. Kind and webhook provider cannot be changed.

` + "`--spec`" + ` or ` + "`--from-config`" + ` replaces the session template for fresh triggers, with the same copy-not-link caveat as ` + "`create`" + ` (including that ` + "`--from-config`" + ` does not expand ` + "`${VAR}`" + ` from the local environment): re-supply any secret values with ` + "`--secret`" + `.`

const agentsTriggersDeleteHelpMD = `Delete a trigger. Does not remove a bound reuse session.`

const agentsTriggersPauseHelpMD = `Pause a trigger. New events or cron ticks are ignored until resumed.`

const agentsTriggersResumeHelpMD = `Resume a paused trigger.`

const agentsTriggersRotateSecretHelpMD = `Issue a new webhook secret (shown once). Webhook triggers only. By default the old secret keeps verifying deliveries for 5 minutes, so deliveries already in flight still succeed while you paste the new secret into your external system. Pass ` + "`--grace-period 0`" + ` to retire the old secret immediately — deliveries still signed with it start failing at once, so use it when the old secret is compromised. Pass a positive value (seconds, up to the server max of 1 hour) for a custom handoff window.`

const agentsTriggersListExecutionsHelpMD = `List firings for a trigger. Use ` + "`get-execution`" + ` for full payload and output.`

const agentsTriggersGetExecutionHelpMD = `Print one trigger execution, including payload and output when available.`

const agentsTriggersRunHelpMD = `Fire the trigger once, now, as a cron tick or a webhook delivery would: one execution is enqueued and the worker runs it the same way (a reuse trigger sends the prompt to its bound session; a fresh trigger creates a session). The pending execution is printed; follow it with ` + "`" + agentCLI + " triggers get-execution <trigger-id> <execution-id>`" + `.

A paused trigger is not run (resume it first), and a trigger whose runs are backed up to the limit answers 429.`

const agentsTriggersCancelExecutionHelpMD = `Cancel a running trigger execution and free the trigger's queue. For a fresh-mode trigger the session is destroyed outright. For a reuse-mode trigger the session is paused and the turn it was running is stopped. Cancelling an execution that has not started a run yet returns an error; pass ` + "`--force`" + ` to cancel anyway, or wait — the platform's own reclaim sweep clears that case automatically within 15 minutes regardless.`

const agentsTriggersGetBySessionHelpMD = `Find the trigger that created or binds a session.`

const agentsTriggersListReusableHelpMD = `List paused sessions available for reuse triggers.`

const agentsTriggersListProvidersHelpMD = `List supported webhook providers and their signature schemes.`

var (
	agentsHelpCodeFence    = regexp.MustCompile("(?s)```(\\w*)\n(.*?)```")
	agentsHelpExtraNewline = regexp.MustCompile(`\n{3,}`)
)

// renderAgentsHelpLong renders help Long text: prose stays plain; fenced code
// blocks get a compact lipgloss border (same family as attach/run cards).
func renderAgentsHelpLong(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	// Honor the caller's Style gate (agentsStyledHelpFunc sets stylingEnabled
	// from uiEnv().Style). detectStyling() would restyle the body under -o json
	// on a TTY while the header stayed plain.
	styled := stylingEnabled
	var b strings.Builder
	last := 0
	for _, loc := range agentsHelpCodeFence.FindAllStringSubmatchIndex(text, -1) {
		b.WriteString(normalizeHelpProse(text[last:loc[0]], styled))
		code := strings.TrimRight(text[loc[4]:loc[5]], "\n")
		b.WriteString(renderHelpCodeBlock(code, styled))
		b.WriteByte('\n')
		last = loc[1]
	}
	b.WriteString(normalizeHelpProse(text[last:], styled))
	out := agentsHelpExtraNewline.ReplaceAllString(strings.TrimRight(b.String(), "\n"), "\n\n")
	return out
}

func normalizeHelpProse(s string, styled bool) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if styled {
		s = highlightInlineCode(s)
		s = highlightHelpBold(s)
	}
	return s + "\n"
}

var (
	agentsHelpInlineCode = regexp.MustCompile("`([^`]+)`")
	agentsHelpBold       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
)

func highlightInlineCode(s string) string {
	return agentsHelpInlineCode.ReplaceAllStringFunc(s, func(match string) string {
		inner := match[1 : len(match)-1]
		return colorize(inner, colHighlight)
	})
}

func highlightHelpBold(s string) string {
	return agentsHelpBold.ReplaceAllStringFunc(s, func(match string) string {
		inner := match[2 : len(match)-2]
		return boldColor(inner, colHighlight)
	})
}

func renderHelpCodeBlock(code string, styled bool) string {
	code = strings.TrimRight(code, "\n")
	if code == "" {
		return ""
	}
	if !styled {
		var b strings.Builder
		for _, line := range strings.Split(code, "\n") {
			b.WriteString("  ")
			b.WriteString(line)
			b.WriteByte('\n')
		}
		return b.String()
	}
	body := colorize(code, colHighlight)
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colMuted).
		Padding(0, 1).
		Render(body)
	return box + "\n"
}

// requireAgentSubcommand configures a parent-only agents cobra node so unknown
// positional args (e.g. "frobnicate") fail with a non-zero exit instead of
// silently printing help. Cobra validates unknown commands only at the root;
// nested parents with Args unset accept arbitrary args and return flag.ErrHelp
// (exit 0). See MARSOHS-1075.
func requireAgentSubcommand(cmd *Command) {
	cc := cmd.Command
	cc.Args = cobra.NoArgs
	cc.RunE = func(c *cobra.Command, args []string) error {
		return c.Help()
	}
}

// agentsStyledHelpFunc prints a compact colored header on TTYs, plain prose with
// bordered code examples, then the shared Next Gen usage/flags sections without
// re-printing Short/Long (root UsageFunc would duplicate the header).
func agentsStyledHelpFunc(cmd *cobra.Command, _ []string) {
	w := cmd.OutOrStdout()
	env := uiEnv()
	// Match the USAGE/flags Style gate so the header and sections agree.
	stylingEnabled = env.Style

	if long := strings.TrimSpace(cmd.Long); long != "" {
		short := strings.TrimSpace(cmd.Short)
		if stylingEnabled {
			fmt.Fprintln(w, boldColor(cmd.CommandPath(), colHighlight))
			if short != "" {
				fmt.Fprintln(w, colorize(short, colMuted))
			}
			fmt.Fprintln(w)
		} else if short != "" {
			// Non-TTY path: keep the one-line summary UsageString used to print.
			fmt.Fprintln(w, short)
			fmt.Fprintln(w)
		}
		// One blank line before USAGE (writeHelpHeader does the same).
		fmt.Fprint(w, strings.TrimRight(renderAgentsHelpLong(long), "\n")+"\n\n")
	} else if short := strings.TrimSpace(cmd.Short); short != "" {
		fmt.Fprintln(w, short)
		fmt.Fprintln(w)
	}

	if cmd.Runnable() || cmd.HasAvailableSubCommands() {
		if err := renderStyledHelpSections(cmd, w, env, false); err != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), err)
		}
	}
}
