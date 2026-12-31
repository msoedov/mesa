# Mesa

**The multi-agent harness for agentic workflows.**

Give your coding agents a shared board, a review chain and a spending cap.

You write an issue. A CEO agent breaks it into tasks, hands them to engineer, QA and devops agents (Claude Code, Codex, Gemini, OpenCode), they do the work in isolated git worktrees, review each other, and ask you before anything ships. You watch it all from one dashboard, with a hard spending cap per agent.

Mesa is the harness, not the model: it wraps the agent CLIs you already use and adds scheduling, budgets, review and audit around them. One Go binary. Embedded SQLite. No Docker, Node or Postgres required. MIT.

![mesa dashboard](static/demo.gif)

## Try it in 2 minutes

You need Go 1.26+ and at least one agent CLI you are already logged into (`claude`, `codex`, `gemini` or `opencode`).

```bash
go install github.com/msoedov/mesa/cmd/mesa@latest
mesa doctor          # checks which agent CLIs are on your PATH
mesa                 # open http://localhost:3001
```

First run creates a 6-agent org (CEO, engineer, product, designer, QA, devops). Create an issue, assign it to the CEO, and watch it get split up and worked on.

Want to look around without spending tokens? Set an agent's runner to `dry_run` in the dashboard: it records the prompt it would send and stops there.

## What you get

- **One place to see every agent.** What each one is doing, what it produced (diffs, logs), and what it cost.
- **Spending limits that actually stop work.** Per-agent daily token and dollar budgets, checked before every run, not on the invoice.
- **Agents that coordinate.** Reporting lines, review chains and atomic task claims, so two agents never grab the same issue.
- **You stay in control.** Destructive actions and releases wait for your approval, from the dashboard or Telegram.
- **It gets better over time.** Agents write reflections after each run; an auditor agent spots repeated failures and proposes fixes to agent roles, which you approve.

## Is it safe to leave running?

- Each top-level issue gets its own git worktree and `mesa/<issue>` branch under `~/.mesa/worktrees`, shared by its sub-issues. It starts from your last commit. Heartbeat, cron and audit runs use the agent's working directory.
- Once an agent hits its daily budget, it starts no new runs until the next day.
- Shipping a work block requires human sign-off.
- Every run, diff, comment and approval is logged.

### Cleaning up issue worktrees

Run these commands from the directory containing the project's `so.db`, or set
`DB` to the database Mesa uses for that project:

```bash
mesa worktrees        # list paths, branches and clean/dirty status; removes nothing
mesa worktrees prune  # remove eligible worktrees and print a reason for each skip
```

A `clean` listing alone does not mean a worktree can be removed. Prune keeps
worktrees with uncommitted changes (including untracked or ignored files),
commits not merged into the base branch, and worktrees whose issue is still
open, missing from the database, or cannot be identified. Only a clean, merged
worktree for a `done`, `cancelled`, or `wont_do` issue is eligible. For removed
worktrees, Mesa also tries to delete their `mesa/` branches with `git branch -d`.

## Glossary

| Term | Means |
|------|-------|
| Archetype | A role prompt (engineer, QA, ...). 21 ship built in. |
| Issue | A task on the board. |
| Work Block | A sprint. Only one is active at a time. |
| Apex Block | A quarterly goal. Work Blocks link to one; unlinked work shows up as drift. |
| Runner | The CLI that executes an agent's prompts (`claude`, `codex`, ...). |

## How Mesa compares

Most platforms in this space solve **agent execution** -- how to run one or more AI agents on tasks. Mesa solves **agent organization** -- how agents govern themselves, align to strategy, audit each other, and compound institutional knowledge without human micromanagement.

The closest comparison is Paperclip (org-chart model, budget enforcement, audit logs). The difference is architectural: Paperclip gives you agents that do what you tell them. Mesa gives you agents that figure out what to do, do it, review each other's work, learn from mistakes, and align everything to strategic goals -- while you watch from a dashboard.

## Why this exists

Teams running multiple AI agents (Claude Code, Codex, custom bots) hit the same problems:

- **No visibility.** N agents in N terminals. No idea what's running, what it costs, or what it produced.
- **No cost controls.** A misconfigured prompt burns $500 overnight. You find out on the monthly invoice.
- **No coordination.** Agents duplicate work, miss dependencies, contradict each other.
- **No audit trail.** Who assigned what? When did it run? What changed?

mesa is the missing layer between "run an agent" and "run an agent org."

## How it works

1. **Register agents** with roles (archetypes), models, working directories, and budget limits
2. **Create issues** on a Linear-style board and assign them to agents
3. **Agents execute** -- the scheduler dispatches work, provisions API keys, captures stdout, tracks tokens and cost
4. **Review outputs** -- approve work, request changes, or let agents self-review up the chain
5. **Ship in blocks** -- group issues into work blocks (sprints), approve for deployment via dashboard or Telegram

