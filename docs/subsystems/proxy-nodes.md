# Proxy nodes

The nodes of the Clash subscriptions a user added, made reachable to
magpie as one proxy per node on loopback, so that an account or a key goes
out through the node the user bound it to — and measured, so that the user
can see which node is worth binding.

## Responsibilities and sources of truth

| Part | Responsibility | Source |
| --- | --- | --- |
| Subscription | `Parse` reads a Clash YAML document's `proxies` list into `Node`s, in the file's order, and keeps the document for `Plan`. One holding only `proxy-providers` is refused with what to do, since the nodes come from a vendor's own list. A body that isn't a Clash document — a vendor's list of node links, base64 of one URI a line — is read as that: ss, vmess, vless, trojan, hysteria2, anytls and tuic become the proxies their own clients send, named by the link's fragment, and two links named alike are numbered. | [`subscription.go`](../../internal/kernel/subscription.go), [`links.go`](../../internal/kernel/links.go) |
| Merging | `Merge` writes the one document the kernel runs: every turned-on subscription's proxies, in the state's order, plus nothing else of the vendors'. A node whose name another subscription's already takes is carried as `name (subscription)`, since one kernel can't hold two proxies called alike; a vendor's `proxy-groups` is dropped, because a group picks its own node and two vendors' groups would name nodes the other doesn't have. | [`subscription.go`](../../internal/kernel/subscription.go) |
| Fetching | `Fetch` gets one subscription's document through magpie's global proxy choice, with the user's headers, bounded at 8 MiB. It asks as any client first: a vendor that serves a list of links (朵朵机场: 29 nodes) serves the whole list that way, where its Clash file carries a few of them (three). A vendor that refuses that ask, or answers something that isn't a subscription, is asked again as the kernel it runs — `clash.meta/<version>` — since a vendor gates its Clash file on a Clash client's agent. A document that parses replaces the copy kept of that subscription; one that doesn't is kept beside it as `subscription-<hash>.broken`, never over it, so a vendor's maintenance page doesn't unbind every account. The first subscription's copy stays where it always was, `cache/kernel/subscription.yaml`; every one added after has its own file, named by its id. `Loaded` is the kept copy, which the kernel starts from. A subscription the user imported from a file of their own has no address: `ImportSource` keeps the file as that subscription's copy and it is never fetched (`Refresh` says so) — importing it again is how it is updated. | [`state.go`](../../internal/kernel/state.go) |
| Keeping nodes out | A subscription's `Exclude` words and the nodes the user turned off (`State.Off`) are left out of the merge, so neither the kernel nor a test carries them: a word matches a node's name in either case, and an off node stays in the page's list to be turned back on. A node with a port can't be excluded or turned off — that port is where an account goes out today — so `SaveSource` and `SetOff` refuse one and name it. | [`manager.go`](../../internal/kernel/manager.go), [`subscription.go`](../../internal/kernel/subscription.go) |
| A port that stopped answering | A port is where an account goes out, so a port whose node goes quiet takes that account offline. `WatchHealth` measures the nodes that serve ports every `healthEvery` (60s), and a node that has failed `healthFails` (3) times in a row hands its port to a node that answers — the fastest one that carries no port of its own — and the kernel is started again on it. The choice is a test young enough to trust (`healthFresh`, 10 minutes) when one exists; with none, those nodes are measured then — `healthProbe` (8) of them, `healthWorkers` (4) at a time, the ones measured before first by their old numbers — so a port is never moved onto a node whose last number is hours old. The port stays the pick's, so an account's address doesn't change; the plan's listener pins the standin instead (`Binding.Served`). A standin that fails is replaced the same way (its own node first, if it answers again); a standin whose own node recovers stays until the user moves it back (`POST /api/nodes/standin`), since a node that flaps must not move an account twice a minute. It is saved in `kernel.json` (`State.Standins`), so a restart keeps the port where it answers. | [`health.go`](../../internal/kernel/health.go) |
| Planning | `Plan` gives each picked node a port and writes mihomo's configuration: one `mixed` listener per pick, `listen: 127.0.0.1`, pinned to that node — or to the node that serves its port now (`PlanServed`). The port is a hash of the **subscription's id and the node's name** — the name alone for the one subscription magpie had before there was a list — so a subscription rewritten around a node doesn't move it, and a second subscription added later (which may rename a colliding node in the kernel) doesn't move an account's port either. A name whose port another holds steps over it; two nodes of one plan that collide are refused with both named. | [`config.go`](../../internal/kernel/config.go) |
| The configuration's shape | The document keeps the nodes' own fields and drops what would decide a request or reach the kernel: `external-controller`, `secret`, `tun`, `dns`, `hosts`, `rule-providers`, `proxy-groups`, the vendor's own listeners and ports, and its rules (replaced by `MATCH,DIRECT`, since every request arrives through a listener already pinned to a node). `allow-lan` stays false. | [`config.go`](../../internal/kernel/config.go) |
| The binary | mihomo `v1.19.34`, fetched on first use into `cache/kernel/<version>/`, for windows/amd64, windows/arm64, linux/amd64 and linux/arm64. mihomo publishes no checksum file beside a release, so each file's SHA-256 is pinned in `builds`; a build whose checksum isn't pinned is refused rather than run unverified, and a download whose bytes don't match is discarded before it is unpacked. amd64 takes the `compatible` build, which runs where the vendor's default needs newer instructions. | [`binary.go`](../../internal/kernel/binary.go) |
| The control interface | `Start` starts the kernel with the plan's configuration plus one `external-controller` magpie writes for itself: `127.0.0.1`, a port free at that start and outside the nodes' range, and a secret made for that start (`WithControl`). It is how a node is tested without a listener of its own, which is what lets a hundred-node list be measured on a 512-port range. It is in the configuration file the kernel runs and nowhere else: not in `kernel.json`, not in an API answer, not on the page. | [`run.go`](../../internal/kernel/run.go), [`probe.go`](../../internal/kernel/probe.go) |
| Running | `Start` writes the configuration and runs the binary with `-f`/`-d`, in a process tree of its own (`proc.StartTree`: a job on Windows, which ends with magpie; a session on Unix, which does not). So a start first ends the kernels no live magpie owns and waits for the ports the plan binds to be free (`clearPorts`, [`leftovers.go`](../../internal/kernel/leftovers.go)): a kernel left behind by a magpie that is gone — a command that did its work, one that was killed — would otherwise hold those ports and answer for the kernel just started. The processes are listed by `proc.Family`, which reads `/proc` where `ps` isn't there to ask (a minimal container image). It then waits until every planned port answers, or the process ends first, and reports the process's own ending then. `Stop` says whether the process ended; one that didn't is ended by the next start. `TestConfig` asks mihomo `-t` before anything starts, so a vendor's broken node is a message there rather than a kernel that fails every request through one port, and a `-t` run asked for without a deadline of its own gets `testConfigWait`. | [`run.go`](../../internal/kernel/run.go) |
| The manager | `Manager` holds the state saved in `kernel.json` (the subscriptions, the nodes picked from each, `autoStart`), starts and stops the one kernel, and on `Refresh` drops the picks a new list no longer has. A subscription the vendor refuses keeps the copy kept of it rather than taking every bound account offline. `WatchRefresh` checks while magpie runs for an enabled online subscription more than a day old (`Stale`) and fetches the due lists again; a local file and a turned-off subscription are never due. | [`manager.go`](../../internal/kernel/manager.go) |
| Testing | `Test` measures the delay through each pick in the background, eight at a time, and records each as it lands, so a page testing a vendor's eighty nodes isn't one long request. A test asks the kernel's control interface (`/proxies/<name>/delay`) to reach `http://www.gstatic.com/generate_204` through that node within five seconds: the kernel makes the connection, which is the only way to measure a node with no listener. Results are kept in memory with the time they were measured. | [`probe.go`](../../internal/kernel/probe.go), [`manager.go`](../../internal/kernel/manager.go) |
| The plugin | `plugins/proxynodes` is the one owner of the process: `Apply` makes the manager, `Serve`s it for the API and the page and keeps the function that takes it out (a disposed plugin's manager is retired, and starts no kernel), starts `WatchHealth` (cancelled on dispose), and `Stop`s it on dispose, so turning the plugin off ends the kernel. `autoStart` in `kernel.json` starts it at magpie's start, in the background, and only where magpie serves (`plugin.ServesPages`): a command that does its work and ends starts none, since nothing would stop the kernel it left. A subscription last read more than a day ago is fetched first, and the nodes that have ports are measured once the kernel is up; the start runs on the plugin's own context, so one under way when the plugin goes ends with it. Where magpie serves, `WatchRefresh` also runs on the plugin's context, fetching an enabled online subscription again once it is more than a day old while magpie stays running; a local file imported from a file of the user's own and a turned-off subscription are never checked. `InUse` counts the nodes picked, which keeps the plugin on while an account is bound. Magpie stopping disposes of the plugins (`pluginrt.Stop`), which ends the kernel. | [`proxynodes.go`](../../plugins/proxynodes/proxynodes.go) |
| The gate | `kernel.Serve`/`Served`/`Current` hold the manager the plugin put in place. Off, the API answers that the plugin is off rather than starting or stopping a kernel nothing owns. A manager taken out — another `Serve` replaced it, or the plugin was disposed — is retired: it starts no kernel after that, whatever still asks it to. | [`serve.go`](../../internal/kernel/serve.go) |
| The binding adapter | `internal/nodebinds.Store` implements `kernel.BindingStore` using the provider package's public API. `plugins/proxynodes` supplies it with `kernel.WithBindings` when it constructs its manager. Provider persistence therefore remains outside the kernel package, and there are no package-global write callbacks. The first bind is adopted even when `kernel.json` had no prior binds. | [`binds.go`](../../internal/nodebinds/store.go), [`binds.go`](../../internal/kernel/binds.go) |
| The API | `/api/nodes` (the state, the subscriptions, the nodes, the kernel, the test in progress), `/api/nodes/subscription` (a subscription added, saved under its id, imported from a file, deleted, turned on or off, or fetched again — `op` is `add`, `save`, `import`, `delete`, `enable` or `refresh`; an import sends the file's `file` name and its `content`), `/api/nodes/picked` (the nodes picked; the kernel restarted on the new plan), `/api/nodes/kernel` (start, stop, restart — a restart is a start, the plan made again), `/api/nodes/autostart`, `/api/nodes/off` (a node turned off, or back on; the kernel restarted), `/api/nodes/standin` (a port moved onto another node, or back onto its own — what the page's Move back does, and what `WatchHealth` does by itself), `/api/nodes/bind` (an account or a key to a node, or back to the provider's — or `targets`, several at once, which is the page's ticked rows — a key is named by the id its list gives it, `provider.KeyID`, which is what `keyProxies` keeps, and the answer is the drawing: the page takes every write's answer as its state), `/api/nodes/provider` (a provider's own row set to a node's port, or back to the settings' proxy), and `/api/nodes/test` (the delay through the nodes named). A bind is refused unless the kernel is running on that node: one picked but not started would fail every request through it. | [`nodes.go`](../../internal/gui/nodes.go) |
| A provider's own row | A provider's row — the Proxy line its editor shows — set to a node's port, or back to the settings' proxy: `/api/nodes/provider`, written to `providers.json` as the editor's Custom would be, so the row and the page say the same thing. The accounts and keys with no node of their own go through it; a row whose port moved is set again from the page rather than followed by a bind. It needs the kernel running, as a bind does. | [`nodes.go`](../../internal/gui/nodes.go), [`store.go`](../../internal/nodebinds/store.go) |
| The page | A `nav.page` part in `assets/plugins/proxynodes/`: the kernel's state and its start, stop and restart buttons, the subscriptions with their node counts, the count a word keeps out, last read and on/off, the form a subscription is added or edited in (its address or a file of the user's own, its user agent, its words), the nodes with their delays, a switch for whether each is carried, a tick for a test and the port each picked one has — filterable by subscription — and the accounts and keys grouped under their provider — five or more of them start folded away, its head showing and hiding them, and its own row stays out of the fold — filterable by it and by the node they go out through (the accounts on one node ticked together and taken to another), ticked to take one node together, each choosing the node it goes out through, and each provider's own row — the Proxy line its editor shows — set to a node's port here too. It reads itself again while a test runs. | [`client.js`](../../internal/gui/assets/plugins/proxynodes/client.js) |

