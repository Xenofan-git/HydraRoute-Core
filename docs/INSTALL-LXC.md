# Установка на Debian / Ubuntu и в LXC (Proxmox)

> v1.0.2: 7 декабря 2026 года v1.0.2 прошла 72/72 проверки на Proxmox VE 9.3.1: непривилегированные LXC Debian 13 и Ubuntu 24.04 на AMD64 и ARM64, AppArmor enforce, штатный Nesting. Испытания проведены в изолированных QEMU TCG VM; это не сертификация нативного ARM64-оборудования. Для Ubuntu ARM64 использован проверенный корневой архив Canonical с исключением записей dev/ при подготовке шаблона. Не требуется Tailscale.
>
> v1.0.1: пройдены чистые Debian 13 AMD64/ARM64, нативная LXC-матрица Debian 12/Ubuntu 24.04 на обеих архитектурах и официальный Proxmox VE 9.3 ARM64 (Debian 13 полный цикл, Ubuntu 24.04 базовый цикл). Не требуется Tailscale. Это не гарантия совместимости с произвольной политикой контейнера.

## Требования

- Debian или Ubuntu, AMD64 или ARM64, запущенная с systemd как PID 1.
- Root (в LXC sudo не нужен), интерактивная консоль или SSH.
- Доступ к репозиториям APT и GitHub либо подготовленный офлайн-комплект и установленные зависимости.
- Свободный порт 17890, частный IPv4 для прямого доступа из LAN.

В Proxmox создайте обычный непривилегированный системный контейнер Debian или Ubuntu с сетевым интерфейсом и IP. Core работает как пользовательская служба SOCKS5/Xray, не требует изменения системных маршрутов, DNS, firewall, доступа к /dev/net/tun или привилегированного контейнера. Не отключайте AppArmor и не ослабляйте настройки безопасности хоста для установки. Совместимость конкретной политики LXC должна быть проверена на стенде.

## Совместимость системного контейнера

Современный systemd использует внутренние пространства имён для изоляции служб. Если сам контейнер не загружается либо systemd сообщает об ошибках NAMESPACE, проверьте совместимость версии LXC/AppArmor и штатную опцию Nesting в конфигурации Proxmox. Документация: https://pve.proxmox.com/pve-docs/chapter-pct.html ; upstream issue: https://github.com/lxc/lxc/issues/4402 . Nesting меняет доступность некоторых ресурсов procfs/sysfs и требует решения администратора хоста; установщик не включает его автоматически. Не используйте unconfined и не переводите контейнер в privileged ради установки. В CI проверяется отдельный непривилегированный контейнер со штатным generated-профилем и Nesting; это не подтверждает работу при любой политике хоста.

## Порядок установки

Откройте консоль целевой системы/контейнера, а не хоста Proxmox. Выполните команду из раздела 1 README. При выборе LAN установщик предложит частный адрес целевой системы или контейнера. Введите логин администратора (Enter — hydraroutecore) и задайте пароль с подтверждением. После успешной проверки служб появится итоговый блок с URL, логином и состоянием автозапуска.

Для LAN используется HTTPS на выбранном IP:17890, а HTTP остаётся только на 127.0.0.1:17890. Сверьте SHA256-отпечаток самоподписанного сертификата перед входом. Режим localhost требует SSH-туннеля для удалённого входа. Не открывайте порт в интернет. Закрепите IP, чтобы сертификат и адрес не менялись при перезагрузке.

## Диагностика

Если панель не открывается, сначала проверьте внутри контейнера:

```bash
systemd-detect-virt
systemctl status hydraroute-core hydraroute-update --no-pager
ip -4 addr show
ss -lntp 'sport = :17890'
curl --noproxy '*' -fsS http://127.0.0.1:17890/healthz
journalctl -u hydraroute-core -u hydraroute-update -b --no-pager -n 80
```

Ожидается работа двух служб и HTTP 200 для локального healthz. Для LAN должен быть отдельный HTTPS-слушатель на выбранном IP. Наличие только 127.0.0.1 означает локальный режим; используйте SSH-туннель, а не отключение авторизации.

Если systemd сообщает об ошибке namespace, mounts или ограничений контейнера, сохраните диагностику для разработчика. Не переводите контейнер в privileged и не отключайте защитные механизмы без анализа конкретной причины. Проверьте также доступность IP контейнера с клиентского устройства и настройки firewall хоста; установщик не меняет их автоматически.

После неудачной установки не удаляйте существующие файлы/состояние вслепую. Повторный запуск защищён от перезаписи. Сначала установите причину и сохраните диагностику.

## English

On a Debian or Ubuntu systemd host or unprivileged LXC, use the [one-line native installer in the README](../README.md#1-fresh-installation--step-by-step) in the guest console or SSH session, not on the Proxmox host. Use root directly in LXC or an account with sudo on ordinary Linux. Choose a private IP for LAN HTTPS, or localhost with SSH forwarding. Verify the certificate fingerprint before login; do not expose the port to the internet or weaken AppArmor.

### Acceptance checklist

Test clean Debian and Ubuntu hosts and ordinary unprivileged LXC containers, with systemd, on AMD64 and ARM64 where available. Confirm dependency handling, private-IP HTTPS from a separate client, local-only mode, authenticated session, unauthenticated 401, exact listeners, reboot, duplicate-install protection and no host firewall/routing or security changes. Record the actual platform and do not claim Proxmox acceptance from a KVM test.

## v1.0.2 в CI / v1.0.2 CI scope

[Матрица LXC v1.0.2 / v1.0.2 LXC matrix](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078918): Debian 12 и Ubuntu 24.04, AMD64 и ARM64. Core собран из проверяемого коммита, а модифицированный Xray загружается с проверкой закреплённого SHA-256. Сетевой сценарий использует частное TLS-зеркало, а локальный комплект запускается с заранее установленными зависимостями. Это не испытание публичной загрузки или любого хоста Proxmox; отдельная приёмка Proxmox VE 9.3.1 для v1.0.2 описана в начале документа.

The workflow builds Core at the tested commit, downloads the modified Xray only after verifying its pinned SHA-256, and passes the verified bundle as a short-lived GitHub Actions artifact. Network mode uses a private TLS-verified mirror, not public release endpoints; local-bundle mode copies the candidate into the guest after dependencies are installed. Both exercise restart, external HTTPS, unauthenticated API rejection, the actual interactive uninstaller, backup preservation and a fresh reinstall. This is native LXC CI, separate from the Proxmox acceptance. On 7 December 2026, v1.0.2 passed 72/72 Proxmox VE 9.3.1 checks: unprivileged Debian 13 and Ubuntu 24.04 LXC on AMD64 and ARM64, AppArmor enforce and standard Nesting. Tests ran in isolated QEMU TCG VMs; this is not native ARM64 hardware certification. The Ubuntu ARM64 template used a verified Canonical rootfs with dev/ entries excluded during preparation.

The online lifecycle starts without curl and executes the public bootstrap body with only its URL redirected to the private TLS fixture. It checks automatic curl installation. Guest systemd-networkd owns addressing and the default route in the disposable lab; CI checks network-online.target and requires panel recovery within 45 seconds after restart. APT repositories must be available to install missing packages.
