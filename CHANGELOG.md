# Changelog

## 0.1.0-dev.6 · 2026-12-31

- Decode numeric and quoted connection ports for both bundled cores. Preserve partial dashboards and query the routing mode independently.
- Apply subscription updates and local overrides with checked reload and rollback. Isolate development shell files and hide subscription URLs from profile JSON.
- Add diagnostics, optional proxy probes, rule inspection, DNS queries, log tail, traffic history, node filtering, saved favorites and cancellable batch tests.
- Add temporary TUN trials with explicit route exclusions and timed recovery, plus offline data backup and migration.
- Unify version selection, verify bundles before installation and run local integration tests against both bundled cores.

All notable changes to TermClash are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Initial public-ready P0 MVP source tree.
- Root `termclashd` daemon with Unix Socket RPC, explicit method allowlist,
  Linux peer UID check, 0600 socket, per-method timeouts and root data layout.
- Mihomo and sing-box adapters: official release installation with SHA-256
  verification, binary and version verification, runtime config controller
  injection, loopback-authenticated health checks, proxy groups/nodes, selector
  switching and latency tests through each core's Clash-compatible local API.
- Transactional Core Manager: single active core, start/stop/restart, switch
  preflight validation, rollback from byte-copied runtime with original
  profile, port, API secret, binary and version, unexpected-exit detection and
  daemon restart reconciliation.
- Profile Manager: URL subscriptions, local YAML/JSON import, target-core
  validation, atomic updates, HTML rejection, backups/restore, editor
  workflow, auto-update scheduling and per-profile failure recording.
- Scriptable CLI with `--json`, stable exit codes and full P0 management
  commands; bilingual CLI/TUI help where relevant.
- FlClash-inspired, dependency-light TUI in Simplified Chinese and English
  (initially four pages; now seven: Overview, Profiles, Proxies, Cores,
  Requests, Traffic, Tools). Includes card/bento dashboard,
  sidebar navigation, status pills, group switcher, latency chips, forms,
  pickers, confirmations, error details, help, small-terminal handling and
  terminal restoration.
- TUI preferences now persist: choosing a language with `l` (or `--lang`)
  writes a 0600 client preference (`termclash/client.json` under the user's
  config directory), so the next TUI session uses it automatically; precedence
  is explicit `--lang`, saved preference, `TERMCLASH_LANG`, locale, English.
  Save failures keep the current-session change and show an error notice.
- Mouse support in the TUI via SGR mouse reporting: click sidebar pages, the
  language/help rows, dashboard start card, profile/core cards, proxy group
  bar and node rows, modal fields/items and explicit Confirm/Cancel/Close
  buttons. A second click on an already-selected node applies it (Selector
  groups only); automatic URLTest groups still only show the read-only notice.
  Wheel/right/drag events are ignored; all actions remain available from the
  keyboard.
- FlClash-like **Requests**, **Traffic** and **Tools** pages: real active
  connections and cumulative upload/download from the core's `/connections`
  API, close-connection confirmation, traffic bars aggregated by active target
  and exit, and a local Profile backup-history page with restore confirmation.
  The Requests page labels DNS as unavailable; Traffic explicitly covers only
  current-session totals and active connections (no fabricated day/week/month
  history); Tools labels WebDAV/remote backup as unimplemented.
- **Proxies page latency and ordering overhaul:** strategy groups now follow
  the subscription's `proxy-groups` order (Mihomo runtime YAML; `GLOBAL` moved
  last) so opening Proxies starts on the subscription's first group instead of
  filling the page with GLOBAL's all-node list. Nodes are always sorted by
  ascending latency (unmeasured/failed last) while preserving the selected
  node across refreshes. `t` tests the selected node; `T` or the clickable
  `[ Test all ]` button concurrently tests every unique real proxy across all
  groups (8 workers, existing `proxy.test` RPC), writes results to every group
  occurrence, marks failures as unmeasured and reports succeeded/failed
  counts. No new RPC or fabricated latency values.
- Backend/RPC support for `requests.snapshot`, `requests.close` and
  `proxy.endpoint`: optional adapter `Inspector`/`LocalEndpointProvider`
  interfaces, Clash `/connections` mapping + DELETE close, Mihomo/sing-box
  local mixed/http/socks inbound discovery, and manager/service dispatch.
- `termclash env`: prints POSIX proxy exports (`HTTP_PROXY`, `HTTPS_PROXY`,
  `ALL_PROXY`, `NO_PROXY`, lowercase aliases) for the active profile's local
  listener. `eval "$(sudo termclash env)"` applies to the current shell and
  its children only; starting a core does not automatically modify other
  terminals, new shells, system proxy or routes. The system-proxy env helper
  below covers new login shells; TUN remains intentionally absent.
