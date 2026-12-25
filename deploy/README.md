# HydraRoute Core deployment template

This directory contains deployment templates only. Nothing here has been installed or enabled on NanoPi or the VPS.

- `systemd/hydraroute-core.service`: hardened systemd unit. It runs as an unprivileged `hydraroute` user, binds the API to loopback, validates/restores config at startup, uses explicit autostart, and schedules refresh every six hours with capped retries.
- `sysusers/hydraroute-core.conf`: system user declaration.

The unit has no host network capabilities and does not modify routes, firewall, DNS or interfaces. It needs ordinary outbound network access for subscription fetch and Xray proxy connections. Fresh installations offer a specific private IPv4 address for the built-in authenticated HTTPS listener on port 17890, using a local self-signed certificate. The installer prints its fingerprint and verifies login access and the unauthenticated API rejection. For loopback-only mode select local or pass --local-only; use SSH forwarding. Existing installations are not changed. The certificate is valid for 365 days and the selected IP must remain assigned. See [panel authentication](../docs/PANEL-AUTH.md).

Before installing, review `ExecStart`. It includes `-autostart`: Xray starts after a validated saved config is restored, and after successful scheduled/manual refresh. On a first install with no saved config the service remains up; add one or more profiles and call `POST /v1/profiles/refresh` to prepare the first config. If automatic Xray start is not desired, remove `-autostart`.

Profile encryption key path: `/var/lib/hydraroute/state/profiles/profiles.key`. Back it up together with encrypted profile files.

This repository change does not install or enable the unit. Enable it only during an approved deployment.


## Automatic recovery after reboot and process failure

Enable the Core unit at installation time so systemd starts it on every boot:

```sh
sudo systemctl enable --now hydraroute-core.service
```

The unit uses `Restart=on-failure` with a five-second delay and no start-rate lockout. Its `-autostart` option restores the last validated Xray configuration and starts Xray. When SmartDNS is enabled in the saved configuration, Core starts its sidecar after the Core DNS policy resolver is ready. Core supervises unexpected Xray and SmartDNS exits with bounded exponential retry delays (5 seconds up to 5 minutes); an explicit Stop action disables recovery for that component until it is started again. Health Monitor probes SmartDNS DNS readiness as well as process state.

A first-install system with no saved Xray configuration remains safely unconfigured; add profiles and prepare a valid configuration before expecting Xray to start. SmartDNS remains off unless its saved configuration is enabled.

## Optional panel updater (Linux ARM64 / AMD64)

The top-bar cloud button checks the latest stable release of Xenofan-git/HydraRoute-Core. The ordinary Core service remains unprivileged. A separate root-owned update agent communicates through a group-restricted local Unix socket; no TCP listener or sudo rule is added. The agent downloads only fixed asset names from this repository, validates SHA256 and ELF architecture, atomically replaces the Core executable, and verifies the new version and previous Xray running state via the local health endpoint. Failed readiness triggers binary rollback; a durable pending marker allows interrupted installs to be recovered at agent startup. Application data is not overwritten by the installer. This is binary rollback, not a rollback of application data migrations. The checksum is release integrity verification, not an independent cryptographic signature.

One-time bootstrap after transferring the architecture-appropriate versioned binary and the unit to the device (run as administrator, using the actual downloaded filenames):

```sh
sudo install -m 0755 hrapi-linux-arm64 /usr/local/libexec/hydraroute/hrapi-update-agent
sudo cp -a /usr/local/libexec/hydraroute/hrapi /usr/local/libexec/hydraroute/hrapi.before-updater
sudo install -m 0755 hrapi-linux-arm64 /usr/local/libexec/hydraroute/hrapi
sudo install -m 0644 hydraroute-update.service /etc/systemd/system/hydraroute-update.service
sudo systemctl daemon-reload
sudo systemctl enable --now hydraroute-update.service
sudo systemctl restart hydraroute-core.service
```

The updater assumes the documented binary path, systemd service name, local health API at 127.0.0.1:17890, and service group hydraroute. The root helper is a separate executable so replacing or failing to start Core cannot prevent its recovery. Future helper revisions require an administrator to update that separate executable and restart the helper. Avoid changing configuration or starting other administrative operations during a binary installation. Core/Xray can be briefly unavailable during restart. An unrecoverable pending update blocks further installs until an administrator repairs it.