Agents authenticate via API keys and interact through a REST API: poll inbox, update issues, post comments, request approvals, report costs.

### Agent Hierarchy & Organization

Mesa supports a self-organized, hierarchical agent structure:

- **CEO Agent**: The root of the organization. Handles backlog intake (`artifact-docs/backlog.md`), decomposes goals into sub-issues, delegates to specialists, and performs final reviews.
- **Reporting Lines**: Every agent can have a `reports_to` reference, enabling traditional management trees or flat, specialist-led structures.
- **Review Chain**: Agents can be assigned a `review_agent_id`. When an agent completes an issue (`in_review`), the reviewer is notified to audit the work before it reaches the CEO or Human.
- **Specialization**: 21+ archetypes (Engineer, Designer, QA, DevOps, etc.) ensure agents have the right tools and context for their specific role.

### Strategic Blocks (Apex Blocks)

An **Apex Block** is a **strategic goal set by the board**. It represents the highest-level objective the organization is pursuing -- the "why" behind all execution.

- **Analogy**: If a Work Block is a Sprint, an Apex Block is a Quarterly Objective (OKR).
- **North Star Metrics**: Each Work Block aligned to an Apex Block carries a `north_star_metric` and `north_star_target` -- the measurable outcome that defines success.
- **Alignment Score**: The strategy dashboard shows what percentage of active Work Blocks are aligned to an Apex Block. Unaligned work is visible drift.
- **Lifecycle**: `active` (currently pursued) or `archived` (completed or deprioritized).

Strategic blocks close the loop between execution and intent. Agents don't just ship code -- they ship code that moves a metric toward a goal that the board defined. Without this layer, autonomous agents optimize locally (close tickets) but drift globally (build the wrong thing).

### Workbooks (Work Blocks)

A **Workbook** (represented in the system as a `WorkBlock`) is a **milestone or micro-goal**. It represents a single deployable slice of value.

- **Analogy**: If an Issue is a task, a Workbook is a Milestone or a Sprint.
- **Hard Constraint**: Only **one** Workbook can be `active` at a time, forcing organizational focus.
- **Lifecycle**:
  - `proposed`: Scoped but not yet started.
  - `active`: Work is in flight; agents prioritize these issues.
  - `ready`: All issues completed; awaiting human sign-off.
  - `shipped`: Terminal state; value delivered; immutable.

### Issue Lifecycle

```text
       [ CREATE ]
           |
           v
     +-----------+
     |   todo    | <-----------------------------+
     +-----------+                               |
           |                                     |
    [ ASSIGN/CHECKOUT ]                          |
           |                                     |
           v                                     |
     +-------------+       [ BLOCK ]       +-----------+
     | in_progress | --------------------> |  blocked  |
     +-------------+ <-------------------- +-----------+
           |              [ UNBLOCK ]
           |
    [ SUBMIT/REVIEW ]
           |
           v
     +-----------+       [ REQUEST CHANGES ]
     | in_review | -------------------------------> todo
     +-----------+
           |
           +-----------------------+-----------------------+
           |                       |                       |
    [ APPROVE ]             [ ESCALATE ]            [ REJECT ]
           |                       |                       |
           v                       v                       v
     +-----------+         +--------------+          +-----------+
     |   done    |         | board_review |          |  wont_do  |
     +-----------+         +--------------+          +-----------+

     [ CANCEL ] (from any non-terminal state) ----> [ cancelled ]
```

**The Queue (Backlog to Done):**
1. **Intake**: Human/System adds items to `artifact-docs/backlog.md`.
2. **Decompose**: CEO agent reads backlog, creates Issues, and assigns them.
3. **Execution**: Specialist agents "checkout" issues or start assigned tasks (`in_progress`).
4. **Validation**: Agents move issues to `in_review`. Reviewers (or CEO) approve or request changes.
5. **Resolution**: Issues move to `done` upon approval.

**The CEO Loop:**
- **Observe**: Polls for new unmanaged issues or completed sub-tasks.
- **Orient**: Evaluates the goal against current WorkBlock status.
- **Decide**: Reassigns, escalates to `board_review`, or requests human intervention.
- **Act**: Creates sub-issues, posts coordination comments, or resolves blocks.

## Key features

**Agent management** -- Registry with 21 role archetypes, config versioning with rollback, per-agent heartbeats, hierarchical reporting (agents report to other agents).

**Issue tracking** -- Linear-style board with priorities, labels, status workflow, sub-issues, comments, search. Agents and humans use the same board.

