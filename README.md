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

### 1. Установка с нуля — пошаговая инструкция

**Шаг 1. Подготовьте устройство.**

Нужен компьютер, одноплатный компьютер, VPS или виртуальная машина с установленной Debian/Ubuntu, работающим systemd, доступом в интернет и правами администратора. Поддерживаются 64-битные архитектуры AMD64 (x86-64) и ARM64 (AArch64). ARMv7, i386, Windows и Android не поддерживаются в качестве системы для установки Core.

Если используете Proxmox LXC, откройте консоль **самого контейнера**, а не хоста Proxmox. Контейнер должен быть запущен, иметь сетевой адрес и доступ в интернет. Полная совместимость установки в непривилегированных LXC ещё проверяется; текущая стабильная версия v1.0.0 не гарантирует установку в любом LXC. Не отключайте AppArmor и не переводите контейнер в privileged ради установки.

Откройте терминал на целевом Linux или подключитесь к нему по SSH. Все команды установки выполняются именно там. Не вводите символы приглашения терминала (например, `$` или `#`), копируйте только саму команду.

**Шаг 2. Установите HydraRoute Core одной командой.**

Скопируйте весь блок целиком в терминал Linux и нажмите Enter. Это одна команда, разбитая на строки для удобства чтения. Она работает как от root, так и от обычного пользователя с правами sudo. Отдельно устанавливать curl и другие утилиты не нужно: команда проверяет зависимости и автоматически устанавливает недостающие пакеты через APT.

```bash
bash -c '
set -eu
export PATH="$PATH:/usr/sbin:/sbin"
admin=()
if (( EUID != 0 )); then admin=(sudo); fi
if [[ $(cat /proc/1/comm) != systemd ]]; then
  echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2
  exit 1
fi
missing=()
for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do
  command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}")
done
[[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates)
if (( ${#missing[@]} )); then
  "${admin[@]}" apt-get update
  "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"
fi
f=$(mktemp)
trap "rm -f -- $(printf %q "$f")" EXIT
curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"
"${admin[@]}" bash "$f"
'
```

Если sudo запросит пароль, введите пароль пользователя Linux, а не пароль панели. Символы пароля обычно не отображаются. Для root sudo не нужен. Требуется доступ к репозиториям Debian/Ubuntu и GitHub. Если APT или загрузка завершится ошибкой, установка остановится; устраните причину и повторите команду.

Команда автоматически выбирает последний стабильный релиз GitHub (сейчас v1.0.0), а не тестовую ветку. Номер версии в команде менять не нужно. Установщик сам определит архитектуру, загрузит Core, модифицированный Xray и файлы служб, проверит контрольные суммы и включит автозапуск. Установка не перезаписывает существующие данные; для обновления предназначен раздел 6.

**Шаг 3. Ответьте на вопросы установщика.**

В текущей опубликованной v1.0.0 задаются три вопроса. Уже созданные учётные записи не изменяются. Варианты для неопубликованной v1.0.1 описаны отдельно ниже.

| Запрос в терминале | Что вводить |
|---|---|
| `Administrator login [hydraroute]:` | Нажмите Enter, чтобы оставить логин `hydraroute`, или введите свой. |
| `Administrator password (at least 12 bytes):` | Придумайте уникальный пароль, желательно от 12 латинских букв, цифр и спецсимволов. Введите его и нажмите Enter. |
| `Confirm password:` | Повторите тот же пароль и нажмите Enter. |

Пароль при вводе не отображается. Сохраните логин и пароль в безопасном месте: они понадобятся для входа. Установщик не печатает пароль. Пароль панели не обязан совпадать с паролем Linux. Если пароли не совпали, установщик завершится ошибкой — запустите команду установки повторно. При ошибке после записи файлов сначала изучите диагностику; не удаляйте данные вслепую.

После трёх запросов в v1.0.0 дополнительных подтверждений не требуется. Установка завершена успешно, если появилось:

```text
Installed. Local API: http://127.0.0.1:17890/
Add GeoData and subscription profiles in the panel before preparing routes.
```

