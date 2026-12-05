# Установка на Debian / Ubuntu и в LXC (Proxmox)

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

## Acceptance checklist (English)

Test clean Debian and Ubuntu hosts and ordinary unprivileged LXC containers, with systemd, on AMD64 and ARM64 where available. Confirm dependency handling, private-IP HTTPS from a separate client, local-only mode, authenticated session, unauthenticated 401, exact listeners, reboot, duplicate-install protection and no host firewall/routing or security changes. Record the actual platform and do not claim Proxmox acceptance from a KVM test.

## CI acceptance of unpublished candidates

The LXC workflow builds the Core from the current commit, downloads the stable release's custom Xray only after checking its pinned digest, and passes the verified bundle as a short-lived GitHub Actions artifact. The withdrawn v1.0.1 release is not required. Online-mode tests use a private TLS-verified mirror in the disposable runner (not a public GitHub release); local-bundle mode copies the same candidate into the guest after dependencies are installed. Both exercise restart, external HTTPS, unauthenticated API rejection, the actual interactive uninstaller, backup preservation and a fresh reinstall. The disposable LXC lab creates the veth on the host; guest systemd-networkd alone configures the static IPv4 and gateway. The test verifies network-online.target and the wait-online journal without changing shipped service dependencies, and requires panel recovery within 45 seconds after restart. A previous 120-second delay is treated as a regression. Separate actual Proxmox and clean Linux acceptance passed in the documented matrix; public v1.0.1 download remains a post-publication check.

The online lifecycle now starts from a disposable guest without curl, executes the exact public bootstrap body with only its URL redirected to the private TLS fixture, and verifies that curl was installed automatically before the installer ran. APT repositories are required for online dependency installation.