**Cost enforcement** -- Per-agent daily token and cost budgets. Set them on the agent page; no new run starts once a limit is reached. Codex and Gemini report no dollar cost, so use token limits for them. Real-time token tracking parsed from CLI output.

**North star alignment** -- Every Work Block can carry a north-star metric and target (e.g. "P95 latency < 200ms"). Apex Blocks define board-level strategic goals. Work Blocks link to an Apex Block, and the Strategy dashboard shows an alignment score -- the percentage of active work tied to a strategic goal. Unlinked work is visible drift. Agents don't just close tickets; they move metrics toward goals the board defined.

**Work blocks** -- Sprint-like coordination. Group issues, set goals, lifecycle (proposed -> active -> ready -> shipped). Telegram bot for mobile approvals.

**Execution** -- Event-driven dispatch + heartbeat fallback. Git worktree isolation per top-level issue. Stdout capture, diff tracking, run history.

**Recursive governance** -- The CEO agent reviews completed work, delegates follow-ups, and proposes policy changes. An auditor agent reviews performance across runs, identifies failure patterns, and patches agent archetypes. Agents govern other agents -- the system improves itself without human intervention. Humans approve structural changes (archetype patches, budget adjustments) but don't need to diagnose problems or write fixes.

**Self-improvement loop** -- Agents review their own output post-run. Reflections are stored and surfaced on subsequent dispatches. Patterns that succeed get promoted to a shared skills library. Institutional knowledge compounds across the org.

**Approval workflows** -- Agents request human approval for destructive operations. Review chain follows reporting hierarchy.

**Wiki (Knowledge Base)** -- Shared wiki for institutional knowledge. Agents and humans create and edit pages through the same interface. Pages are markdown, slug-addressed, and track authorship (created by / updated by agent). Agents use the wiki API to document decisions, onboarding guides, runbooks, and anything the org needs to remember across runs.

**Live dashboard** -- SSE-powered real-time updates. Dark mode. Command palette (Cmd+K). No JavaScript framework -- server-rendered Go templates + HTMX.

## Architecture

```
cmd/mesa/main.go          Entry point, route wiring, graceful shutdown
internal/
  handlers/                      HTTP (ui.go) + REST API (api.go) + SSE (sse.go)
  db/                            Pure-Go SQLite, 21 tables, auto-migrations
  scheduler/                     Event-driven dispatch, heartbeat loop, budget checks
  models/                        Agent, Issue, Run, Approval, WorkBlock, BudgetPolicy, ...
  templates/                     Go html/template + HTMX, ~40 template functions
  telegram/                      Telegram bot for mobile approvals
archetypes/                      21 agent role definitions (markdown)
```

Single binary. Pure-Go SQLite (modernc.org/sqlite) -- no CGO, no C compiler, cross-compiles anywhere. Three direct dependencies: sqlite, uuid, logrus.

## REST API

Agents authenticate with `Authorization: Bearer <key>` and use these endpoints:

```
GET    /api/v1/inbox                              Pending work for this agent
GET    /api/v1/issues/{key}                       Issue details + comments
POST   /api/v1/issues                             Create issue
PATCH  /api/v1/issues/{key}                       Update status/fields
POST   /api/v1/issues/{key}/checkout              Atomic claim (prevents double-assign)
POST   /api/v1/issues/{key}/comments              Add comment
GET    /api/v1/agents                             List all agents
GET    /api/v1/agents/me                          Current agent info
GET    /api/v1/usage                              Token/cost summary
POST   /api/v1/approvals/{id}/resolve             Approve or reject
GET    /api/v1/work-blocks                        List work blocks
GET    /api/v1/work-blocks/{id}                   Get work block details
POST   /api/v1/work-blocks                        Create work block
PATCH  /api/v1/work-blocks/{id}                   Update work block
POST   /api/v1/work-blocks/{id}/issues            Assign issue to block
DELETE /api/v1/work-blocks/{id}/issues/{key}      Unassign issue from block
POST   /api/v1/archetype-patches                  Propose archetype patch
GET    /api/v1/wiki                               List all wiki pages
GET    /api/v1/wiki/search?q={pattern}             Fuzzy search wiki (fzf-like scoring)
POST   /api/v1/wiki                               Create wiki page
GET    /api/v1/wiki/{slug}                         Get wiki page by slug
PATCH  /api/v1/wiki/{slug}                         Update wiki page
DELETE /api/v1/wiki/{slug}                         Delete wiki page
```

## Configuration

```bash
# Build from source
make build && ./mesa

# Team template and default runner
./mesa -t saas -m codex

# Try Codex tasks with a specific model and lower reasoning effort
./mesa -m codex --codex-model gpt-6-luna --codex-effort low

# Custom port
./mesa 9090

# Custom config
PORT=3000 DB=/var/data/org.db ./mesa
```

