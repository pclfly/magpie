# Notes for coding agents

This tree is a local build of `yetone/magpie` with the Proxy nodes work,
not pushed upstream; the two sections after this one are local.

## Secrets, commits and forking

Before a commit, and before forking or publishing, confirm the change
carries no key, password, token or runtime data: a credentials file
(`auth.json`, `migrations.json`, `plugin-auth.json`), a node or
subscription URL, a database, a log, a settings or config copy from a real
machine, a built `magpie.exe`. Take it out of the change and the
history before going on.

A merge result is pushed only after that check and the [code
standards](docs/code-standards.md#secrets-and-runtime-data)'s regression
checks pass at the pushed head: `gofmt -l` on the changed files, `go vet ./...`,
`go build`, and the tests the change touches, never a whole package —
`go test -tags nogui ./internal/kernel ./internal/gui -run 'Node|Bind'`, and
the GUI tests a change under `internal/gui/assets` touches, both engines. A
red suspected of local code is rerun as its two or three tests alone, never
the suite; a timeout means the scope was wrong — narrow it, never rerun the
same command. The commit body says what was run.

## Local build and sync

`start.bat` builds and runs it (gateway `127.0.0.1:3425`, web
`127.0.0.1:3430`);
`CGO_ENABLED=0 go build -tags nogui -trimpath -ldflags="-s -w" -o magpie.exe .`
builds the binary alone; `magpie.exe` and `magpie.exe~` are never
committed. Stop `magpie.exe` before a sync or rebuild: it holds the binary
and the index lock. Then `git fetch origin`, `git rebase origin/main`; the
local Proxy nodes code (`internal/kernel`, `plugins/proxynodes`,
`internal/gui/nodes.go`, `internal/gui/assets/plugins/proxynodes`) and
`internal/gui/core_budget_test.go`'s local app.js budget must survive it.

## Subsystem design and review

Read a subsystem's [design reference](docs/subsystems/README.md) before
changing it, and verify the source it links; a PR follows its
documentation, semantic-change and review rules.

## Code standards

Write and review against the [code standards](docs/code-standards.md).

## Community PRs

Before reviewing a community PR, read [contributors](docs/contributors.md):
what stops a review, what is closed unreviewed, and whose PRs are closed on
sight.

## Lessons

Read [LESSONS.md](LESSONS.md) before changing code: what recent merged work
got wrong, and the rule that would have caught it.

## Built-in subscriptions that a plugin serves

These built-ins are retired: reaching them can break their vendors' terms,
so they moved into community OpenCode plugins, which keeps magpie from
being banned. Each is served by the plugin named; the `movers` map in
`internal/provider/migrate*.go` is the source of truth, and
`TestMovedBuiltinsSayTheirPlugin` fails when a mover doesn't say so. What
runs for a moved subscription, Antigravity's withdrawal and the steps a bug
report goes through are in
[Provider and plugin ownership](docs/subsystems/provider-plugins.md); read
it before touching `internal/provider/migrate*.go`, `internal/plugin` or a
`move.state`.

| Subscription | id | Plugin (npm) |
| --- | --- | --- |
| Antigravity | `antigravity` | `@magpie-community/opencode-antigravity-auth` |
| Command Code | `commandcode-plan` | `@magpie-community/opencode-commandcode-auth` |
| Cursor | `cursor` | `@magpie-community/opencode-cursor-auth` |
| Devin | `devin` | `@magpie-community/opencode-devin-auth` |
| Factory | `factory` | `@magpie-community/opencode-factory-auth` |
| Grok | `grok` | `@magpie-community/opencode-grok-auth` |
| Kiro | `kiro` | `@magpie-community/opencode-kiro-auth` |
| Xiaomi MiMo | `mimo-app` | `@magpie-community/opencode-mimo-auth` |
| Qoder, Qoder CN | `qoder`, `qoder-cn` | `@magpie-community/opencode-qoder-auth` |
| WorkBuddy, WorkBuddy AI | `workbuddy`, `workbuddy-ai` | `@magpie-community/opencode-workbuddy-auth` |
| ZCode | `zcode` | `@magpie-community/opencode-zcode-auth` |
| Zed | `zed` | `@magpie-community/opencode-zed-auth` |

`gemini` (Gemini CLI) and the agy agent stay built in.

<!-- proma:memory:start -->
## 记忆维护

- **个人层（常驻）**：[user_profile.md](<C:\Users\Administrator\.proma-pro\memory\user_profile.md>)，跨项目共享，仅记录换个项目也成立的个人背景与稳定偏好。
- **项目护栏层（常驻）**：本文件（AGENTS.md，预算 ≤4000 非空白字符），只留本项目不看就会犯错的子项目结构、常用命令与红线；具体模块细节、排障经过和某日状态快照一律下沉到项目 memory/。
- **专题手册层（按需）**：[MEMORY.md](<C:\Users\Administrator\.proma-pro\agent-workspaces\magpie\memory\MEMORY.md>) 仅维护一行一条的场景路由索引（预算 ≤3500 字符，不写长篇结论摘要），详细主题按索引按需读取；过期或已合并的存量文件（含历史 project-preferences.md）通过可恢复归档移出有效入口。读取不等于核验，不编造用户事实。
<!-- proma:memory:end -->