## How a binding is used

The node's address, `http://127.0.0.1:<port>`, is what a provider's
`AccountProxies` entry or a key's entry holds, so the gateway's existing
choice (`provider.ProxyChoice`) sends that account through that node with
no change to the gateway at all. The port comes from the **plan**, never
from the name alone: a node whose port another stepped over would
otherwise be given an address nothing listens on.

A bind of a provider that is gone is taken out of the state at the next
start (`ProviderExists`, set by `internal/provider` like the writes):
nothing could write its address, since the provider isn't there to hold
one, and the page has no provider to take it back on, so every start would
ask again and say so. A bind of a key the provider removed or replaced is
taken out the same way (`AccountExists`): no account row can show it and
no request can use it, and counting it made the page say accounts go out
through a node the account list never had. A provider that is switched off
is still there, and its binds wait for it; a bind whose *node* is gone
stays, as the page's to fix.

## A port whose node stops answering

A node with a port is measured every minute while magpie runs — three
failures in a row and its port moves onto the fastest node that answered,
carrying no port of its own. That is the one place magpie measures without
the user asking, and only the nodes that serve ports (a handful), never a
vendor's whole list. An account's address (`http://127.0.0.1:<port>`)
doesn't change: the listener keeps the port and pins another node, which is
why the page's accounts box and its *stale* marker need no change.