Если появилась ошибка `ERROR:`, не считайте установку завершённой. Перейдите к диагностике в следующем разделе.

<details>
<summary>Дополнительно: предварительный просмотр и проверка установщика</summary>

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh
less install.sh
bash install.sh --verify-only
```

В `less` нажмите q для выхода. Режим `--verify-only` проверяет пакет без установки. Контрольные суммы проверяют целостность файлов релиза, но не являются независимой цифровой подписью.

</details>

### 2. Проверка установки

В терминале целевого Linux выполните:

```bash
systemctl is-active hydraroute-core hydraroute-update
systemctl is-enabled hydraroute-core hydraroute-update
curl -fsS http://127.0.0.1:17890/healthz
```

Ожидаются два ответа `active`, два ответа `enabled` и JSON со статусом `ok`. На чистой установке Xray ещё может не работать (`runtime.configured=false`, `runtime.running=false`): сначала нужно добавить подключения и подготовить конфигурацию.

Если установка завершилась ошибкой или панель не открывается, проверьте:

```bash
systemctl status hydraroute-core hydraroute-update --no-pager
ss -lntp 'sport = :17890'
sudo journalctl -u hydraroute-core -u hydraroute-update -b -n 80 --no-pager
```

От root уберите `sudo`. Если нужен номер версии, выполните `/usr/local/libexec/hydraroute/hrapi -version`. При обращении в GitHub Issues укажите версию Linux, архитектуру (`uname -m`), среду (`systemd-detect-virt`) и ошибку. Не публикуйте пароли, подписки или файлы резервных копий.

### 3. Первый вход в веб-панель

**На компьютере, где установлен Core и есть браузер:** откройте [http://127.0.0.1:17890/](http://127.0.0.1:17890/) и введите логин и пароль из шага 3.

**На удалённом сервере или в LXC:** v1.0.0 по умолчанию слушает только 127.0.0.1. Этот адрес на вашем компьютере не является адресом сервера. Для входа с другого компьютера нужен SSH-туннель. SSH-сервер должен быть доступен на целевом Linux, а у вас должны быть рабочие реквизиты SSH.

В терминале **своего компьютера**, а не сервера, выполните:

```bash
ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP
```

Например, если пользователь Linux — `pi`, а адрес целевого устройства — `192.168.1.50`:

```bash
ssh -N -L 17890:127.0.0.1:17890 pi@192.168.1.50
```

Замените пример своим адресом и пользователем. Если SSH спросит о ключе хоста, сначала проверьте отпечаток ключа. Введите пароль SSH, если требуется. Отсутствие нового приглашения после подключения нормально: туннель работает. Не закрывайте терминал. В браузере **своего компьютера** откройте [http://127.0.0.1:17890/](http://127.0.0.1:17890/) и войдите с учётными данными панели. Для отключения туннеля нажмите Ctrl+C.

Не открывайте порт 17890 напрямую в интернет. Панель не требует Tailscale или MagicDNS: для SSH-туннеля достаточно доступного адреса целевого сервера или контейнера.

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

### 8. Удаление HydraRoute Core — пошаговая инструкция

Удаление остановит панель и её прокси-подключения. Настройки, подписки и базы сохраняются в приватной резервной копии. Скрипт предназначен для стандартной установки; если обнаружены нестандартные службы или дополнительные настройки systemd, он остановится с ошибкой вместо удаления чужой конфигурации.

**Шаг 1.** Откройте терминал на устройстве, где установлен Core, или консоль соответствующего LXC.

**Шаг 2.** Скопируйте команду целиком и нажмите Enter:

```bash
curl -fsSL https://raw.githubusercontent.com/Xenofan-git/HydraRoute-Core/main/deploy/uninstall.sh -o uninstall.sh && { if [ "$(id -u)" -eq 0 ]; then bash uninstall.sh; else sudo bash uninstall.sh; fi; }
```

Если sudo запросит пароль Linux, введите его. Для root sudo не нужен. Если хотите сначала только посмотреть, что будет удалено, скачайте скрипт отдельно и запустите проверку:

```bash
curl -fsSL https://raw.githubusercontent.com/Xenofan-git/HydraRoute-Core/main/deploy/uninstall.sh -o uninstall.sh
sudo bash uninstall.sh --check
```

От root используйте `bash uninstall.sh --check`. Проверка не останавливает службы и не удаляет файлы.

**Шаг 3. Единственное подтверждение.** После запуска обычной команды удаления появится запрос:

```text
Stop and remove HydraRoute Core (retain backup)? Type yes:
```

Введите именно `yes` (маленькими английскими буквами) и нажмите Enter. Больше подтверждений удаления не требуется. Чтобы отменить операцию, введите `no` или нажмите Enter без текста.

**Шаг 4.** Дождитесь окончания. Признак успешного удаления:

```text
HydraRoute Core removed.
Private backup: /var/backups/hydraroute/uninstall.XXXXXXXX
Other applications, network settings and system account unchanged.
```

`XXXXXXXX` — пример: фактическое имя резервной копии будет другим. Скопируйте показанный путь и сохраните его. Резервная копия содержит конфиденциальные данные; не отправляйте её посторонним.

**Шаг 5.** При желании проверьте результат:

```bash
systemctl is-active hydraroute-core hydraroute-update
systemctl status hydraroute-core hydraroute-update --no-pager
```

Обе службы должны быть неактивны, их штатные файлы — отсутствовать. Скрипт не удаляет системную учётную запись hydraroute, установленные APT-зависимости, другие приложения, другие экземпляры Xray, системные журналы или сетевые настройки. Если нужна чистая переустановка, выполните команду установки из раздела 1 — старые данные останутся в резервной копии и не будут автоматически восстановлены.

Если появилось сообщение `HydraRoute Core standard installation not found.`, штатной установки не обнаружено. При сообщении `ERROR:` сохраните ошибку и не удаляйте каталоги вручную до выяснения причины.

### Приёмка неопубликованного кандидата v1.0.1

Команда из раздела 1 устанавливает опубликованный стабильный релиз, а не пакет кандидата. Для испытания кандидата `e6344ca` используйте проверенный комплект нужной архитектуры из [CI](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47515499815). В режиме `--bundle` недостающие зависимости нужно установить заранее; сетевой сценарий CI использует тестовое HTTPS-зеркало артефактов и проверяет установку `curl` до загрузки установщика. Для локального комплекта положите [`deploy/install.sh`](https://github.com/Xenofan-git/HydraRoute-Core/blob/e6344ca0141f0204c54f1614719ede3ae1de1216/deploy/install.sh) из этого же коммита рядом с распакованными файлами: в архиве CI самого скрипта нет. Выполните в каталоге комплекта:

```bash
sha256sum -c SHA256SUMS
bash install.sh --bundle "$PWD"       # root в LXC
sudo bash install.sh --bundle "$PWD"  # обычный Linux с sudo
```

Выберите только одну команду установки. Используйте `uninstall.sh` из того же проверенного исходного коммита: сначала `bash uninstall.sh --check` (с `sudo`, если не root), затем ту же команду без `--check` для запроса подтверждения.

- Запускайте в интерактивном терминале: в LXC откройте консоль гостя и войдите как root; на обычном Linux можно использовать `sudo`. На хосте Proxmox установщик запускать не нужно.
- Если на активных интерфейсах есть частные IPv4, установщик предложит выбрать один для панели: Enter подтверждает единственный адрес, при нескольких выберите адрес из списка. Введите `local` или используйте `--local-only`, если нужен только localhost; при отсутствии подходящего адреса этот режим включается автоматически.
- При запросе `Administrator login [hydraroutecore]:` нажмите Enter или введите свой логин. Введите уникальный пароль длиной 12–1024 байта и подтвердите его. Пароль не отображается и не выводится в итоговом блоке. Существующие учётные записи не меняются.
- Итоговый блок показывает версию и архитектуру, среду, URL панели, логин, режим доступа, статус обеих служб и автозапуска. Для LAN он также показывает путь к публичному сертификату и его SHA256-отпечаток. В HTTPS-режиме откройте указанный `https://<IP>:17890/` на другом устройстве в доверенной локальной сети и подтвердите сертификат по отпечатку до ввода пароля. Закрепите выбранный IP и следите за сроком сертификата (365 дней). Доступ к API без сессии должен возвращать 401. Локальный HTTP `/healthz` остаётся доступен службам.
- На `e6344ca` GitHub Actions проверил установку, HTTPS-страницу входа и отказ API (401) с независимого клиента, перезапуск контейнера, удаление и повторную установку в непривилегированных LXC Debian 12 и Ubuntu 24.04 на AMD64 и ARM64. Это результаты LXC CI, не результаты работы на Proxmox или на Debian 13. Своё облачное подключение не используйте для проверки базовой установки; готовность панели не подтверждает работу XDrive.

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

