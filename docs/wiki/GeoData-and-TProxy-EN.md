# HydraRoute Core 1.0.4: GeoData and TProxy

## Download GeoIP and GeoSite through a connection

1. Open **Hydra → GeoIP / GeoSite**.
2. Leave **Use connection to download Geo files** off to use the direct Internet connection.
3. To use a VPN, enable it and choose an existing SOCKS5 profile, e.g. RUSSIA or FOREIGN. Verify that the profile transfers traffic first.
4. Choose **+ List → Ready** and a provider such as Geo-Aggregator, or enter a verified custom URL. The small “!” explains that the preset sources are public GitHub databases.
5. Wait for validation. Each file has a timeout of up to ten minutes for slow LTE. A failing selected SOCKS5 profile or provider rate limit produces an error; the download never silently uses a direct connection.
6. Geo-Aggregator can be explicitly activated as the primary Geo database after validation against existing rules, with recovery/rollback. Merely listing a provider does not install the file.

**Delete:** removal is disabled when categories are referenced by routing. Update and verify the relevant rules first, then delete the unused database. Do not delete active .dat files manually.

## Optional native TProxy

Standard Core SOCKS5 operation is unchanged. Native Linux TProxy transparently intercepts IPv4 TCP/UDP clients on the selected LAN interface and applies Core's existing shared routing policy (Direct/Russia/Foreign/Block).

**Off by default.** Native support is not installed in Docker or unprivileged LXC. Install or update standard Core to 1.0.4 on a Debian/Ubuntu systemd host first. Administrative access, nftables and iproute2 are required. Keep a separate management path before enabling interception on a remote gateway. Disable M-UI Fusion interception before enabling HydraRoute.

Download the verified support files into a new private directory:

```bash
mkdir -m 700 hrcore-tproxy-v1.0.4
cd hrcore-tproxy-v1.0.4
base=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4
for f in SHA256SUMS native-tproxy.sh hydraroute-tproxy.service hydraroute-tproxy.socket 90-native-tproxy.conf; do
  curl -fsSL --proto '=https' --proto-redir '=https' "$base/$f" -o "$f" || exit 1
done
sha256sum -c --ignore-missing SHA256SUMS
```

Confirm OK for all four files. If needed, install nftables and iproute2 with your normal package manager (`sudo apt-get install nftables iproute2`). Then:

```bash
sudo bash native-tproxy.sh --install-support "$PWD"
```

This checks the standard Core service, checksums, kernel ownership and helper state. It may restart Core but does not enable interception.

Open **Hydra → TProxy settings**, below shared SOCKS5:

- Select the ingress LAN interface with the intended private client subnet.
- For a shared LAN/WAN interface, specify the on-link router address; unsafe ICMP redirect settings are rejected.
- Enable client interception, verify status, shared SOCKS5, real TCP/UDP and management access. Private networks and Tailscale are excluded.
- When switching between M-UI and HydraRoute, disable the first and verify it is off before enabling the other. Never forcibly remove foreign firewall rules.
- Disable before changing scope. If interrupted, use the recovery control; only verified owned objects are cleaned up.

Before standard uninstall, destructive reinstall, downgrade or support removal, disable TProxy in Hydra, verify the OFF state, then run from the same verified directory:

```bash
sudo bash native-tproxy.sh --remove-support "$PWD"
```

Do not manually remove unit files during interception. Removal refuses active or unverified objects.

[Release v1.0.4](https://github.com/Xenofan-git/HydraRoute-Core/releases/tag/v1.0.4) · [Install and update](https://github.com/Xenofan-git/HydraRoute-Core#readme) · [Русский](GeoData-and-TProxy-RU)
