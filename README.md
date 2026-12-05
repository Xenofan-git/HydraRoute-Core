# HydraRoute Core

**Debian / Ubuntu · Linux ARM64 & AMD64 · Xray 26.11.9**

[Русский](#русский) · [English](#english) · [Releases](https://github.com/Xenofan-git/HydraRoute-Core/releases) · [Issues](https://github.com/Xenofan-git/HydraRoute-Core/issues)

---

## Русский

### О проекте

**HydraRoute Core** — самостоятельная система управления прокси-подключениями, балансировкой и раздельной маршрутизацией для Debian и Ubuntu. Она рассчитана на одноплатные компьютеры (NanoPi, NanoPC и другие ARM64-устройства), обычные компьютеры и серверы AMD64. Не требует KeeneticOS или Entware.

Проект развивает идеи оригинального **[HydraRoute Neo для Keenetic / Entware](https://github.com/Ground-Zerro/HydraRoute/tree/main/Neo)** (автор Ground-Zerro). [Оригинальный репозиторий HydraRoute](https://github.com/Ground-Zerro/HydraRoute). Core — самостоятельная реализация для Linux с иной архитектурой, а не пакет Entware и не официальная сборка автора HRNeo.

**Возможности:**
- Веб-панель, независимые подписки, фильтры и автоматическое обновление серверов.
- Отдельные SOCKS5 для подключений и общий SOCKS5 с правилами по доменам, IP и геокатегориям, выбором балансировщика, Direct или Block.
- Собственный модифицированный Xray 26.11.9 (`4e91203`): адаптивный Observatory, ручные опросы, контрольные проверки при потере WAN и полный опрос после восстановления.
- Smart Health Monitor, Watchdog, журнал событий и расширенная диагностика на 24 часа.
- Управление GeoIP/GeoSite, диагностика пересечения правил, DNS Do53/DoT/DoH, статистика и блокировка рекламы.
- Автозапуск через systemd, отдельный агент обновления панели и зашифрованное хранение подписок.

Core не меняет системные маршруты, сетевые интерфейсы, firewall или системный DNS. Подключение роутера или приложений к его SOCKS5 настраивается отдельно. Опциональный SmartDNS — отдельная зависимость, не входит в базовый установщик.

### 1. Быстрая установка

**Одна команда для Debian / Ubuntu (ARM64 и AMD64):**

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh && { if [ "$(id -u)" -eq 0 ]; then bash install.sh; else sudo bash install.sh; fi; }
```

Команда автоматически выбирает последний стабильный релиз GitHub (сейчас v1.0.0), а не тестовую ветку. Выпускаемая версия установщика сама фиксирует версию своего комплекта. Поддержка чистой установки в LXC ещё проверяется.

Установщик сам скачает HydraRoute Core, **наш модифицированный Xray 26.11.9 (`4e91203`)** и необходимые файлы служб, проверит контрольные суммы и архитектуру, установит агент обновления и включит автозапуск. Вручную скачивать отдельные бинарники не нужно.

Требуется 64-битная Debian или Ubuntu с systemd, права sudo и доступ к GitHub. ARMv7 и i386 не поддерживаются. Если системные утилиты ещё не установлены, сначала выполните:

```bash
sudo apt update && sudo apt install -y ca-certificates curl bash coreutils gawk python3 util-linux systemd
```

Существующая установка и сохранённые настройки не перезаписываются. Для обновления используйте раздел ниже.

<details>
<summary>Дополнительно: предварительный просмотр и проверка установщика</summary>

Если хотите проверить скрипт и пакет до запуска с правами root:

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh
less install.sh
bash install.sh --verify-only
sudo bash install.sh
```

Контрольные суммы проверяют целостность файлов релиза, но не являются независимой цифровой подписью.

</details>

### 2. Проверка установки

```bash
systemctl status hydraroute-core --no-pager
systemctl status hydraroute-update --no-pager
/usr/local/libexec/hydraroute/hrapi -version
/usr/local/libexec/hydraroute/xray version
curl -fsS http://127.0.0.1:17890/healthz
```

Ожидаемые версии: Core `v1.0.0`, Xray `26.11.9`, коммит `4e91203`. На чистой установке API может быть здоровым при `runtime.configured=false` и `runtime.running=false`: сначала нужны подключения и подготовленная конфигурация.

### 3. Доступ к веб-панели

На самом устройстве откройте **http://127.0.0.1:17890/**. Для удалённого доступа с компьютера используйте SSH-туннель:

```bash
ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP
```

Замените `USER` и `SERVER_IP` на своего пользователя и IP/имя сервера (в том числе адрес Tailscale при наличии). Оставьте SSH-сессию открытой и откройте тот же адрес в браузере на компьютере. Не публикуйте локальный API напрямую в интернет.

### 4. Первоначальная настройка

1. В разделе «Hydra» / GeoData загрузите необходимые базы GeoIP и GeoSite. Готовые источники доступны в панели. Проверяйте наличие нужных категорий; дополнительные базы могут отображаться отдельно от стандартных файлов.
2. В «Подключения» добавьте подписку или поддерживаемые ссылки. Выберите серверы, фильтры, стратегию балансировки и параметры обновления.
3. Подготовьте конфигурацию и запустите Xray, если он ещё не запущен. В «Монитор» убедитесь, что первый полный опрос завершился.
4. При необходимости включите общий SOCKS5 и создайте правила маршрутизации. Учитывайте порядок правил и последнее правило «По умолчанию».
5. При необходимости включите службу DNS, настройте DNS-серверы и блокировку рекламы.
6. В Smart Health Monitor проверьте адаптивное управление Observatory. При использовании модифицированного Xray и включённом адаптивном режиме управление должно быть доступно после начального опроса.

Порты SOCKS5 задаются настройками профилей. Они не должны совпадать друг с другом. Подключайте приложения к соответствующим локальным SOCKS5, используя указанный в панели порт.

### 5. Автозапуск и журнал

Установщик включает автоматический запуск обеих служб. Проверить:

```bash
systemctl is-enabled hydraroute-core hydraroute-update
sudo journalctl -u hydraroute-core -n 100 --no-pager
sudo journalctl -u hydraroute-core -f
```

Для отдельного перезапуска Core:

```bash
sudo systemctl restart hydraroute-core
```

Это может кратковременно прервать трафик. При наличии сохранённой валидной конфигурации Core восстанавливает Xray при старте. Расширенная диагностика сохраняет срок действия на диске и возвращается к обычному режиму после 24 часов; не запускайте новую суточную сессию без необходимости.

### 6. Обновление и резервное копирование

Кнопка обновления в панели проверяет новые стабильные версии **Core**, проверяет хеш и архитектуру, сохраняет прежний бинарник и выполняет проверку работоспособности с откатом при неудаче. Установленная версия не обновляется повторно только из-за замены файлов в релизе с тем же номером.

Для уже работающей стандартной установки, где запущен Xray, доступно отдельное обновление **только Xray**:

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh && { if [ "$(id -u)" -eq 0 ]; then bash install.sh --xray-only; else sudo bash install.sh --xray-only; fi; }
```

Скрипт проверяет сохранённую конфигурацию новым Xray, сохраняет старый бинарник, заменяет его и проверяет запуск Core. При неудачной проверке запуска восстанавливается предыдущий бинарник. Профили, правила, DNS, GeoData и службы не перезаписываются. Не выполняйте во время других административных операций. При аварийном отключении питания в момент ручной замены автоматический откат не гарантирован; резервная копия остаётся. Нестандартные установки обновляйте вручную.

| Назначение | Путь |
|---|---|
| Бинарники | `/usr/local/libexec/hydraroute/` |
| Конфигурация Xray | `/var/lib/hydraroute/config/xray.json` |
| Состояние и подписки | `/var/lib/hydraroute/state/` |
| GeoData | `/var/lib/hydraroute/state/geo-assets/` |
| Журнал диагностики | `/var/lib/hydraroute/state/diagnostics/` |
| Ключ шифрования подписок | `/var/lib/hydraroute/state/profiles/profiles.key` |

Перед обновлением сохраняйте приватную резервную копию всего `/var/lib/hydraroute`, включая ключ шифрования, и индивидуальных настроек systemd. Храните копию в защищённом месте; не публикуйте её в GitHub Issues.

### 7. Установка без доступа к GitHub с целевого устройства

Скачайте на другом компьютере из релиза `install.sh`, `SHA256SUMS`, `hrapi-linux-<arch>`, `xray-linux-<arch>`, `hydraroute-core.service`, `hydraroute-update.service`, `hydraroute-core.conf`, где `<arch>` — `arm64` или `amd64`. Перенесите файлы в один каталог на целевом устройстве:

```bash
bash install.sh --verify-only --bundle .
sudo bash install.sh --bundle .
```

Для обновления только Xray: `sudo bash install.sh --xray-only --bundle .`

### 8. Удаление HydraRoute Core

```bash
curl -fsSL https://raw.githubusercontent.com/Xenofan-git/HydraRoute-Core/main/deploy/uninstall.sh -o uninstall.sh && { if [ "$(id -u)" -eq 0 ]; then bash uninstall.sh; else sudo bash uninstall.sh; fi; }
```

Команда запрашивает подтверждение, останавливает и отключает штатные службы Core и агента обновлений, переносит файлы программы, настройки и базы данных в закрытую резервную копию `/var/backups/hydraroute/uninstall.*`. Другие приложения, Xray вне каталога Core, сетевые настройки и системная учётная запись не удаляются. Для предварительного просмотра используйте `sudo bash uninstall.sh --check` (или `bash uninstall.sh --check` от root). Нестандартные установки требуют ручной проверки. Скрипт проверен на имитации systemd; проверка полного удаления в реальном LXC ещё не завершена.

### Статус и исходники

В релизе v1.0.0 опубликованы обе архитектуры Core и модифицированного Xray, соответствующие исходники Xray и лицензия MPL-2.0. Core и Xray совместно проверены на ARM64-устройстве T6; AMD64 и ARM64 Xray прошли интеграционные проверки (ARM64 также через QEMU). Проверки установочного комплекта и изолированный запуск службы прошли; полная приёмка установщика на чистых Debian/Ubuntu обеих архитектур и физические испытания отказов ещё продолжаются. Тег v1.0.0 исторический; фактические ревизии сборок указаны в описании релиза.

[Техническая документация](docs/TECHNICAL.md) · [Актуальная ветка разработки](https://github.com/Xenofan-git/HydraRoute-Core/tree/integration/t6-ui-geodata-20261129) · [Подробности сборки Xray](https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.0/Xray-BUILD-MANIFEST.txt)

---

## English

### About the project

**HydraRoute Core** is a standalone proxy connection manager, load balancer and split-routing service for Debian and Ubuntu. It targets ARM64 single-board computers (NanoPi, NanoPC and others) as well as AMD64 computers and servers. It does not require KeeneticOS or Entware.

The project builds on the ideas of **[HydraRoute Neo for Keenetic / Entware](https://github.com/Ground-Zerro/HydraRoute/tree/main/Neo)** by Ground-Zerro. [Original HydraRoute repository](https://github.com/Ground-Zerro/HydraRoute). Core is an independent Linux implementation with a different architecture, not an Entware package or an official HRNeo build.

**Features:**
- Embedded web dashboard, independent subscriptions, node filters and scheduled refresh.
- Per-profile and optional shared SOCKS5 listeners with ordered domain, IP and GeoData rules, balancer, Direct and Block targets.
- Custom Xray 26.11.9 (`4e91203`): adaptive Observatory, manual rounds, offline sentinel checks and full probing after WAN recovery.
- Smart Health Monitor, watchdog, event history and 24-hour extended diagnostics.
- GeoIP/GeoSite management, rule overlap diagnostics, Do53/DoT/DoH DNS, statistics and ad blocking.
- systemd autostart, separate panel update agent and encrypted subscription storage.

Core does not change host routes, interfaces, firewall or system DNS. Router/application integration with its SOCKS5 endpoints is configured separately. Optional SmartDNS is a separate dependency, not included in the base installer.

### 1. Quick installation

**One command for Debian / Ubuntu (ARM64 and AMD64):**

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh && { if [ "$(id -u)" -eq 0 ]; then bash install.sh; else sudo bash install.sh; fi; }
```

The command automatically selects the latest stable GitHub release (currently v1.0.0), not a development branch. Each published installer pins its own matching bundle version. Fresh LXC installation acceptance is still pending.

The installer automatically downloads HydraRoute Core, **our modified Xray 26.11.9 (`4e91203`)** and the required service files, verifies checksums and architecture, installs the update agent, and enables autostart. No separate binary downloads are necessary.

Requires 64-bit Debian or Ubuntu with systemd, sudo privileges and GitHub access. ARMv7 and i386 are unsupported. If the required system utilities are missing, run:

```bash
sudo apt update && sudo apt install -y ca-certificates curl bash coreutils gawk python3 util-linux systemd
```

Existing installations and saved settings are not overwritten. For updates, see the section below.

<details>
<summary>Optional: inspect and verify the installer first</summary>

To review the script and verify the package before running it as root:

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh
less install.sh
bash install.sh --verify-only
sudo bash install.sh
```

Checksums provide release integrity verification, not an independent digital signature.

</details>

### 2. Verify installation

```bash
systemctl status hydraroute-core --no-pager
systemctl status hydraroute-update --no-pager
/usr/local/libexec/hydraroute/hrapi -version
/usr/local/libexec/hydraroute/xray version
curl -fsS http://127.0.0.1:17890/healthz
```

Expected versions: Core `v1.0.0`, Xray `26.11.9`, revision `4e91203`. A healthy fresh API can report `runtime.configured=false` and `runtime.running=false`: connections and a prepared configuration are required first.

### 3. Open the web dashboard

On the device itself, open **http://127.0.0.1:17890/**. For remote access, create an SSH tunnel from your computer:

```bash
ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP
```

Replace `USER` and `SERVER_IP` with your own account and host address (a Tailscale address can also be used when available). Keep the SSH session open and visit the same URL in your local browser. Do not expose the loopback API directly to the internet.

### 4. Initial configuration

1. In the Hydra / GeoData section, download the GeoIP and GeoSite databases you need. Built-in providers are available. Check the required categories; additional databases can appear separately from standard files.
2. In Connections, add a subscription or supported links. Select nodes, filters, balancing strategy and refresh settings.
3. Prepare the configuration and start Xray if it is not running. In Monitor, confirm completion of the first full probe round.
4. If needed, enable the shared SOCKS5 listener and configure routing rules. Respect rule order and the final default rule.
5. Optionally enable the DNS service and configure resolvers and ad blocking.
6. Check Smart Health Monitor for adaptive Observatory management. With the modified Xray and adaptive mode enabled, management should become available after initial probing.

SOCKS5 ports are defined by profile settings and must be distinct. Configure applications to use the appropriate local SOCKS5 endpoint and the port shown in the panel.

### 5. Autostart and logs

Both services are enabled by the installer. To check them:

```bash
systemctl is-enabled hydraroute-core hydraroute-update
sudo journalctl -u hydraroute-core -n 100 --no-pager
sudo journalctl -u hydraroute-core -f
```

Restart Core separately when necessary:

```bash
sudo systemctl restart hydraroute-core
```

This can briefly interrupt traffic. Core restores Xray from a saved, valid configuration at startup. Extended diagnostics persist their deadline across restarts and return to normal logging after 24 hours; avoid restarting the 24-hour window unnecessarily.

### 6. Updates and backups

The panel update button checks newer stable **Core** releases, verifies checksum and architecture, backs up the previous executable and performs readiness checks with rollback on failure. Replacing assets under the same release version does not automatically trigger a reinstall.

For an existing standard installation with Xray running, use the separate **Xray-only** update:

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh && { if [ "$(id -u)" -eq 0 ]; then bash install.sh --xray-only; else sudo bash install.sh --xray-only; fi; }
```

The script validates the saved configuration using the candidate Xray, backs up the old executable, replaces it and checks Core readiness. Failed readiness restores the old binary. Profiles, routing, DNS, GeoData and installed service files are not overwritten. Avoid concurrent administrative changes. Automatic rollback is not guaranteed if power is lost during the manual swap; the backup remains. Nonstandard deployments require manual updates.

| Purpose | Path |
|---|---|
| Executables | `/usr/local/libexec/hydraroute/` |
| Xray config | `/var/lib/hydraroute/config/xray.json` |
| State and subscriptions | `/var/lib/hydraroute/state/` |
| GeoData | `/var/lib/hydraroute/state/geo-assets/` |
| Diagnostic journal | `/var/lib/hydraroute/state/diagnostics/` |
| Profile encryption key | `/var/lib/hydraroute/state/profiles/profiles.key` |

Before updates, keep a private backup of the whole `/var/lib/hydraroute` directory including its encryption key, and any customized systemd settings. Keep backups secure; do not upload them to public GitHub issues.

### 7. Offline release installation

If the target cannot reach GitHub, download `install.sh`, `SHA256SUMS`, `hrapi-linux-<arch>`, `xray-linux-<arch>`, `hydraroute-core.service`, `hydraroute-update.service` and `hydraroute-core.conf` from the release on another computer. Replace `<arch>` with `arm64` or `amd64`. Transfer the files to one directory on the target:

```bash
bash install.sh --verify-only --bundle .
sudo bash install.sh --bundle .
```

For Xray-only updates: `sudo bash install.sh --xray-only --bundle .`

### 8. Uninstall HydraRoute Core

```bash
curl -fsSL https://raw.githubusercontent.com/Xenofan-git/HydraRoute-Core/main/deploy/uninstall.sh -o uninstall.sh && { if [ "$(id -u)" -eq 0 ]; then bash uninstall.sh; else sudo bash uninstall.sh; fi; }
```

The command asks for confirmation, stops and disables the standard Core and update-agent services, and moves application files, configuration and databases to a private backup under `/var/backups/hydraroute/uninstall.*`. Other applications, Xray outside the Core directory, network settings and the system account are retained. For a read-only preview, run `sudo bash uninstall.sh --check` (or `bash uninstall.sh --check` as root). Nonstandard installations require manual review. The script has passed simulated systemd tests; full uninstall acceptance in real LXC is pending.

### Status and source

Release v1.0.0 includes Core and modified Xray binaries for both architectures, corresponding Xray source and its MPL-2.0 license. The Core/Xray pairing has been verified on the ARM64 T6 device; AMD64 and ARM64 Xray integration checks passed (ARM64 also under QEMU). Installer verification and isolated service startup passed; complete clean-host installer acceptance on Debian/Ubuntu for both architectures and physical fault testing remain in progress. The original v1.0.0 tag is historical; actual binary revisions are recorded in the release notes.

[Technical documentation](docs/TECHNICAL.md) · [Current development branch](https://github.com/Xenofan-git/HydraRoute-Core/tree/integration/t6-ui-geodata-20261129) · [Xray build manifest](https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.0/Xray-BUILD-MANIFEST.txt)