### 1. Fresh installation — step by step

**Step 1. Prepare the device.**

Use a computer, single-board computer, VPS or VM running Debian/Ubuntu with systemd, internet access and administrator privileges. Supported architectures are 64-bit AMD64 (x86-64) and ARM64 (AArch64). ARMv7, i386, Windows and Android are not Core installation targets.

For Proxmox LXC, open the **container's own console**, not the Proxmox host shell. The container must be running with a network address and internet access. Full unprivileged LXC installation acceptance remains pending; stable v1.0.0 is not guaranteed to install in every LXC. Do not disable AppArmor or switch to a privileged container to install Core.

Open a terminal on the target Linux system or connect over SSH. Run installation commands there. Copy only the commands, not shell prompt characters such as `$` or `#`.

**Step 2. Install HydraRoute Core with one command.**

Copy the entire block into your Linux terminal and press Enter. It is one command formatted across several lines for readability. It works as root or as a regular user with sudo privileges. There is no separate curl or dependency installation step: missing utilities are detected and installed automatically through APT.

```bash
bash -c '
set -eu
export PATH="$PATH:/usr/sbin:/sbin"
admin=()
if (( EUID != 0 )); then admin=(sudo); fi
if [[ $(cat /proc/1/comm) != systemd ]]; then
  echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2
  exit 1
fi
missing=()
for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do
  command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}")
done
[[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates)
if (( ${#missing[@]} )); then
  "${admin[@]}" apt-get update
  "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"
fi
f=$(mktemp)
trap "rm -f -- $(printf %q "$f")" EXIT
curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"
"${admin[@]}" bash "$f"
'
```