## Which nodes are carried, which listen, and how often a node is tested

A node is **carried** (in the kernel's configuration, so it can be tested)
unless a word of its subscription's names it or the user turned it off. A
node **listens** when it is given a port, which is what an account or key
can be bound to, or while it answers on another node's port as its standin.
The 512 ports of `20001`–`20512` are for those alone, not for a vendor's
whole list.

A port is 512 of them, `20001`–`20512`, and each is a listener mihomo
holds open. A node gets one only when the user gives it one — which is what
makes it a node an account or a key can be bound to. Every other node is
still in the kernel's configuration (its proxy has to be, or a test
couldn't reach it), so a vendor's 300-node list costs one line of
configuration per node and not a port.

- **A subscription is read** when it is added or edited (the form's Save
  and fetch), when its Update now is pressed, when Update all is, at
  magpie's start when it was last read more than 24 hours ago, and while
  magpie runs when it becomes more than 24 hours old (`WatchRefresh`, a
  timer that checks whether an enabled online subscription is due and fetches
  it again). Not by a start: ticking a node restarts the kernel and must not
  ask four vendors for their lists. One the user imported from a file of
  their own is never read, and a turned-off subscription is never fetched:
  the file is the subscription, and importing it again replaces it.
- **A node is measured** when its Test button is pressed, when Test
  selected or Test all is, when it is given a port for the first time, and
  once at a start for the nodes that already have ports. No timer: a test
  is a real connection through a vendor's node, and eighty of them every
  few minutes is traffic the vendor meters.
- **A result ages**: it is kept with the time it was measured and the page
  dims one older than ten minutes, rather than measuring again behind the
  user's back. A subscription read again drops its nodes' results: they
  describe a list that is gone.

## Constraints

- A Clash YAML with a `proxies` list is read, and a vendor's list of node
  links (base64 of one too), whether it was fetched or imported from a
  file. One whose nodes live only in `proxy-providers` is refused with what
  to do rather than guessed at.
- A node is bound by its subscription and its name, so renaming it in the
  subscription drops the pick; ports stay tied to the subscription's id and
  the name, not to positions and not to the name the kernel carries it by.
- The kernel listens on loopback only, and never on the gateway's port
  (3425) or the window's (3426 and up): `PortFirst` is 20001. Its control
  interface is loopback too, on a port no node's listener may take.
- One kernel serves one plan, and one machine holds one kernel: a start
  ends the kernels no live magpie owns (a magpie that is gone, and its own
  lost one) and refuses a port another process holds, naming it. A kernel
  another magpie is running is left to it.
- One kernel serves one plan: every turned-on subscription's nodes are in
  it. A subscription whose nodes have ports can't be turned off or deleted
  until they are given back — those ports are where accounts go out today.
- The nodes list's tabs are All, Enabled (carried: not turned off and not
  filtered out), Listening (a picked node with its address, or a node
  serving another node's port, while the kernel runs), Not listening (no
  listening port, or the kernel stopped) and Failed (its last test failed;
  a node never tested is not failed) (`pnNodeMatch` in [`client.js`](../../internal/gui/assets/plugins/proxynodes/client.js),
  `plugin-proxynodes-tabs.test.cjs`).