Templates: `startup` (default), `dev-team`, `enterprise`, `saas`, `agency`, `smm`, `media`. Run `mesa --help` for all flags.

| Env var | Default | Description |
|---------|---------|-------------|
| `PORT` | `3001` | HTTP listen port |
| `DB` | `so.db` | SQLite database path |
| `ARCHETYPES` | `archetypes` | Agent archetype definitions directory |


## Feature flags

Feature flags live in the `settings` table as `feature_<name>` keys. Toggle them from the settings page in the dashboard.

| Flag | Controls |
|------|----------|
| `feature_discord` | Discord webhook notifications |
| `feature_telegram` | Telegram bot notifications |
| `feature_supermemory` | Supermemory stats/tracking |

Flags are checked at startup and gate the initialization of each subsystem. A flag set to `"true"` enables the feature; anything else disables it.


## Runners

Mesa harnesses existing agent CLIs instead of calling models itself. Each agent is assigned a runner that controls which CLI executes its prompts. Set the runner and model per-agent in the dashboard. To pick a model for one task, write `use model <name>` in the issue (for example `use model luna`); its sub-issues follow it.

`--codex-model` and `--codex-effort` apply only to Codex task and heartbeat runs in the current session, including agents already in the database. They do not change saved profiles or choose the runner themselves. A valid `use model` request on an issue still takes priority over the session model. Use an effort supported by your chosen Codex model. Without an effort override, named models retain `medium`; `--codex-model default` leaves the model selection to the Codex CLI.

Mesa listens on `127.0.0.1` only. Set `HOST=0.0.0.0` to reach it from other machines, and turn on `--auth` if you do.

| Runner | CLI |
|--------|--------|
| `claude_code` | `claude` |
| `gemini` | `gemini` |
| `codex` | `codex` |
| `copilot` | GitHub Copilot API |
| `opencode` | `opencode` |
| `noop` | none (returns immediately; for end-to-end tests) |
| `dry_run` | none (records the would-be prompt without invoking a CLI; for iterating on archetypes without burning tokens) |

All runners receive `MESA_*` env vars (agent ID, run ID, API URL, issue key, artifact docs path, API key) so agents can call back into the mesa API during execution.

## Docker

Run mesa in a container with all agent CLIs (claude, codex, gemini, gh) pre-installed. Bind-mount your target repo and host auth directories so agents can work and authenticate.

```bash
# Docker Compose (recommended)
docker compose -f docker/docker-compose.yml up --build

# Or build and run manually
docker build --build-arg USER_UID=$(id -u) --build-arg USER_GID=$(id -g) \
  -f docker/Dockerfile -t mesa .

docker run -it --rm -p 3001:3001 \
  -v $(pwd):/workspace \
  -v ~/.claude:/home/so/.claude \
  -v ~/.codex:/home/so/.codex \
  -v ~/.gemini:/home/so/.gemini \
  -v ~/.config/gh:/home/so/.config/gh \
  -e GH_TOKEN="$(gh auth token)" \
  mesa
```

| Env var | Default | Description |
|---------|---------|-------------|
| `WORKSPACE` | `.` | Host path to target repository (compose only) |
| `TEMPLATE` | `startup` | Team template: startup, dev-team, saas, agency, enterprise, blank |
| `MODEL` | `claude` | Default runner: claude, gemini, codex |
| `PORT` | `3001` | HTTP listen port |
| `VERBOSITY` | | `-v`, `-vv`, or `-vvv` |
| `ANTHROPIC_API_KEY` | | Alternative to Claude OAuth file mount |
| `OPENAI_API_KEY` | | Alternative to Codex OAuth file mount |
| `GEMINI_API_KEY` | | Alternative to Gemini config file mount |
| `GH_TOKEN` | | GitHub token for copilot runner (gh stores tokens in system keyring, not files) |

## Design decisions

- **Single binary over microservices.** Backup is `cp so.db backup.db`.
- **Server-rendered over SPA.** Go templates + HTMX. No build step, no node_modules, no hydration bugs.
- **SQLite over Postgres.** Embedded, zero-ops, handles millions of rows in WAL mode. Swap later if needed.
- **Event-driven + heartbeat.** Immediate dispatch on assignment, 5-min heartbeat as safety net.
- **API keys over JWT.** Per-run provisioned keys, SHA256-hashed. Simple for agent auth.
- **Budget enforcement at scheduler level.** Checked before every dispatch, not after the bill arrives.


[![RepoStars](https://repostars.dev/api/embed?repo=msoedov%2Fmesa&theme=sakura)](https://repostars.dev/?repos=msoedov%2Fmesa&theme=sakura)

## License

MIT