If sudo requests a password, enter your Linux user's password, not the dashboard password. Password characters are normally hidden. Root does not need sudo. Access to Debian/Ubuntu repositories and GitHub is required. If APT or the download fails, installation stops; fix the problem and rerun the command.

This automatically selects the latest stable GitHub release (currently v1.0.0), not a development branch. You do not need to change the version number. The installer detects architecture, downloads Core, modified Xray and service files, checks hashes and enables autostart. Existing installations are not overwritten; see section 6 for updates.

**Step 3. Answer the installer prompts.**

The published v1.0.0 asks three questions. Existing accounts are unchanged. Options in the unpublished v1.0.1 candidate are described separately below.

| Terminal prompt | What to enter |
|---|---|
| `Administrator login [hydraroute]:` | Press Enter for `hydraroute` or enter your own username. |
| `Administrator password (at least 12 bytes):` | Choose a unique password, preferably 12 or more ASCII letters, numbers and symbols. Type it and press Enter. |
| `Confirm password:` | Enter the same password again and press Enter. |

Password characters are hidden. Keep the username and password somewhere secure: you need them to sign in, and the installer does not print the password. The dashboard password can differ from your Linux password. If passwords do not match, rerun the installer. If installation fails after writing files, inspect diagnostics rather than deleting data blindly.

After these three prompts, v1.0.0 requires no additional confirmation. Successful installation prints:

```text
Installed. Local API: http://127.0.0.1:17890/
Add GeoData and subscription profiles in the panel before preparing routes.
```