The first official release is v1.0.0; v0.1.0 was a technical preview.

The release package must contain both Core and Xray architectures, the exact tested installer/uninstaller/bootstrap, both systemd units, the sysusers declaration, corresponding Xray source and license, build manifest, and SHA256SUMS. Use the accepted artifacts, not an untested replacement build. Publishing requires explicit approval and a separate public-download verification. The local build helper builds Core binaries only and is not a complete release packaging or publication command.

## Release installer (AMD64 / ARM64)

Download the installer from the v1.0.3 release, inspect it, then run:
```sh
curl -fL https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.3/install.sh -o install.sh
bash install.sh --verify-only
sudo bash install.sh
```
For installation without preinstalled curl, use the self-contained command in the bilingual root README. Run as root inside LXC or via sudo on ordinary Linux; no Tailscale is required. The installer selects Linux x86_64 (AMD64) or aarch64 (ARM64), checks release SHA256 and ELF machine type, and verifies the Core version and modified Xray revision 4e91203. 32-bit ARM is not supported. Required tools: bash, curl, coreutils, awk, Python 3, util-linux, systemd/systemd-sysusers; iproute2 and openssl for LAN mode. Fresh installs create a private GeoData directory, install both executables and the update agent, and enable the two systemd services. Download the GeoData preset and add profiles in the panel before preparing routes. Existing installations offer a Core-only update, confirmed clean reinstall with a private backup, or cancellation. For offline verification/installation, place the required release assets and SHA256SUMS in a directory and use --bundle DIR.

### Developer-only Xray replacement in an isolated test system

This legacy diagnostic option is retained for development and compatibility testing only; it is not the recommended end-user update workflow. Never substitute stock upstream Xray for the modified release build. For an isolated standard test installation with Xray running:
```sh
sudo bash install.sh --xray-only
```
The script validates the candidate against the saved config as the service user, saves the previous executable, swaps Xray, restarts only the Core service, and checks health; a failed readiness check restores the old binary. Existing Core, updater, GeoData, subscriptions, routing and unit files are untouched. This is a manual dependency update; the panel Update Agent still updates Core only. Do not run during profile refresh or other administrative changes. A reboot/power cut during the manual swap is not an automatic rollback scenario; the saved backup remains available. Nonstandard installations need manual deployment. Checksums are release integrity checks, not independent signatures.

The release's modified Xray source archive is the full corresponding source at 4e9120373ccc9f1ebae7dffeffaee012703c00f1, under MPL-2.0. See its included LICENSE and build manifest. The v1.0.3 tag identifies the Core source; the Xray revision is unchanged.


### Optional native TProxy (Linux systemd host only)

TProxy is OFF by default. Standard installation, Docker and unprivileged LXC
remain unchanged. The candidate bundle additionally includes
`native-tproxy.sh`, two private helper units and a scoped Core drop-in. Only
after installing the verified TProxy-capable Core binary, on a native
Debian/Ubuntu host with nftables and iproute2, explicitly enable **support**:

```sh
sudo bash native-tproxy.sh --install-support /path/to/verified-candidate-bundle
```

The command checks the manifest, existing Core identity, kernel ownership and
helper status; it restarts only Core, not other proxies. It does not enable
interception. The root helper is restricted to CAP_NET_ADMIN and an authenticated
Unix socket; Core remains unprivileged and gains only CAP_NET_RAW to let Xray
accept transparent sockets. Existing ExecStart and HTTPS settings are preserved.

Open Hydra → Настройки TProxy to choose the actual ingress interface and enable
the switch, after turning off other transparent interception. IPv4 TCP/UDP use
the shared SOCKS5 routing policy; the local SOCKS5 address in the panel is
informational and does not expose another service to LAN. To change scope,
disable first. A failed activation or unexpected kernel ownership is reported
instead of removing foreign rules. The recovery control attempts only cleanup
of durably verified native objects.

Before standard uninstall or a downgrade, disable interception through Hydra
and remove the optional support explicitly:

```sh
sudo bash native-tproxy.sh --remove-support /path/to/verified-candidate-bundle
```

This refuses removal when the root journal or reserved native objects remain.
Do not delete the helper files manually while traffic interception is active.
