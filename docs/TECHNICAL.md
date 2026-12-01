# HydraRoute Core

**ARM64-ready VPN routing and Xray load-balancing core for Debian and Ubuntu.**

HydraRoute Core is a Go-based service for managing multiple VPN subscription profiles and compiling them into an Xray configuration. It is designed for ARM64 devices such as NanoPi, as well as standard Linux systems.

The project keeps subscription profiles isolated: each enabled profile receives its own loopback-only SOCKS5 endpoint and Xray balancer. An optional shared SOCKS5 inbound can apply ordered domain/IP rules and route traffic to a profile balancer, DIRECT, or BLOCK. The shared inbound is separate from the per-profile endpoints.

> **Project status:** Active development / pre-production. The core, API, parser, configuration compiler, encrypted profile storage, and runtime supervisor are implemented and covered by automated tests. Production deployment and integration with a host's network policy remain separate steps.

## Key features

- **Multi-profile architecture** — manage independent subscription profiles without mixing their nodes.
- **Subscription parsing** — supports VLESS, VMess, Trojan, Shadowsocks, SOCKS5, and HTTP(S) proxy links.
- **Transport support** — TCP, WebSocket, gRPC, XHTTP, and HTTPUpgrade where supported by the protocol and Xray.
- **Xray configuration compiler** — generates profile-specific SOCKS5 inbounds, outbounds, balancers, routing rules, and observability settings.
- **Load balancing** — supports random, round-robin, and least-ping strategies.
- **Encrypted profile storage** — subscription source data is encrypted at rest using AES-256-GCM.
- **HRNeo-style subscription manager** — per-profile server selection, select-all/clear-all, offline exclusion, keyword keep/exclude filters, automatic refresh interval, and Save/Cancel.
- **Live server measurements** — separate ICMP echo and per-outbound Xray Observatory delay/status, streamed to the dashboard; stale or unavailable measurements are never presented as fresh.
- **Per-profile refresh scheduling** — each URL subscription has its own auto-update toggle and interval; cached subscription bodies are encrypted with the profile and reused between due refreshes.
- **Selection persistence** — stores manual/automatic node selection and exclusions without persisting raw subscription credentials in selection state.
- **Embedded web dashboard** — responsive Midnight + Violet interface with dark/light themes, profile cards, shared SOCKS5 routing editor, and runtime controls.
- **Shared SOCKS5 routing** — optional dedicated inbound with ordered domain/IP rules, profile/DIRECT/BLOCK actions, and an explicit default route.
- **Local REST API** — loopback-only API for health, runtime status, profile management, routing configuration, refresh, selection operations, GeoIP/GeoSite readiness, and Watchlist status.
- **HRNeo-compatible Watchlist** — Core-owned Unix socket with MATCH/DUMP line protocol, rank-based suffix matching, bounded DUMP streaming, and a read-only status endpoint. GeoSite Domain/Full keys are expanded from the installed data file. Watchlist is an HRNeo-compatible suffix index, not an Xray route evaluator. Status explicitly identifies excluded patterns, IP conditions, Full-to-suffix approximation and possible target-order approximation when targets recur.
- **Core DNS policy resolver** — disabled by default, loopback-only UDP/TCP listener, Do53/DoT/HTTPS-only DoH upstreams, DHCP DNS discovery, host overrides, explicit rules, HRDNS longest-suffix block/allow lists for A/AAAA/SVCB/HTTPS records, source refresh scheduling, statistics, and managed Xray DNS integration. When SmartDNS is active it is the exclusive upstream; failures do not fall back to public DNS. Managed sources include the seven built-in HRNeo presets (HaGeZi Light/Multi/Pro, OISD small/big, AdGuard DNS Filter, StevenBlack) as well as custom HTTP(S) URLs. Separate persistent custom block and allow text lists are editable in the DNS dashboard and are merged into the same Core policy snapshot.
- **SmartDNS Release48.4 sidecar** — optional loopback-only DNS data plane with per-profile SOCKS-pinned upstream groups. The Core DNS resolver remains in front to enforce blocklist policy before profile-specific upstream selection.
- **Health Monitor and event journal** — periodic/manual read-only checks, fail/recovery hysteresis, resource metrics, bounded private event history, and live SSE updates in the dashboard.
- **Runtime supervision** — validates candidate configurations with Xray before activation and preserves the last known-good configuration on refresh failures.
- **Scheduled refresh** — independent per-profile schedules with capped exponential retry; disabled unless configured.
- **ARM64 and AMD64 builds** — cross-compilation for Linux ARM64/AArch64 and AMD64.