If you see `ERROR:`, installation is not complete. Follow the diagnostics in the next section.

<details>
<summary>Optional: inspect and verify the installer first</summary>

```bash
curl -fsSL https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o install.sh
less install.sh
bash install.sh --verify-only
```

Press q to exit less. Verification does not install the package. Checksums check release integrity, not an independent digital signature.

</details>

### 2. Verify installation

On the target Linux system, run:

```bash
systemctl is-active hydraroute-core hydraroute-update
systemctl is-enabled hydraroute-core hydraroute-update
curl -fsS http://127.0.0.1:17890/healthz
```

Expect two `active` responses, two `enabled` responses and JSON status `ok`. Xray may not be running on a fresh install (`runtime.configured=false`, `runtime.running=false`) until connections and configuration are prepared.

If installation fails or the dashboard does not open:

```bash
systemctl status hydraroute-core hydraroute-update --no-pager
ss -lntp 'sport = :17890'
sudo journalctl -u hydraroute-core -u hydraroute-update -b -n 80 --no-pager
```

Omit sudo when logged in as root. To check Core version, run `/usr/local/libexec/hydraroute/hrapi -version`. When reporting an issue, include Linux version, architecture (`uname -m`), virtualization environment (`systemd-detect-virt`) and error messages. Never publish credentials, subscriptions or backup files.

### 3. First dashboard sign-in