- Modal keyboard parity: Left/Right move focus between Confirm/Cancel (and
  picker) buttons, Enter activates, Esc/q cancel selection/confirm/message/
  help sheets, while q stays a literal character in form text fields. Mouse
  button clicks work independently of the keyboard button focus.
- FlClash-style **Overview control center**: a power button that toggles the
  core immediately (Enter/Space/click, **no confirmation**; start prefers the
  last-used or only profile, otherwise opens only a profile picker), x/r direct
  stop/restart, live upload/download speed, peak, cumulative totals and
  sparklines, exit/active-connection summary, recent-connection and group
  previews, and arrow-key focus cycling across controls. Stop/restart no longer
  use confirm dialogs; delete/restore/close-connection still do.
- **Real traffic sampling**: `dashboard.snapshot` combines `/connections`
  totals, a daemon-side traffic tracker (per-runtime identity, bytes/sec from
  counter deltas, peaks, up to 60 recent samples, reset on core change),
  routing-mode capability and system-proxy status. Profile quota from real
  `subscription-userinfo` response headers is persisted on AddURL/Update and
  shown on the dashboard (or omitted when absent).
- **Routing-mode control**: optional `ModeController` for Mihomo using
  authenticated `/configs` GET/PATCH (`rule`/`global`/`direct`); sing-box honestly
  reports unsupported. New RPCs: `dashboard.snapshot`, `proxy.mode.set`,
  `system.proxy.set`; `status.get` now exposes `last_profile_id` and
  `system_proxy`.
- **System proxy + interactive bash hook**: the dashboard switch atomically
  writes or removes `/etc/profile.d/termclash-proxy.sh` (0644, loopback-only
  HTTP/SOCKS exports, `TERMCLASH_PROXY_ACTIVE=1` marker, shell-quoted, no
  credentials). `install.sh` idempotently installs a managed prompt hook in
  `/etc/bashrc` (and `/etc/bash.bashrc` when present): hooked interactive bash
  shells sync the env file at each prompt, so after leaving the TUI the
  **current bash terminal** automatically loads the proxy variables, and
  **new interactive bash / login terminals** load them automatically. Shells
  opened before the hook existed need a one-time `source /etc/bashrc` or
  reopen; non-bash/unhooked shells still need `eval "$(sudo termclash env)"`.
  The env file is removed on stop/unexpected exit/disable and regenerated on
  the next start/switch/restart/rollback or daemon reattach when still enabled;
  with no active core it shows `ON (pending)`; hooked shells unset the
  markers on the next prompt. `install.sh --uninstall` removes the env file
  and hook block. TUN/virtual-NIC toggles and route management remain
  unimplemented and are never faked.
- systemd unit, local install/uninstall script, Makefile cross-builds for
  Linux amd64/arm64, Apache-2.0 license, security/architecture/TUI/verification
  documentation, and unit/integration tests with fake cores and real Unix
  Sockets.
- Self-contained `make bundle` release archives: each now embeds the verified
  official **Mihomo v1.19.35** and **sing-box v1.14.10** binaries for Linux
  amd64 (and the corresponding arm64 bundle), plus both TermClash binaries,
  `install.sh`, README/LICENSE/NOTICE, third-party notices, full upstream
  license texts and a per-file SHA-256 manifest. `install.sh` seeds the bundled
  cores into `/var/lib/termclash/cores`, so no first-run `core install` or
  server-side GitHub download is required. `scripts/fetch-cores.py` pins asset
  URLs/versions/digests in `packaging/cores.lock.json`; `scripts/make-bundles.py`
  creates deterministic archives. `core install` remains as an optional online
  install/upgrade command.
- Standalone installer improvements: embedded systemd-unit fallback, layout
  discovery (`--from DIR`, `DIR/dist/`, `DIR/bin/`, a flat extracted bundle, or
  its own directory), bundled-core summarisation in `--dry-run`, and clearer
  diagnostics when binaries are missing or are not Linux ELF files.

### Not yet included

- P1: persisted day/week/month traffic history, live logs, DNS, rules.
- P2: TUN/virtual-NIC management, system-wide transparent routing, core binary auto-upgrade, multi-subscription merge,
  whole-installation export/restore.
- Non-root client channel (0.1 follows `root:root 0600` socket).
- Real Rocky Linux 9 + live core smoke test in CI; see
  [docs/VERIFICATION.md](docs/VERIFICATION.md) for the current evidence.