## Architecture

```text
Subscription source
       |
       v
Profile parser and selection state
       |
       v
HydraRoute configuration compiler
       |
       v
One profile = one SOCKS5 inbound + one balancer
       |
       +-------------------------------+
       |                               |
       v                               v
Per-profile SOCKS5              Optional shared SOCKS5
       |                               |
       v                               v
Profile balancer              Ordered domain/IP rules
                                       |
                                       v
                              Profile / DIRECT / BLOCK
       |                               |
       +---------------+---------------+
                       |
                       v
                  Xray runtime
       |
       v
Applications / router policy (configured separately)
```

Each profile has an independent loopback SOCKS5 endpoint. The optional shared inbound is also loopback-only and has an explicit default action so unmatched traffic cannot fall through to Xray's first outbound. The embedded dashboard is served by the same loopback API at `http://127.0.0.1:17890/`. The generated configuration does not install system routes, modify firewall rules, change DNS settings, or reconfigure network interfaces.

## Supported protocols

| Protocol | Supported link formats |
|---|---|
| VLESS | TCP, WebSocket, gRPC, XHTTP, HTTPUpgrade; TLS and REALITY where compatible |
| VMess | TCP, WebSocket, gRPC, XHTTP; TLS |
| Trojan | TCP, WebSocket, gRPC, XHTTP; TLS |
| Hysteria2 | Xray 26.1.18+ native Hysteria2 outbound, QUIC/TLS |
| Shadowsocks | SIP002 and legacy links |
| SOCKS5 | Proxy links |
| HTTP / HTTPS | Proxy links |

Protocol and transport combinations are validated against the bundled Xray version. REALITY is not accepted with WebSocket or HTTPUpgrade in the current implementation.

**Not currently supported:** IDN hostname normalization. Xray 26.10+ removed `allowInsecure`; imported links retain certificate verification, even when the source requests insecure TLS.

## Components

- `hrapi` — local REST API and runtime supervisor.
- `hrcore` — core command-line application and configuration functionality.
- `hrparse` — subscription/link parsing utility.
- **Xray** — proxy engine used to run the compiled configuration.

## Security model

- API listens on `127.0.0.1` by default; non-loopback bind addresses are rejected.
- API requests validate the loopback client and Host authority. Browser Origin checks require an exact authority match, including the port.
- Mutating API requests require JSON and enforce local-origin protections.
- Subscription fetching applies size/time limits and SSRF protections.
- Profile source data is encrypted at rest. The encryption key is stored separately from encrypted profile data.
- Runtime configuration and state files use restrictive permissions.
- Xray validates a candidate configuration before it replaces the active configuration.
- The service does not require network administration capabilities and does not manage host routes or firewall rules.

**Important:** Back up the profile encryption key together with the encrypted profile store. If the key is lost, encrypted profile data cannot be recovered. Keep the API bound to loopback; do not expose it directly to an untrusted network.

## Build

Requirements:

- Go toolchain (see `go.mod` for the module version).
- Linux, macOS, or Windows development environment; Linux is the primary deployment target.

Run tests and static analysis:

```sh
gofmt -w .
go test -count=1 ./...
go vet ./...
```