- Two subscriptions can name a node alike. The kernel's name for the
  second is `name (subscription)`; the page, the picks and the bindings
  never use the kernel's name, only the subscription's.

## Verification

```sh
go test -tags nogui ./internal/kernel ./internal/gui ./internal/cli ./internal/pluginrt ./plugins/proxynodes
node --test internal/gui/tests/i18n-keys.test.cjs
```

`TestANodeKeepsItsPortAcrossRewrites` holds the stability the ports rest
on; `TestTwoSubscriptionsKeepTheirNodesApart` holds that adding a
subscription doesn't move the first one's ports; `TestTheConfigCarriesOnlyWhatMagpieWrites`
holds what the configuration may and may not carry, and
`TestTheControlInterfaceIsNotTheTestedConfig` that the control interface is
the start's alone; `TestADelayComesFromTheKernel` and
`TestADeadNodeIsTheKernelsOwnWords` hold what a test asks and what it says;
`TestTestMeasuresEachPickOnce` holds the run; `TestFetchAsksAsAClashClient`
holds the agent a vendor's Clash list is asked with; `TestWordsKeepNodesOut`
and `TestAWordCannotTakeAPort` hold a subscription's words, and
`TestANodeTurnedOffIsNotCarried` a node the user turned off;
`TestALinkListIsTheNodes` holds a vendor's link list as a subscription (the
base64 of it too, two links named alike, and a scheme it doesn't read),
`TestALocalSubscriptionIsImported` holds a subscription from a file of the
user's own (kept, never fetched, imported again, refused over a fetched one)
and `TestANodesImportsALocalFile` the page's import,
`TestFetchFallsBackToAClashClient` that a vendor which refuses a plain ask is
asked as a Clash client, and `TestFetchKeepsALinkListWithoutAskingAgain` that
a list is taken as it comes; `TestALinkListBecomesAKernelConfig` (run by hand:
`KERNEL_REAL_LINKS`, `KERNEL_REAL_BIN`) checks a real vendor's links against
mihomo's own `-t`. `TestAPortMovesOffANodeThatStoppedAnswering` holds the failover (three
failures, the port pinned to the fastest node that answers, the address
unchanged), `TestAFreshTestDecidesWithoutMeasuring` and
`TestAStaleTestIsMeasuredAgain` that freshness rule (a minute-old number is
taken as it is, an hour-old one is measured again), `TestAPortComesBackWhenItsStandinGoes` and
`TestAStandinStaysWhileItsOwnNodeAnswers` what happens after it (a standin
replaced, and one kept until Move back), `TestSetStandinMovesAPortByHand` the
page's own move, `TestATurnedOffNodeCannotServeAPort` the switch, and
`TestTheDrawingSaysWhoServesAPort` what the page is told.
`TestANodesKernelRestarts`, `TestANodesExcludedWordsAreSaved`,
`TestANodesOffAndOn`, `TestANodesBatchBind` and
`TestANodesProviderGetsANode` hold the page's new writes; `TestStartReadsTheKeptCopy`
and `TestARefreshThatFailsKeepsTheKeptList` hold a vendor outage;
`TestWatchRefreshFetchesADueOnlineSubscription` holds the runtime timer
fetching a due online subscription and leaving a local file and a
turned-off subscription alone, and `TestStaleAndNextRefreshSkipLocalAndTurnedOff`
holds which subscriptions it looks at;
`TestTheSingleSubscriptionMagpieHadBecomesTheFirst` holds the state read
from a magpie before the list, and `TestSavingTheFirstSubscriptionEditsIt`
that its empty id is never taken for an add; `TestTurnOffRefusesWhileNodesHavePorts` and
`TestDeleteRefusesWhileNodesHavePorts` hold the refusal;
`TestAPlanStepsOverAPortAnotherHolds` and `TestAPlanRefusesTwoNodesOnOnePort`
hold the collisions; `TestEveryBuildMagpieKnowsIsChecksummed` fails when a
build is added without its SHA-256. `TestNodesOffSaysSo` holds that the API
answers "off" with the plugin off rather than acting,
`TestANodesBindNeedsARunningKernel` holds the refusal,
`TestAnUnbindNeedsNoKernel` that taking a binding back needs nothing
running, `TestABindOfAProviderThatIsGoneIsTakenOut` that a bind of a
provider that is gone is taken out of the state and never written again,
`TestABindOfAProviderThatIsThereIsKeptWhenItsNodeIsGone` that one whose
provider is there is kept whatever its plan can't carry, and
`TestANodesTestMeasuresThePickedOnes` that the page's Test
button measures what it was given and the page reads the answers back.
`TestLeftoverKernelsAreTheOnesNoLiveMagpieOwns` holds which kernels a start
ends (a magpie that is gone, and this process's own lost one; not another
magpie's, not a mihomo of the user's own, not a process that only names the
folder), `TestAStartRefusesAPortAnotherProcessHolds` that a port another
process holds is refused rather than answered for, `TestAStartOnFreePortsRuns`
that a start on free ports runs, `TestAManagerTheGateTookOutStartsNoKernel`
and `TestAManagerAnotherOneReplacedStartsNoKernel` that a manager the gate
took out starts nothing, and `TestACommandThatEndsStartsNoKernel`
(`plugins/proxynodes`) that a command which does its work and ends starts no
kernel.
`plugin-proxynodes-bind.test.cjs` (the browser suite) holds that a row says
the node just chosen: the bind's answer is the page's state, and a row's
node is read from the binds, so a page that kept the ones it first read
held the node the account had left until Refresh (2026-11-18).
`TestEveryRouteHasACommandOrIsNamed` (in `internal/cli`) fails when a route
is added without being named there, and `i18n-keys.test.cjs` holds the
page's words: its own in the plugin's file, the core's in `i18n.js`, never
the same word in both.

The tests never reach the network and never fetch a real kernel:
`startTree`, `portsAnswer`, `ensureFn`, `testConfigFn` and `probeFn` stand
in for the process, its ports, the download, `-t` and the delay. The
configuration this package writes was checked against a real mihomo
`v1.19.34` (`-t`, a listener answering on 20001, a dead node refused with
502, and `/proxies/<name>/delay` answering through the control interface)
when it was written; that check is not in the suite.

## What this adds to magpie's own files

Feature logic and assets are kept in local packages and plugin directories:

- `internal/kernel/` contains node planning, persistence state, and process management.
- `internal/nodebinds/store.go` adapts provider persistence through the provider API.
- `plugins/proxynodes/` owns the built-in plugin lifecycle.
- `internal/gui/nodes.go` and `internal/gui/nodes_binds.go` implement the route handlers.
- `internal/gui/assets/plugins/proxynodes/` contains the page registered through `nav.page`.

The remaining core integration points and their removal conditions are listed in [Custom development](../custom-development.md).
