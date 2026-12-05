# Установка на Debian / Ubuntu и в LXC (Proxmox)

> Статус: инструкция для проверяемой ветки улучшений v1.0.1. Опубликованный релиз пока не заменён. Чистые Debian ARM64 KVM LAN/localhost уже испытаны; отдельная приёмка LXC обязательна.

## Требования

- Debian или Ubuntu, AMD64 или ARM64, запущенная с systemd как PID 1.
- Root (в LXC sudo не нужен), интерактивная консоль или SSH.
- Доступ к репозиториям APT и GitHub либо подготовленный офлайн-комплект и установленные зависимости.
- Свободный порт 17890, частный IPv4 для прямого доступа из LAN.

В Proxmox создайте обычный непривилегированный системный контейнер Debian или Ubuntu с сетевым интерфейсом и IP. Core работает как пользовательская служба SOCKS5/Xray, не требует изменения системных маршрутов, DNS, firewall, доступа к /dev/net/tun или привилегированного контейнера. Не отключайте AppArmor и не ослабляйте настройки безопасности хоста для установки. Совместимость конкретной политики LXC должна быть проверена на стенде.

## Порядок установки

Откройте консоль целевой системы/контейнера, а не хоста Proxmox. Выполните команду из раздела Quick installation в README. При выборе LAN установщик предложит частный адрес целевой системы или контейнера. Введите логин и пароль администратора. После успешной проверки служб появится итоговый блок с URL, логином и состоянием автозапуска.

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