Build Linux binaries:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o hrapi-linux-arm64 ./cmd/hrapi
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o hrcore-linux-arm64 ./cmd/hrcore
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o hrparse-linux-arm64 ./cmd/hrparse

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o hrapi-linux-amd64 ./cmd/hrapi
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o hrcore-linux-amd64 ./cmd/hrcore
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o hrparse-linux-amd64 ./cmd/hrparse
```

The repository CI workflow runs formatting checks, tests, `go vet`, and Linux ARM64/AMD64 builds.

## Runtime and deployment

The release provides a single AMD64/ARM64 Linux installer including the modified Xray engine required by adaptive Observatory. See [deployment instructions](../deploy/README.md) for verification, fresh installation and a manual Xray-only upgrade. The panel Update Agent updates Core only.

The API defaults to `127.0.0.1:17890`. Xray executable and configuration paths must be supplied explicitly. Runtime auto-start and scheduled subscription refresh are opt-in settings.

HydraRoute Core is designed to coexist with other proxy clients. Integrating its SOCKS5 endpoint into a router policy is an explicit, separate network-administration task; the core does not create global routes or alter existing routing policies.

## Management API

**Startup configuration recovery.** With autostart enabled, the API recovery worker attempts to reconstruct a missing prepared Xray configuration from saved enabled profiles after the API listener and Core DNS startup succeed. It prefers existing provider caches (including expired caches) and uses the usual transactional validation and rollback; absent provider inputs may require a download. Existing unvalidated files are not automatically overwritten. Failures are recorded and retried with a 5-second to 5-minute backoff, independently of subscription refresh scheduling. A manual stop suppresses automatic startup and refresh-triggered starts for the current API service lifetime; a successful manual start clears that suppression. The next service restart retains the configured autostart policy.

**Static rule diagnostics.** The saved routing audit includes rule_diagnostics with structural precedence findings for active shared rules. It checks literal domain suffixes, exact opaque predicates, literal IP/CIDR containment, port ranges, source constraints, network and L7 alternatives. A shadowed finding means all native branches of a later rule are contained by one earlier rule; partial_branch means at least one whole native branch is covered. Different targets are flagged separately. Draft diagnostics additionally expand supported local geosite.dat/geoip.dat categories (including positive GeoSite attributes) with bounded reads and total expansion limits. The saved-config audit remains structural. Supported external domain references ext:<basename>.dat:<tag> are read only from the selected asset directory, with the same file safety checks. Standard assets take priority; at most four custom files, 64 MiB total reads, 24 category attempts, eight per file and 100000 expanded items per request. Missing, reversed, unsupported or over-budget categories are explicitly listed as unresolved and compared as opaque predicates. No arbitrary regex intersection, union of multiple earlier rules, or live traffic evaluation is performed; an empty report is not proof of absence of conflicts. Results and work are bounded, with truncation reported. The normal rule order and configuration are never changed.

**Visible default route.** The Rules table has a fixed final row representing the existing shared default_action/default_profile_id. Its target is editable in the table; Save applies it through the existing routing API. It is not an ordinary rule, cannot be removed or reordered, and does not affect independent profile inbounds. Current list-only rule import/export does not include this default action.

**L7 routing conditions.** Optional `protocols` selects http, tls, quic (any selected protocol matches). Native Xray protocol matching is ANDed with each destination/connection branch. HTTP/TLS require TCP; QUIC requires UDP. Active shared rules require the corresponding L7 sniffing settings; disabling required sniffing is rejected. Detection depends on observable traffic, not port numbers; unrecognized traffic follows subsequent rules/default. DNS and Watchlist cannot infer L7 from domain alone and use conservative connection-dependent handling. Settings apply on the next config build.

**Source conditions.** Optional `source_ips` (literal IPv4/IPv6 addresses and CIDRs) and `source_ports` (1–65535, comma-separated ports/ranges) constrain all native Xray branches using source/sourcePort. Source means the immediate inbound connection peer, not necessarily the original LAN device behind a router or proxy. The common SOCKS5 listener remains loopback-only. Source-only rules use the existing transport match_type. DNS and Watchlist use the same conservative handling as transport-dependent rules.

**Transport conditions.** Optional `destination_ports` (1–65535, comma-separated ports/ranges) and `network` (empty/any, tcp or udp) compile to native Xray port/network fields on every branch. Use `match_type: transport` with no destination values for transport-only rules; at least one condition is required. DNS uses general settings when connection-dependent rules may match; Watchlist omits the first such rule and later entries and reports partial coverage. Existing rules without these fields are unchanged.

**Per-rule common SOCKS5 participation.** Legacy rules participate in the shared inbound when enabled. Set `shared_disabled: true` to omit that rule from shared routing, automatic strategy, DNS rule selection and Watchlist. Dedicated profile SOCKS5 listeners are unaffected and always route independently to their own balancers while the profile is enabled. DIRECT/BLOCKED have no dedicated listener. A shared exclusion does not change the global common listener or its default route.

**Mixed rule operators.** Existing mixed rules use OR (empty or `or` match_operator) and emit adjacent Xray domain/IP entries. An explicit `and` requires both groups and emits one native Xray rule. Values within each group are alternatives. DNS falls back to general settings when an earlier AND rule might match but the destination IP is unknown. Legacy Watchlist publishes only the prefix preceding the first AND rule and reports partial coverage; it cannot attest joint matches.

**Automatic routing domain strategy.** With no manual override, enabled shared SOCKS5 rules containing IP, CIDR or GeoIP select Xray IPOnDemand; domain-only rules select AsIs. Disabled rules do not affect the selection. Explicit native strategies remain available in advanced settings and are preserved. The compiler and prepared-config audit share the same selection logic. A previously saved empty strategy takes effect under the new automatic semantics the next time configuration is prepared; existing running Xray configuration is not silently rewritten on startup. IPIfNonMatch with an explicit catch-all may skip the DNS resolution pass.

The embedded dashboard uses the loopback-only API. The shared routing configuration is persisted in a private `routing.json` file under the configured state directory. Each profile card has a **Серверы** action: it opens the HRNeo-style subscription manager. Selection is stored separately from keep/exclude filters, so changing filters does not destroy manual picks. Direct/manual links bypass subscription filters. URL subscription bodies are cached inside the encrypted profile store; per-profile auto-refresh fetches only due sources and uses cached bodies for the rest. The original two measurement columns are kept distinct: ICMP echo is a host-level reachability test, while proxy delay and `offline` state come from the running Xray Observatory.

- GET /v1/geodata/status — inspect the fixed GeoIP/GeoSite assets, sizes and SHA-256.
- GET /v1/watchlist/status — inspect the local MATCH/DUMP socket and partial-coverage counters.
- The Core Watchlist socket is created only after a shared routing configuration has been successfully prepared. Its path is /var/lib/hydraroute/state/watchlist.sock (mode 0600); it never reuses HRNeo's /var/run/hrneo.sock.
- MATCH <name> removes one trailing dot, lowercases, checks exact and parent suffixes, and chooses the lowest numeric rank. DUMP streams T, K, and END records. Targets map to Core profile IDs, DIRECT, or BLOCK; IP-only targets may appear in T, but IP/CIDR entries are not domain K records.
- GeoSite Domain/Full records are expanded; GeoSite Plain/Regex and Xray keyword/regexp patterns are not enumerable concrete keys and are reported as partial coverage by /v1/watchlist/status.
- `GET /v1/profiles` — list profile metadata.
- `POST /v1/profiles` and `DELETE /v1/profiles` — create and delete profiles.
- `POST /v1/profiles/refresh` — compile stored subscriptions and prepare the Xray configuration.
- `POST /v1/profiles/preview` — prepare the credential-free server list, per-profile filters, selection state, and auto-refresh settings for the subscription manager.
- `PUT /v1/profiles` — update profile settings, filters, auto-refresh schedule, and manual Picked/Excluded selection together; the runtime configuration is validated before activation.
- `POST /v1/profiles/refresh` — refresh all subscriptions, or only the selected profile when `profile_id` is supplied.
- `GET /v1/observatory/status?profile_id=<id>` — read real Xray Observatory results for the selected profile.
- `GET /v1/profiles/ping?profile_id=<id>` — Server-Sent Events stream matching HRweb's `proxy.pingServers` interaction: `links`, separate per-node `echo` (ICMP) and `ping` (Xray proxy delay/alive) events, then `done`. The Xray Observatory API exposes status retrieval but no force-probe RPC, so this stream waits for the next real observation cycle; it does not fabricate results or restart Xray.
- `GET /v1/selections?profile_id=<id>` and `PUT /v1/selections` — retained for backwards compatibility. The dashboard now saves profile filters and selection together through `PUT /v1/profiles`. Missing server identities are retained for review; an empty manual pool is supported and omits that profile's balancer.
- `GET /v1/routing` and `PUT /v1/routing` — read, validate, persist, and apply shared SOCKS5 routing rules.
- `GET /v1/runtime` and `POST /v1/runtime` — inspect and control the managed Xray process.
- `GET /v1/refresh/status` — inspect scheduled refresh status.

Mutating endpoints require a same-origin JSON request. The dashboard does not expose the API beyond loopback.

## Current limitations

- Hysteria2 requires Xray 26.1.18 or newer; unsupported Hysteria2 URL options fail validation rather than being silently ignored.
- IDN hostname normalization is not implemented.
- Host routing, firewall, DNS, and router-policy integration are intentionally outside the core's scope.
- Review dependency provenance and licensing before redistribution or public binary releases.

## License

No license has been added yet. Until a license is published, the source is not granted an open-source redistribution license. Check the provenance and licensing of bundled third-party components separately.

---

**HydraRoute Core** — independent profiles, controlled routing, and Xray-based load balancing.

### Dashboard browser tests

The CI test job runs Playwright against the embedded dashboard assets with a local API fixture. It exercises the subscription manager, streamed echo/proxy ping events, offline exclusion, keyword filtering without losing manual picks, per-profile auto-refresh settings, and empty manual-pool handling. The browser is Chromium headless; the test fixture does not start Xray or modify host networking.

## Optional Core DNS resolver

The resolver is an opt-in Core component. It is disabled by default and binds only to `127.0.0.1` (UDP and TCP, default port `5353`). Supported upstreams are classic DNS (Do53), DNS-over-TLS (DoT), and DNS-over-HTTPS (DoH; HTTPS is mandatory and redirects cannot downgrade to HTTP). The resolver supports ordered upstream fallback, hosts overrides, custom domain block/allow rules, and optional query statistics. Truncated Do53 UDP replies are retried over TCP; blocked AAAA requests do not fall through to upstreams.

- `GET /v1/dns`, `PUT /v1/dns` — read or transactionally update resolver configuration.
- `POST /v1/dns/service` with `start` or `stop` — manage the resolver and update only the Core-owned Xray configuration.
- `POST /v1/dns/check` — resolve a test domain through the configured Core upstreams.

Automatic provider discovery reads the active default-route interface and DHCP-provided DNS options. It does not use `resolv.conf` as a provider source. Core DNS does not change `/etc/resolv.conf`, NetworkManager settings, system DNS, host routes, firewall rules, or LAN interception.

DNS now has two deliberately separate layers:

- **Core DNS policy resolver** (loopback UDP/TCP, default `127.0.0.1:5353`) owns hosts, explicit rules, blocklist/allowlist evaluation and statistics. Blocklists are fetched and parsed by the persistent source manager, retain last-known-good data after failed refreshes, and support manual refresh plus a global daily local-time schedule (default `04:30`, configurable interface binding). Block/allow decisions use HRDNS longest-suffix semantics: the most-specific matching suffix wins; allow wins only at the same exact suffix. Managed blocklists apply to A, AAAA, SVCB and HTTPS queries; blocked queries receive the HRDNS-style NOERROR/SOA negative answer (30-second TTL and pinned default SOA tuple), while other record types continue upstream resolution.
- **SmartDNS Release48.4 sidecar** (loopback, default `127.0.0.1:5354`) owns profile-specific upstream selection. Each enabled profile receives its own SOCKS-pinned upstream group. When SmartDNS is started through the API, Core DNS becomes its exclusive policy front: blocked queries are answered before forwarding, and all other queries go only to SmartDNS. A SmartDNS failure returns SERVFAIL; it never falls back to public/DHCP DNS and bypasses the profile path. SmartDNS cannot be started unless the Core DNS policy resolver is running, and the policy resolver cannot be stopped while SmartDNS is running.

Both services remain disabled unless explicitly enabled. The Core DNS resolver does not edit system DNS, install routes, or modify firewall rules. Managed URL blocklists and configured block/allow domain sets are evaluated by the Core DNS policy front using HRDNS longest-suffix precedence. The SmartDNS compiler emits only profile-routing domain sets; it does not emit native SmartDNS address rules for block/allow sets, avoiding inherited-address-flag conflicts such as a child block beneath a parent allow. The Core policy front is refreshed when either managed lists or SmartDNS configuration changes. CI validates the policy precedence tests and the pinned SmartDNS runtime under AMD64 and ARM64/QEMU; deployment and runtime acceptance on NanoPi remain pending. This is not yet a claim of complete HRNeo DNS parity.

## Operations: Health Monitor and event journal

HydraRoute Core exposes a read-only local Health Monitor and a structured event journal:

- `GET /v1/health/monitor` — latest component health and local system metrics.
- `POST /v1/health/check` — run an immediate health check.
- `GET /v1/health/settings`, `PUT /v1/health/settings` — configure interval, timeout, failure and recovery thresholds.
- `GET /v1/events?limit=100&after_id=0` — read the bounded event history.
- `GET /v1/events/stream?after_id=0` — receive structured events over Server-Sent Events.
- `DELETE /v1/events` — clear the local event history.

The journal retains at most 500 records and is stored in the private Core state directory. Event messages deliberately exclude subscription URLs, credentials, raw request bodies and generated configuration contents. Health checks inspect only Core-owned services, GeoIP/GeoSite readiness, Watchlist state, and read-only local disk/memory metrics. They do not change host routes, firewall rules, interfaces, or system DNS.


Shared routing domain resolution is a global Xray setting, not a per-rule no-resolve switch. An unset domain_strategy preserves the previous compilation (AsIs without IP rules, IPIfNonMatch with IP rules). Explicit IPOnDemand resolves a hostname when an IP condition is evaluated before the catch-all; AsIs matches IPs already supplied. IPIfNonMatch may not reach its second pass because the shared default always matches. Changing this setting can affect DNS requests and route selection; existing configurations are not migrated automatically.

## Diagnostic journal durability

The bounded asynchronous writer synchronizes every successfully written JSONL record with the filesystem before considering it committed. Directory metadata is synchronized on log rotation, new log creation and diagnostic-mode replacement. Sampling limits and the four-file rotation policy are unchanged. During normal service operation, file synchronization is performed by the writer, not the Health Monitor producer. A slow or failed filesystem can still fill the bounded queue; pending records and errors remain visible.

On startup, Core scans all retained diagnostic JSONL files (up to 4 × 4 MiB), counts invalid UTF-8/JSON or missing record identity, and preserves damaged bytes. Invalid records are skipped by the recent-record API. A partial trailing record is separated from subsequent appends. The diagnostics status reports `startup_scan_complete` and `corrupt_records_at_startup`; the latter is a count in retained files at startup, not a lifetime count or proof of zero data loss. Unexpected reset can still interrupt an in-flight write or discard pending records, and physical media may not honor durability guarantees.

## Diagnostic journal durability

The bounded asynchronous writer synchronizes every successfully written JSONL record with the filesystem before considering it committed. Directory metadata is synchronized on log rotation, new log creation and diagnostic-mode replacement. Sampling limits and the four-file rotation policy are unchanged. During normal service operation, file synchronization is performed by the writer, not the Health Monitor producer. A slow or failed filesystem can still fill the bounded queue; pending records and errors remain visible.

On startup, Core scans all retained diagnostic JSONL files (up to 4 × 4 MiB), counts invalid UTF-8/JSON or missing record identity, and preserves damaged bytes. Invalid records are skipped by the recent-record API. A partial trailing record is separated from subsequent appends. The diagnostics status reports `startup_scan_complete` and `corrupt_records_at_startup`; the latter is a count in retained files at startup, not a lifetime count or proof of zero data loss. Unexpected reset can still interrupt an in-flight write or discard pending records, and physical media may not honor durability guarantees.