**On the device where Core is installed, if it has a browser:** open [http://127.0.0.1:17890/](http://127.0.0.1:17890/) and enter the dashboard username and password chosen in step 3.

**For a remote server or LXC:** v1.0.0 listens on 127.0.0.1 by default. Your computer's loopback address is not the remote server's address. Use SSH port forwarding from a different computer. The target must have a reachable SSH server and working SSH credentials.

In a terminal on **your own computer**, not the server, run:

```bash
ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP
```

For example, if the Linux user is `pi` and the target address is `192.168.1.50`:

```bash
ssh -N -L 17890:127.0.0.1:17890 pi@192.168.1.50
```

Replace the example with your own user and address. Verify the SSH host key fingerprint if prompted, then enter your SSH password if requested. No new shell prompt is expected while the tunnel is running. Keep the terminal open, visit [http://127.0.0.1:17890/](http://127.0.0.1:17890/) in your computer's browser and sign in using the dashboard credentials. Press Ctrl+C to close the tunnel.

Do not expose port 17890 directly to the internet. The dashboard does not require Tailscale or MagicDNS: the SSH tunnel only needs a reachable address for the target server or container.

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

### 8. Uninstall HydraRoute Core — step by step

Uninstalling stops the dashboard and its proxy connections. Settings, subscriptions and databases are retained in a private backup. The script targets standard installations; it refuses nonstandard units or unknown systemd drop-ins rather than removing unrelated configuration.

**Step 1.** Open a terminal on the device running Core or its LXC console.

**Step 2.** Copy the entire command and press Enter:

```bash
curl -fsSL https://raw.githubusercontent.com/Xenofan-git/HydraRoute-Core/main/deploy/uninstall.sh -o uninstall.sh && { if [ "$(id -u)" -eq 0 ]; then bash uninstall.sh; else sudo bash uninstall.sh; fi; }
```

Enter your Linux password if sudo requests it. Root does not need sudo. To preview the removal without changing anything, download the script separately and run:

```bash
curl -fsSL https://raw.githubusercontent.com/Xenofan-git/HydraRoute-Core/main/deploy/uninstall.sh -o uninstall.sh
sudo bash uninstall.sh --check
```

Use `bash uninstall.sh --check` as root. This check does not stop services or remove files.

**Step 3. The only confirmation.** The normal uninstall command asks:

```text
Stop and remove HydraRoute Core (retain backup)? Type yes:
```

Type exactly `yes` in lowercase and press Enter. No further removal confirmations are required. To cancel, type `no` or press Enter without entering text.

**Step 4.** Wait for completion. Successful removal prints:

```text
HydraRoute Core removed.
Private backup: /var/backups/hydraroute/uninstall.XXXXXXXX
Other applications, network settings and system account unchanged.
```

The actual backup suffix will differ. Keep the displayed path somewhere safe. The backup contains confidential data; do not share it publicly.

**Step 5.** Optionally verify:

```bash
systemctl is-active hydraroute-core hydraroute-update
systemctl status hydraroute-core hydraroute-update --no-pager
```

Both services should be inactive and their standard unit definitions absent. The uninstaller retains the hydraroute system account, APT dependencies, other applications, unrelated Xray instances, system logs and network settings. For a fresh reinstall, run the installation command in section 1. The old data remains in the backup and is not restored automatically.

If you see `HydraRoute Core standard installation not found.`, there is no standard installation to remove. If you see `ERROR:`, retain the error and do not manually delete directories until the cause is understood.

### Acceptance of the unpublished v1.0.1 candidate

The command in section 1 installs the published stable release, not the candidate. To test `e6344ca`, use the verified bundle for your architecture from [CI](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47515499815). In `--bundle` mode, install any dependencies beforehand. The CI online scenario uses a test HTTPS mirror for candidate artifacts and verifies that `curl` is installed before downloading the installer. For a local bundle, place [`deploy/install.sh`](https://github.com/Xenofan-git/HydraRoute-Core/blob/e6344ca0141f0204c54f1614719ede3ae1de1216/deploy/install.sh) from the same commit next to the unpacked files; the CI archive does not contain the script. From that directory, run:

```bash
sha256sum -c SHA256SUMS
bash install.sh --bundle "$PWD"       # root in LXC
sudo bash install.sh --bundle "$PWD"  # regular Linux with sudo
```

Choose only one install command. Use `uninstall.sh` from the same verified source commit: run `bash uninstall.sh --check` first (with `sudo` if not root), then omit `--check` for the interactive confirmation.

- Use an interactive terminal. In LXC, open the guest console and sign in as root; on a regular Linux installation you can use `sudo`. Do not run the installer on the Proxmox host.
- If active interfaces have private IPv4 addresses, the installer offers them for the dashboard. Press Enter to accept the only address or choose one from the list when there are several. Enter `local` or use `--local-only` to bind only to localhost; if no address qualifies, localhost is selected automatically.
- At `Administrator login [hydraroutecore]:`, press Enter or enter your own username. Choose a unique password of 12–1024 bytes and confirm it. The password is hidden during entry and never printed in the summary. Existing accounts are unchanged.
- The completion block shows the version and architecture, environment, dashboard URL, username, access mode, service status and autostart. For LAN access it also prints the public certificate path and its SHA256 fingerprint. Open the printed `https://<IP>:17890/` from another device on a trusted LAN and verify the certificate fingerprint before entering your password. Reserve the selected IP and monitor certificate expiry (365 days). Unauthenticated API requests should return 401. Local HTTP `/healthz` remains available to the services.
- GitHub Actions verified installation, the HTTPS login page and API rejection (401) from an independent network client, a container reboot, uninstall and reinstall for `e6344ca` on unprivileged Debian 12 and Ubuntu 24.04 LXC on AMD64 and ARM64. This is LXC CI coverage, not a result on Proxmox or Debian 13. Do not use a production cloud profile for a basic installation test; dashboard readiness does not establish that XDrive works.

### Status and source

Release v1.0.0 includes Core and modified Xray binaries for both architectures, corresponding Xray source and its MPL-2.0 license. The Core/Xray pairing has been verified on the ARM64 T6 device; AMD64 and ARM64 Xray integration checks passed (ARM64 also under QEMU). Installer verification and isolated service startup passed; complete clean-host installer acceptance on Debian/Ubuntu for both architectures and physical fault testing remain in progress. The original v1.0.0 tag is historical; actual binary revisions are recorded in the release notes.

[Technical documentation](docs/TECHNICAL.md) · [Current development branch](https://github.com/Xenofan-git/HydraRoute-Core/tree/integration/t6-ui-geodata-20261129) · [Xray build manifest](https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.0/Xray-BUILD-MANIFEST.txt)
