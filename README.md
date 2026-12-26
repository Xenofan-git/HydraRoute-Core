# HydraRoute Core

**Debian / Ubuntu · Linux ARM64 & AMD64 · Modified Xray 26.11.9**

[Русский](#русский) · [English](#english) · [Wiki](https://github.com/Xenofan-git/HydraRoute-Core/wiki) · [Releases](https://github.com/Xenofan-git/HydraRoute-Core/releases) · [Issues](https://github.com/Xenofan-git/HydraRoute-Core/issues)

---

## Русский

**[Подробная инструкция по использованию панели (Wiki)](https://github.com/Xenofan-git/HydraRoute-Core/wiki/User-Guide-RU)** — добавление подключений, выбор серверов, балансировка, настройка правил, GeoIP/GeoSite, DNS и диагностика.

### Что нового в 1.0.4

- Выбор прямой загрузки GeoIP/GeoSite или загрузки через конкретное SOCKS5-подключение (без скрытого переключения на прямой канал), тайм-аут до 10 минут на файл.
- Защищённая установка Geo-Aggregator как основной базы, проверка совместимости и откат; удаление баз доступно только если их категории не используются в правилах.
- Опциональный **Hydra → Настройки TProxy** для нативного Linux: прозрачный IPv4 TCP/UDP через общие правила SOCKS5, по умолчанию выключен. Совместная работа двух перехватчиков M-UI и Hydra запрещена. Поддержка не устанавливается в Docker и LXC.
- [Подробная настройка GeoData и TProxy](https://github.com/Xenofan-git/HydraRoute-Core/wiki/GeoData-and-TProxy-RU), [изменения релиза](https://github.com/Xenofan-git/HydraRoute-Core/releases/tag/v1.0.4).

### Быстрый старт — выберите способ установки

**Выберите только один вариант. Не нужно выполнять все три команды.** Поддерживаются AMD64 (x86-64) и ARM64 (AArch64); архитектура определяется автоматически.

| Вариант | Для кого | Где выполнить команду |
|---|---|---|
| A. Linux / LXC | Debian/Ubuntu, VPS, NanoPi/NanoPC, виртуальная машина или LXC в Proxmox | В терминале целевой ОС или самого LXC |
| B. Docker Bridge | Docker с изолированной сетью контейнера (обычный вариант Docker) | На Linux-хосте с Docker |
| C. Docker Host | Docker с доступом локальных приложений хоста к SOCKS5 и DNS через localhost | На Linux-хосте с Docker |

#### A. Linux и LXC (Proxmox) — одна команда

Рекомендуемый вариант, если вы не используете Docker. Нужны Debian/Ubuntu с работающим systemd, интернет и права root либо sudo. В Proxmox откройте консоль **самого Debian/Ubuntu LXC**, а не хоста Proxmox.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; if [[ $(cat /proc/1/comm) != systemd ]]; then echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2; exit 1; fi; missing=(); for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}"); done; [[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates); if (( ${#missing[@]} )); then "${admin[@]}" apt-get update; "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"; "${admin[@]}" bash "$f"'
```

Недостающие зависимости устанавливаются автоматически. Команда загружает `install.sh` из последнего стабильного релиза. Core и модифицированный Xray запускаются как системная служба; Docker не нужен.

После установки выберите адрес панели (если предложен), задайте логин и пароль. Адрес панели выводится в терминале: HTTPS на выбранном частном IP с портом 17890, либо локальный HTTP при выборе localhost.

[Подробная инструкция Linux и LXC](#native-install-ru).

#### B. Docker Bridge — одна команда

Вариант по умолчанию для Docker. Контейнер имеет отдельную сеть. На чистых **Debian 13, Ubuntu 24.04/26.04 (AMD64/ARM64)** команда сама проверяет и устанавливает отсутствующие Docker Engine, Compose и утилиты из настроенных APT-репозиториев. Нужны интернет, systemd и права root либо sudo. Если Docker уже работает, он сохраняется.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f"'
```

После ввода логина и пароля установщик запустит контейнер. Панель по умолчанию доступна на хосте по адресу https://127.0.0.1:17890/. SOCKS5 и DNS доступны внутри сетевого пространства контейнера, а не напрямую из LAN.

#### C. Docker Host — одна команда

Выберите этот режим, если локальным приложениям Linux-хоста нужен доступ к SOCKS5 и DNS Core на localhost. Требования те же, что для Bridge. Не запускайте одновременно конфликтующую нативную установку или второй экземпляр Docker.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f" --host-network'
```

Панель по умолчанию: https://127.0.0.1:17891/. Контейнер использует сеть хоста. Перед запуском проверьте свободные порты.

**Важно для обоих вариантов Docker:** если нужен вход из доверенной локальной сети, задайте параметры частного IP до установки по [подробной инструкции Docker](#docker-install-ru). Не открывайте панель или SOCKS5 в публичный интернет. Установщик использует готовые образы релиза v1.0.4; компиляция не требуется. Настройки хранятся в постоянном томе. Обновление выполняется заменой образа, а не системным агентом обновления Linux.

#### Перед установкой Docker: важные особенности

| Среда | Что необходимо подготовить |
|---|---|
| Debian 13, Ubuntu 24.04 и 26.04, AMD64/ARM64 | На чистом хосте с systemd команда сама установит отсутствующие Docker Engine, Compose и утилиты из настроенных APT-репозиториев. Нужны интернет и root/sudo. |
| Debian 12 и другие Linux | Заранее установите совместимые Docker Engine и Compose v2 с поддержкой `up --wait` и `--wait-timeout`, а также необходимые утилиты. |
| Уже работающий Docker | Используется существующий доступный Engine; автоматическая замена или перезапуск демона не выполняется. |

- Если Docker установлен, но недоступен текущему пользователю, сначала проверьте права, контекст Docker и состояние службы. Не удаляйте существующие контейнеры ради установки.
- При отсутствии Compose загрузчик устанавливает подходящий пакет только для распознанной пакетной установки Docker. Для нестандартного или удалённого Docker недостающий плагин нужно подготовить вручную.
- На чистом хосте APT может обновить только пакеты, необходимые для установки выбранных зависимостей (например, libcurl вместе с curl); план выводится в терминале. Полное обновление системы не запускается. Удаление и понижение версий пакетов запрещены; при существующем Docker запрещено также обновление уже установленных пакетов. Остатки другой установки Docker/containerd или неподдерживаемая среда останавливают установку. Не обходите эти проверки принудительным удалением данных.
- При первой автоматической установке Docker через sudo проект создаётся от root. Для дальнейшего управления используйте `sudo -i`; обычный каталог в этом случае — `/root/.local/share/hydraroute-core/docker` (если не задан HRCORE_DOCKER_DIR). Пользователь автоматически не добавляется в группу docker.
- При установке нового Docker его демон может создавать собственные сетевые правила. Не путайте изоляцию HydraRoute Core с изменениями, которые выполняет сам Docker.
- HTTPS-панель по умолчанию доступна только на хосте: Bridge — порт 17890, Host — порт 17891. Адрес 127.0.0.1 на другом компьютере не ведёт на сервер. Для входа из LAN задайте частный IP до установки либо используйте SSH-туннель. Не открывайте панель или SOCKS5 в публичный интернет.
- При повторном запуске загрузчик не перезаписывает существующий каталог. При прерывании после распаковки используйте напечатанную команду продолжения. Обновляйте Docker заменой проверенного образа, а не системным агентом Core; сохраняйте именованный том. Команда `docker compose down -v` удаляет данные тома.

[Подготовка Docker, настройка LAN, управление, обновление и удаление](#docker-install-ru).

---

### О проекте

**HydraRoute Core** — самостоятельная система управления прокси-подключениями, балансировкой и раздельной маршрутизацией для Debian и Ubuntu. Она рассчитана на одноплатные компьютеры (NanoPi, NanoPC и другие ARM64-устройства), обычные компьютеры и серверы AMD64. Не требует KeeneticOS или Entware.

**Подробная инструкция по настройке и использованию HydraRoute Core находится в [Wiki — Руководство пользователя](https://github.com/Xenofan-git/HydraRoute-Core/wiki/User-Guide-RU).**

Проект развивает идеи оригинального **[HydraRoute Neo для Keenetic / Entware](https://github.com/Ground-Zerro/HydraRoute/tree/main/Neo)** (автор Ground-Zerro). [Оригинальный репозиторий HydraRoute](https://github.com/Ground-Zerro/HydraRoute). Core — самостоятельная реализация для Linux с иной архитектурой, а не пакет Entware и не официальная сборка автора HRNeo.

**Возможности:**
- Веб-панель, независимые подписки, фильтры и автоматическое обновление серверов.
- Hysteria2: обычные подключения и оба официальных режима обфускации Salamander и Gecko; импорт из подписок и балансировка совместно с другими протоколами.
- Отдельные SOCKS5 для подключений и общий SOCKS5 с правилами по доменам, IP и геокатегориям, выбором балансировщика, Direct или Block.
- Собственный модифицированный Xray 26.11.9 (`4e91203`): адаптивный Observatory, ручные опросы, контрольные проверки при потере WAN и полный опрос после восстановления.
- Smart Health Monitor, Watchdog, журнал событий и расширенная диагностика на 24 часа.
- Управление GeoIP/GeoSite, диагностика пересечения правил, DNS Do53/DoT/DoH, статистика и блокировка рекламы.
- Автозапуск через systemd, отдельный агент обновления панели и зашифрованное хранение подписок.

**Важно: Xray модифицирован специально для HydraRoute Core.** В комплекте используется собственная сборка Xray 26.11.9, ревизия `4e91203`, с адаптивным Observatory, ускоренным восстановлением после обрыва WAN и дополнительными механизмами мониторинга. Не заменяйте её стандартным Xray-core и не обновляйте через сторонние установщики: совместимость не гарантируется. Используйте только сборки из официальных релизов этого проекта. Исходный код модифицированного ядра, лицензия MPL-2.0 и манифест сборки включены в релиз.

При стандартной установке Core не меняет системные маршруты, сетевые интерфейсы, firewall или системный DNS. Опциональный нативный TProxy для Linux изменяет только собственные объекты перехвата после явного включения; по умолчанию выключен. Подключение роутера или приложений к его SOCKS5 настраивается отдельно. Опциональный SmartDNS — отдельная зависимость, не входит в базовый установщик.

<a name="native-install-ru"></a>

### 1. Установка Linux и LXC (Proxmox) — пошаговая инструкция

Для обычного Debian/Ubuntu, VPS, виртуальной машины или LXC используйте эту инструкцию. Если вы хотите установить HydraRoute Core именно в Docker, перейдите к [разделу Docker](#docker--установка-готового-образа) ниже.

**Шаг 1. Подготовьте устройство.**

Нужен компьютер, одноплатный компьютер, VPS или виртуальная машина с установленной Debian/Ubuntu, работающим systemd, доступом в интернет и правами администратора. Поддерживаются 64-битные архитектуры AMD64 (x86-64) и ARM64 (AArch64). ARMv7, i386, Windows и Android не поддерживаются в качестве системы для установки Core.

Если используете Proxmox LXC, откройте консоль **самого контейнера**, а не хоста Proxmox. Контейнер должен быть запущен, иметь сетевой адрес и доступ в интернет. В v1.0.4 проверяются непривилегированные контейнеры Debian и Ubuntu на обеих архитектурах. Полный цикл v1.0.2 проверен на Proxmox VE 9.3.1 (AMD64/ARM64, Debian 13/Ubuntu 24.04, QEMU TCG). При иной политике LXC совместимость проверяйте отдельно. В LXC используйте root; на обычном Linux — root или пользователя с sudo. Не отключайте AppArmor и не переводите контейнер в privileged ради установки.

Откройте терминал на целевом Linux или подключитесь к нему по SSH. Все команды установки выполняются именно там. Не вводите символы приглашения терминала (например, `$` или `#`), копируйте только саму команду.

**Шаг 2. Установите HydraRoute Core одной командой.**

Скопируйте команду целиком кнопкой копирования и вставьте в терминал Linux, затем нажмите Enter. Это одна строка без переносов; визуальный перенос длинной строки в консоли допустим. Она работает как от root, так и от обычного пользователя с правами sudo. Отдельно устанавливать curl и другие утилиты не нужно: команда проверяет зависимости и автоматически устанавливает недостающие пакеты через APT.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; if [[ $(cat /proc/1/comm) != systemd ]]; then echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2; exit 1; fi; missing=(); for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}"); done; [[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates); if (( ${#missing[@]} )); then "${admin[@]}" apt-get update; "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"; "${admin[@]}" bash "$f"'
```

Если sudo запросит пароль, введите пароль пользователя Linux, а не пароль панели. Символы пароля обычно не отображаются. Для root sudo не нужен. Требуется доступ к репозиториям Debian/Ubuntu и GitHub. Если APT или загрузка завершится ошибкой, установка остановится; устраните причину и повторите команду.

Команда автоматически выбирает последний стабильный релиз GitHub, а не тестовую ветку. Номер версии в команде менять не нужно. Установщик сам определит архитектуру, загрузит Core, модифицированный Xray и файлы служб, проверит контрольные суммы и включит автозапуск. При обнаружении существующей штатной установки появится меню:

```text
1. Update Core (keep settings; online)
2. Clean reinstall (retain private backup; create new settings)
0. Cancel
Choose action [0]:
```

- **1** — обновление только Core через штатный агент. Настройки, логин и сетевой режим сохраняются; если уже установлена последняя стабильная версия, ничего не меняется. Нужен работающий агент обновлений и доступ к GitHub.
- **2** — чистая переустановка. Сначала загружается и проверяется комплект, выполняется предварительная проверка удаления, затем выбираются IP и новые реквизиты. Только после ввода `yes` в запросе `Confirm clean reinstall? Type yes:` удаляется прежняя штатная установка с приватной резервной копией. Старые настройки автоматически не возвращаются. При ошибке после удаления сохраните путь к резервной копии и диагностику; автоматический откат всей установки не предусмотрен.
- **0** или Enter — отмена. Нештатные установки и конфликтующие службы требуют ручной проверки.

**Шаг 3. Ответьте на вопросы установщика.**

При чистой установке v1.0.4 сначала выбирается адрес панели, если найден подходящий частный IPv4, затем задаются реквизиты администратора.

| Запрос в терминале | Что вводить |
|---|---|
| `LAN panel IP [...]` | Enter — выбрать единственный предложенный адрес; при нескольких выберите нужный из списка. Введите `local` для доступа только с localhost. |
| `Administrator login [hydraroutecore]:` | Enter — оставить логин `hydraroutecore`, или введите собственный. |
| `Administrator password (at least 12 bytes):` | Задайте уникальный пароль длиной 12–1024 байта. |
| `Confirm password:` | Повторите пароль и нажмите Enter. |

Пароль при вводе скрыт. Сохраните логин и пароль в безопасном месте. Они не обязаны совпадать с реквизитами Linux. Если подходящего частного IP нет, выбирается localhost. Существующие учётные записи не меняются.

При успешном завершении появится единый информационный блок **HydraRoute Core успешно установлен**: версия, архитектура, среда, адрес панели, логин, режим доступа, состояние служб и автозапуска. Для LAN также выводится SHA256-отпечаток сертификата. Сам пароль не выводится.

**Шаг 4. Автоматическая настройка HTTPS.**

После выбора адреса и ввода реквизитов ничего дополнительно устанавливать или подтверждать не нужно. Если выбран частный IPv4, установщик автоматически:

1. Создаёт индивидуальный самоподписанный TLS-сертификат (RSA 2048, SHA256) на 365 дней с выбранным IP в SAN.
2. Сохраняет сертификат в `/var/lib/hydraroute/panel-tls/panel.crt`, а закрытый ключ — в `/var/lib/hydraroute/panel-tls/panel.key` с ограниченными правами доступа. Закрытый ключ нельзя передавать другим устройствам.
3. Настраивает встроенный HTTPS панели на выбранном IP и порту 17890, оставляя внутренний HTTP только на 127.0.0.1.
4. Запускает обе службы, проверяет HTTPS с созданным сертификатом, доступность страницы входа и отказ API без авторизации (401). Выводит адрес панели, логин и SHA256-отпечаток сертификата.

Nginx, Certbot, Let's Encrypt, доменное имя, Tailscale и внешние службы авторизации не требуются. OpenSSL устанавливается автоматически при необходимости. При выборе `local` или отсутствии подходящего частного IPv4 сертификат не создаётся: панель доступна по HTTP только на localhost. Для удалённого входа в этом режиме используйте SSH-туннель (раздел 3).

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

Ожидаются два ответа `active`, два ответа `enabled` и JSON со статусом `ok`. На чистой установке Xray ещё не запущен (`runtime.configured=false`, `runtime.running=false`): это нормальное состояние, а не ошибка установки. Веб-панель уже доступна. При добавлении первого действующего подключения панель автоматически подготавливает конфигурацию и запускает Xray после её успешной проверки. Если используются правила GeoIP/GeoSite, предварительно загрузите необходимые базы.

Если установка завершилась ошибкой или панель не открывается, проверьте:

```bash
systemctl status hydraroute-core hydraroute-update --no-pager
ss -lntp 'sport = :17890'
sudo journalctl -u hydraroute-core -u hydraroute-update -b -n 80 --no-pager
```

От root уберите `sudo`. Если нужен номер версии, выполните `/usr/local/libexec/hydraroute/hrapi -version`. При обращении в GitHub Issues укажите версию Linux, архитектуру (`uname -m`), среду (`systemd-detect-virt`) и ошибку. Не публикуйте пароли, подписки или файлы резервных копий.

### 3. Первый вход в веб-панель

**В режиме LAN HTTPS — первый вход с другого устройства:**

1. Подключитесь к доверенной локальной сети, из которой доступен IP сервера или контейнера.
2. Откройте точную ссылку из итогового блока установщика, например `https://192.168.1.50:17890/`. В браузере может появиться предупреждение: сертификат самоподписанный, а не выданный общедоверенным центром сертификации.
3. До ввода пароля откройте сведения о сертификате в браузере и сравните SHA256-отпечаток с отпечатком в консоли установщика. Если браузер не позволяет проверить сертификат, не обходите предупреждение: используйте доверенное подключение SSH для получения публичного сертификата или входа в локальном режиме. Не принимайте сертификат с несовпадающим отпечатком.
4. После проверки примите исключение только для этой панели (если браузер поддерживает такую возможность) или импортируйте проверенный публичный сертификат в доверенные сертификаты клиента. Введите логин и пароль, заданные при установке.

Если нужно повторно посмотреть отпечаток и срок действия, выполните **на сервере или в консоли контейнера**:

```bash
sudo openssl x509 -in /var/lib/hydraroute/panel-tls/panel.crt -noout -fingerprint -sha256 -dates
```

От root уберите `sudo`. Сертификат действителен 365 дней. Автоматического продления в v1.0.4 нет. До истечения срока или при изменении выбранного IP необходимо вручную заменить сертификат и при необходимости изменить адрес HTTPS-слушателя согласно [документации авторизации](docs/PANEL-AUTH.md). Закрепите IP в DHCP, чтобы адрес панели оставался прежним. Не открывайте порт 17890 в интернет.

**В режиме localhost или для ранее установленной v1.0.0:** на самом устройстве откройте [http://127.0.0.1:17890/](http://127.0.0.1:17890/). Для удалённого входа используйте SSH-туннель к целевому Linux или контейнеру с доступным SSH-сервером. Адрес 127.0.0.1 на вашем компьютере сам по себе не является адресом удалённого сервера.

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

1. В разделе «Hydra» / GeoData загрузите необходимые базы GeoIP и GeoSite. Готовые источники доступны в панели. Внизу блока GeoIP / GeoSite переключатель «Использовать подключение для загрузки Geo-файлов» позволяет выбрать включённый SOCKS5-профиль Xray; при выключенном переключателе используется прямая загрузка. Сохраните настройку; при недоступности выбранного профиля загрузка останавливается без перехода на прямой канал. Проверка публичного адреса по DNS и SHA-256 сохраняется; загрузка локального файла независима от канала. Для Geo-Aggregator кнопка «Загрузить как основные» после подтверждения загружает пару из того же источника, проверяет Xray с действующими правилами и активирует стандартные файлы с резервной копией. Проверяйте наличие нужных категорий; дополнительные базы могут отображаться отдельно от стандартных файлов. Кнопка «Удалить» напротив источника удаляет только неиспользуемые дополнительные файлы и запись списка; активные стандартные файлы защищены, а кнопка неактивна, пока хотя бы одна категория удаляемых файлов используется в правилах (включая отключённые).
2. В «Подключения» добавьте подписку или поддерживаемые ссылки. Выберите серверы, фильтры, стратегию балансировки и параметры обновления.
3. После добавления первого действующего подключения Xray запустится автоматически, когда конфигурация будет успешно подготовлена и проверена. Отдельно запускать его вручную не требуется. Если запуск не состоялся, проверьте параметры подключения, необходимые GeoData и журнал событий; при ручной остановке используйте кнопку запуска. В «Монитор» убедитесь, что первый полный опрос завершился.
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

Кнопка обновления в панели проверяет новые стабильные версии **Core**, проверяет хеш и архитектуру, сохраняет прежний бинарник и выполняет проверку работоспособности с откатом при неудаче. Установленная версия не обновляется повторно только из-за замены файлов в релизе с тем же номером. Обновление Core с v1.0.0 не меняет существующие реквизиты администратора и не включает LAN HTTPS автоматически.

**Важно:** в v1.0.4 штатное обновление через панель и пункт 1 установщика меняет только Core, а модифицированный Xray сохраняется. В этой версии штатное обновление обоих компонентов как единого комплекта ещё не реализовано. Для пользователей отдельное обновление Xray не рекомендуется. Чистая установка или переустановка устанавливает совместимые Core и модифицированный Xray из одного релиза; при переустановке прежние настройки остаются в приватной резервной копии и автоматически не восстанавливаются.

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

Скачайте на другом компьютере из релиза `install.sh`, `SHA256SUMS`, `hrapi-linux-<arch>`, `xray-linux-<arch>`, `hydraroute-core.service`, `hydraroute-update.service`, `hydraroute-core.conf`, где `<arch>` — `arm64` или `amd64`. Перенесите файлы в один каталог на целевом устройстве. В режиме `--bundle` зависимости должны быть установлены заранее. Для чистой переустановки существующей установки добавьте в комплект `uninstall.sh` из того же релиза. В LXC запускайте от root: проверка не требует sudo, установка — `bash install.sh --bundle .`. На обычном Linux с sudo:

```bash
bash install.sh --verify-only --bundle .
sudo bash install.sh --bundle .
```

### 8. Удаление HydraRoute Core — пошаговая инструкция

Удаление остановит панель и её прокси-подключения. Настройки, подписки и базы сохраняются в приватной резервной копии. Скрипт предназначен для штатной установки v1.0.0–v1.0.4. При неизвестных службах, переопределениях systemd, символических ссылках или вложенных точках монтирования он остановится вместо удаления чужой конфигурации. Штатный совместимый LXC drop-in не удаляется.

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

<a name="docker-install-ru"></a>

### Docker — установка готового образа

**1. Подготовьте Linux-хост.** На чистых Debian 13 и Ubuntu 24.04/26.04 с systemd (AMD64/ARM64) однострочная команда ниже автоматически установит отсутствующие Docker Engine, Compose и утилиты через APT. Для установки пакетов нужны root/sudo и настроенные репозитории ОС. На других Linux, включая Debian 12, установите Docker и Compose с поддержкой `up --wait` по [официальной инструкции](https://docs.docker.com/engine/install/) заранее. Уже работающий Docker не заменяется; недоступный демон, конфликтующие пакеты или необходимость удаления/понижения пакетов останавливают установку с диагностикой. На чистом хосте допустимы только обновления, необходимые для установки запрошенных зависимостей; при существующем Docker обновления установленных пакетов запрещены. Первый запуск нового системного Docker может настроить собственные сетевые правила.

Если Docker уже установлен, необязательно, но можно проверить его доступность:

```bash
docker info
docker compose version
```

**2. Выберите один сетевой режим.** Компиляция и Go не нужны. Загрузчик автоматически определяет архитектуру Docker Engine, проверяет SHA-256 архивов и запускает установку.

**Bridge (по умолчанию)** — отдельная сеть контейнера, панель доступна локально по https://127.0.0.1:17890/.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f"'
```

**Host (альтернатива)** — контейнер использует сеть Linux-хоста, локальные приложения могут использовать SOCKS5 и DNS Core на 127.0.0.1. Панель по умолчанию https://127.0.0.1:17891/. Убедитесь, что порты свободны; не запускайте конфликтующую нативную установку.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f" --host-network'
```

Для доступа к HTTPS-панели из доверенной LAN **до установки** экспортируйте переменные с фактическим частным IPv4 хоста (адрес ниже — пример):
- Bridge: `export HR_PANEL_BIND_IP=192.168.1.10 HR_PANEL_HOST=192.168.1.10 HR_PANEL_PORT=17890`.
- Host: `export HR_PANEL_LISTEN_IP=192.168.1.10 HR_PANEL_HOST=192.168.1.10 HR_PANEL_PORT=17891`.

После установки сохраните сетевые параметры в `.env` установленного комплекта, сохранив `HRCORE_IMAGE`. Не открывайте панель или SOCKS5 в интернет. В Bridge SOCKS5 и DNS остаются на loopback контейнера; обычный проброс порта не делает их доступными по LAN. Для доверенных клиентских контейнеров предусмотрен `network_mode: "service:core"`; для удалённых клиентов нужен отдельный защищённый транспорт.

**3. Создайте администратора.** Введите логин (Enter — `hydraroutecore`), новый пароль длиной 12–1024 байта и подтверждение. Пароля по умолчанию нет. Установщик выводит HTTPS-адрес, отпечаток сертификата и состояние контейнера. Сверьте отпечаток перед входом. Для удалённого доступа к локальной Bridge-панели используйте SSH-туннель, например `ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP`, затем откройте https://127.0.0.1:17890/. Для Host используйте порт 17891 с обеих сторон.

**4. Управление.** При первой автоматической установке Docker через sudo проект принадлежит root; для управления откройте root-консоль (`sudo -i`). Скрипт не добавляет пользователей в группу docker. При уже доступном Docker используется текущая учётная запись. Каталог по умолчанию `$HOME/.local/share/hydraroute-core/docker` (либо указанный через HRCORE_DOCKER_DIR). Команды ниже для Bridge; для Host добавляйте `-f compose.host.yaml` после `docker compose` во всех командах.

```bash
cd "$HOME/.local/share/hydraroute-core/docker"
docker compose ps
docker compose logs -f core
```

Выход из просмотра логов — Ctrl+C. Перезапуск: `docker compose restart core`; остановка: `docker compose stop`; запуск: `docker compose up -d --wait`.

**5. Обновление и удаление.** Настройки, авторизация, TLS и GeoData хранятся в именованном томе. Перед обновлением сделайте приватную резервную копию. Docker обновляется заменой проверенного образа: загрузите архив нового релиза с проверкой SHA-256 (или проверенный дайджест GHCR), укажите соответствующий образ в `.env` и выполните `docker compose up -d --wait`. Не используйте системный агент обновления для Docker. `docker compose down` удаляет контейнер, сохраняя данные; `docker compose down -v` также удаляет том — только после резервного копирования и проверки выбранного проекта. Повторный запуск внешнего загрузчика не перезаписывает существующий каталог; при прерванной установке следуйте выведенной команде продолжения.

[Подробное руководство: GHCR, сеть, резервирование, восстановление и откат](deploy/docker/README.md#русский). Обычный systemd-установщик для Docker не предназначен.

### Проверенные платформы и ограничения

- v1.0.3: поддержка Hysteria2 Salamander и Gecko проверена на AMD64/ARM64 в изолированных туннелях с неизменённым Xray. На NanoPC T6 обе реальные подписки импортировали по 198 ссылок без пропусков (21 Hysteria2 и 177 VLESS); 17 из 21 Hysteria2 прошли один полный опрос Google. Доступность узлов зависит от сети и сервера; Gecko на реальной подписке не проверялся.

- v1.0.2: [Core CI](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078858), [LXC](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078918), [Docker](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078855), [публикация](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078899). LXC CI использует Debian 12 и Ubuntu 24.04 на AMD64/ARM64, тестовое TLS-зеркало и локальный комплект; Docker CI проверяет Bridge и Host на обеих архитектурах.
- 7 декабря 2026 года v1.0.2 прошла 72/72 проверки на Proxmox VE 9.3.1: непривилегированные LXC Debian 13 и Ubuntu 24.04 на AMD64 и ARM64, AppArmor enforce, штатный Nesting. Испытания проведены в изолированных QEMU TCG VM; это не сертификация нативного ARM64-оборудования. Для Ubuntu ARM64 использован проверенный корневой архив Canonical с исключением записей dev/ при подготовке шаблона.
- На предыдущей версии v1.0.1: чистые Debian 13 AMD64 и ARM64, официальный Proxmox VE 9.3 ARM64 с Debian 13: проверены установка, авторизация, перезагрузка, отмена и выполнение удаления и повторная установка без Tailscale. Ubuntu 24.04 ARM64 на Proxmox прошла базовую проверку панели и удаления.
- В приёмке v1.0.1 деинсталлятор проверен с отдельным работающим Xray, независимыми службами и файлами, маршрутами, DNS и firewall. Неизвестные нестандартные установки требуют ручной проверки.
- XDrive (Google Drive / Яндекс Диск): реализованы клиентский интерфейс и конфигурация, но передача трафика через реальное облако не принята. Функция экспериментальная; см. [ограничения](docs/XDRIVE.md).
- Проверки CI и Proxmox не гарантируют совместимость с любой конфигурацией хоста. Интернет-пресеты GeoData и реальное облако XDrive не входили в заключительную приёмку. Docker и системный установщик имеют разные процедуры обновления; штатное системное обновление меняет Core, не заменяя модифицированный Xray.

[Техническая документация](docs/TECHNICAL.md) · [Установка в LXC](docs/INSTALL-LXC.md) · [Авторизация](docs/PANEL-AUTH.md) · [Releases](https://github.com/Xenofan-git/HydraRoute-Core/releases)

---

## English

### What's new in 1.0.4

Direct or SOCKS5 GeoIP/GeoSite downloads (fail closed, 10 minutes per asset); validated Geo-Aggregator base activation and protected deletion; optional native Linux TProxy, off by default and mutually exclusive with M-UI. [GeoData and TProxy guide (EN)](https://github.com/Xenofan-git/HydraRoute-Core/wiki/GeoData-and-TProxy-EN).

**[Detailed panel user guide (Wiki, in Russian)](https://github.com/Xenofan-git/HydraRoute-Core/wiki/User-Guide-RU)** — connections, server selection, balancing, routing rules, GeoIP/GeoSite, DNS and troubleshooting.

### Quick start — choose your installation method

**Choose just one option. Do not run all three commands.** AMD64 (x86-64) and ARM64 (AArch64) are supported with automatic architecture detection.

| Option | Choose it for | Where to run the command |
|---|---|---|
| A. Linux / LXC | Debian/Ubuntu, VPS, NanoPi/NanoPC, VM or Proxmox LXC | In the target OS terminal or the LXC console |
| B. Docker Bridge | Docker with an isolated container network (standard Docker option) | On the Linux Docker host |
| C. Docker Host | Host applications that need local SOCKS5 and DNS access | On the Linux Docker host |

#### A. Linux and LXC (Proxmox) — one command

Recommended if you do not use Docker. Requires Debian/Ubuntu with systemd, internet access and root or sudo privileges. On Proxmox, use the **Debian/Ubuntu LXC console**, not the Proxmox host shell.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; if [[ $(cat /proc/1/comm) != systemd ]]; then echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2; exit 1; fi; missing=(); for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}"); done; [[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates); if (( ${#missing[@]} )); then "${admin[@]}" apt-get update; "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"; "${admin[@]}" bash "$f"'
```

Missing dependencies are installed automatically. This command downloads `install.sh` from the latest stable release. Core and modified Xray run as a system service; Docker is not required.

Select the dashboard address if prompted, then set the administrator username and password. The installer prints the dashboard URL: HTTPS on the selected private IP, port 17890, or local HTTP in localhost mode.

[Detailed Linux and LXC instructions](#native-install-en).

#### B. Docker Bridge — one command

The default Docker mode uses an isolated container network. On a clean **Debian 13 or Ubuntu 24.04/26.04 host (AMD64/ARM64)** the command detects and installs missing Docker Engine, Compose and utilities from configured APT repositories. Internet access, systemd and root or sudo are required for provisioning. A working Docker installation is retained.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f"'
```

After setting the username and password, the installer starts the container. By default the dashboard is available on the host at https://127.0.0.1:17890/. SOCKS5 and DNS are accessible within the container network namespace, not directly from the LAN.

#### C. Docker Host — one command

Use this mode when Linux host applications need access to Core's SOCKS5 and DNS through localhost. Requirements are the same as for Bridge. Do not run a conflicting native installation or a second conflicting Docker instance.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f" --host-network'
```

Default dashboard: https://127.0.0.1:17891/. The container uses the host network. Check that the required ports are free before installation.

**Important for both Docker modes:** for trusted LAN dashboard access, set the private IP variables before installation as described in the [detailed Docker guide](#docker-install-en). Never expose the dashboard or SOCKS5 to the public internet. The installer uses prebuilt v1.0.4 release images; no compilation is needed. Settings persist in a named volume. Updates use image replacement, not the native Linux update agent.

#### Before installing Docker: important details

| Environment | Preparation |
|---|---|
| Debian 13, Ubuntu 24.04 and 26.04, AMD64/ARM64 | On a clean systemd host, the command installs missing Docker Engine, Compose and utilities from configured APT repositories. Internet access and root/sudo are required. |
| Debian 12 and other Linux distributions | Prepare a compatible Docker Engine, Compose v2 supporting `up --wait` and `--wait-timeout`, and the required utilities first. |
| Existing working Docker | The accessible existing engine is retained; the daemon is not automatically replaced or restarted. |

- If Docker is installed but inaccessible, check user permissions, Docker context and daemon status. Do not remove existing containers to make installation work.
- If Compose is missing, the bootstrap installs a matching package only for a recognized packaged Docker installation. For custom or remote Docker, prepare the missing plugin manually.
- On a fresh host, APT may update packages required by the requested dependencies (for example libcurl together with curl); the plan is printed. No system-wide upgrade is run. Removals and downgrades are refused; if Docker already exists, updates to installed packages are also refused. Leftover Docker/containerd installations and unsupported environments stop provisioning. Do not bypass these safeguards by forcibly deleting data.
- Initial automatic Docker provisioning through sudo creates a root-owned project. Use `sudo -i` to manage it; the default directory is then `/root/.local/share/hydraroute-core/docker` unless HRCORE_DOCKER_DIR is set. The user is not automatically added to the docker group.
- A newly installed Docker daemon may configure its own networking rules. Do not confuse HydraRoute Core isolation with the Docker daemon's own changes.
- The HTTPS dashboard is host-local by default: Bridge uses port 17890 and Host uses port 17891. The address 127.0.0.1 on another computer does not reach the server. Configure a private LAN IP before installation or use an SSH tunnel. Never expose the dashboard or SOCKS5 to the public internet.
- Repeating the bootstrap does not overwrite an existing project directory. If interrupted after extraction, use the printed resume command. Update Docker by replacing the verified image, not with the native Core updater; preserve the named volume. The command `docker compose down -v` deletes volume data.

[Docker preparation, LAN configuration, management, updates and removal](#docker-install-en).

---

### About the project

**HydraRoute Core** is a standalone proxy connection manager, load balancer and split-routing service for Debian and Ubuntu. It targets ARM64 single-board computers (NanoPi, NanoPC and others) as well as AMD64 computers and servers. It does not require KeeneticOS or Entware.

**For detailed setup and usage instructions, see the [Wiki user guide (in Russian)](https://github.com/Xenofan-git/HydraRoute-Core/wiki/User-Guide-RU).**

The project builds on the ideas of **[HydraRoute Neo for Keenetic / Entware](https://github.com/Ground-Zerro/HydraRoute/tree/main/Neo)** by Ground-Zerro. [Original HydraRoute repository](https://github.com/Ground-Zerro/HydraRoute). Core is an independent Linux implementation with a different architecture, not an Entware package or an official HRNeo build.

**Features:**
- Hysteria2: plain connections and both official obfuscation modes, Salamander and Gecko, with subscription import and mixed-protocol balancing.
- Embedded web dashboard, independent subscriptions, node filters and scheduled refresh.
- Per-profile and optional shared SOCKS5 listeners with ordered domain, IP and GeoData rules, balancer, Direct and Block targets.
- Custom Xray 26.11.9 (`4e91203`): adaptive Observatory, manual rounds, offline sentinel checks and full probing after WAN recovery.
- Smart Health Monitor, watchdog, event history and 24-hour extended diagnostics.
- GeoIP/GeoSite management, rule overlap diagnostics, Do53/DoT/DoH DNS, statistics and ad blocking.
- systemd autostart, separate panel update agent and encrypted subscription storage.

**Important: Xray is modified specifically for HydraRoute Core.** The package includes a custom Xray 26.11.9 build, revision `4e91203`, with adaptive Observatory, faster WAN recovery and additional monitoring mechanisms. Do not replace it with stock Xray-core or update it through third-party installers: compatibility is not guaranteed. Use only builds distributed in this project's official releases. The corresponding modified source, MPL-2.0 license and build manifest are included.

A standard installation does not change host routes, interfaces, firewall or system DNS. Optional native Linux TProxy changes only its owned interception objects after explicit enablement; it is off by default. Router/application integration with its SOCKS5 endpoints is configured separately. Optional SmartDNS is a separate dependency, not included in the base installer.

<a name="native-install-en"></a>

### 1. Linux and LXC (Proxmox) installation — step by step

For regular Debian/Ubuntu, a VPS, virtual machine or LXC, follow this guide. If you specifically want to run HydraRoute Core in Docker, see the [Docker section](#docker--install-a-published-image) below.

**Step 1. Prepare the device.**

Use a computer, single-board computer, VPS or VM running Debian/Ubuntu with systemd, internet access and administrator privileges. Supported architectures are 64-bit AMD64 (x86-64) and ARM64 (AArch64). ARMv7, i386, Windows and Android are not Core installation targets.

For Proxmox LXC, open the **container's own console**, not the Proxmox host shell. The container must be running with a network address and internet access. v1.0.4 is covered by the unprivileged Debian and Ubuntu container acceptance matrix on both architectures. The v1.0.2 lifecycle was tested on Proxmox VE 9.3.1 (AMD64/ARM64, Debian 13/Ubuntu 24.04, QEMU TCG). Other LXC policies may differ. Use root in LXC and root or a user with sudo on regular Linux. Do not disable AppArmor or switch to a privileged container to install Core.

Open a terminal on the target Linux system or connect over SSH. Run installation commands there. Copy only the commands, not shell prompt characters such as `$` or `#`.

**Step 2. Install HydraRoute Core with one command.**

Use the copy button to copy the entire command, paste it into your Linux terminal, and press Enter. The command is a single physical line; visual wrapping in the terminal is normal. It works as root or as a regular user with sudo privileges. There is no separate curl or dependency installation step: missing utilities are detected and installed automatically through APT.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; if [[ $(cat /proc/1/comm) != systemd ]]; then echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2; exit 1; fi; missing=(); for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}"); done; [[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates); if (( ${#missing[@]} )); then "${admin[@]}" apt-get update; "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"; "${admin[@]}" bash "$f"'
```

If sudo requests a password, enter your Linux user's password, not the dashboard password. Password characters are normally hidden. Root does not need sudo. Access to Debian/Ubuntu repositories and GitHub is required. If APT or the download fails, installation stops; fix the problem and rerun the command.

This automatically selects the latest stable GitHub release, not a development branch. You do not need to change the version number. The installer detects architecture, downloads Core, modified Xray and service files, checks hashes and enables autostart. If an existing installation is detected, the installer displays:

```text
1. Update Core (keep settings; online)
2. Clean reinstall (retain private backup; create new settings)
0. Cancel
Choose action [0]:
```

- **1** updates only Core through the existing update agent, preserving settings, username and access mode. If already current, nothing changes. An active update agent and GitHub access are required.
- **2** performs a clean reinstall. The package is downloaded and verified, uninstall preflight runs, and the new IP and credentials are requested before removal. Type `yes` at `Confirm clean reinstall? Type yes:` to remove the standard installation while retaining a private backup. Old settings are not automatically restored. If installation fails after removal, retain the backup path and diagnostics; full installation rollback is not automatic.
- **0** or Enter cancels. Nonstandard installations or conflicting services require manual review.

**Step 3. Answer the installer prompts.**

A fresh v1.0.4 installation first offers a panel address if a suitable private IPv4 is present, then asks for administrator credentials.

| Terminal prompt | What to enter |
|---|---|
| `LAN panel IP [...]` | Press Enter for the only offered address; if several are listed, select one. Type `local` for localhost-only access. |
| `Administrator login [hydraroutecore]:` | Press Enter for `hydraroutecore` or enter your own username. |
| `Administrator password (at least 12 bytes):` | Choose a unique password of 12–1024 bytes. |
| `Confirm password:` | Repeat the password and press Enter. |

Password characters are hidden. Keep the credentials secure; they need not match your Linux credentials. Without an eligible private IP, localhost is selected. Existing accounts are not changed.

On success the installer prints a single summary (HydraRoute Core успешно установлен) with version, architecture, environment, dashboard URL, username, access mode, service and autostart status. LAN mode also shows the certificate SHA256 fingerprint. The actual password is never printed.

**Step 4. Automatic HTTPS setup.**

After selecting the address and entering credentials, there is nothing else to install or confirm. When a private IPv4 address is selected, the installer automatically:

1. Generates a unique self-signed TLS certificate (RSA 2048, SHA256), valid for 365 days, with the selected IP in its SAN.
2. Saves the certificate at `/var/lib/hydraroute/panel-tls/panel.crt` and the private key at `/var/lib/hydraroute/panel-tls/panel.key` with restricted access. Never copy the private key to other devices.
3. Configures built-in HTTPS on the selected IP and port 17890, keeping internal HTTP on 127.0.0.1 only.
4. Starts both services, verifies HTTPS using the generated certificate, checks the login page and unauthenticated API rejection (401), and prints the dashboard URL, username and certificate SHA256 fingerprint.

Nginx, Certbot, Let's Encrypt, a domain name, Tailscale and external authentication services are not required. OpenSSL is installed automatically when needed. If `local` is selected or no eligible private IPv4 exists, no certificate is generated: HTTP remains localhost-only. Use an SSH tunnel for remote access in this mode (section 3).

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

Expect two `active` responses, two `enabled` responses and JSON status `ok`. On a fresh install, Xray is not running yet (`runtime.configured=false`, `runtime.running=false`): this is normal, not an installation error. The dashboard is already available. Adding the first valid connection automatically triggers configuration preparation and starts Xray once validation succeeds. Download any required GeoIP/GeoSite databases first if your rules use them.

If installation fails or the dashboard does not open:

```bash
systemctl status hydraroute-core hydraroute-update --no-pager
ss -lntp 'sport = :17890'
sudo journalctl -u hydraroute-core -u hydraroute-update -b -n 80 --no-pager
```

Omit sudo when logged in as root. To check Core version, run `/usr/local/libexec/hydraroute/hrapi -version`. When reporting an issue, include Linux version, architecture (`uname -m`), virtualization environment (`systemd-detect-virt`) and error messages. Never publish credentials, subscriptions or backup files.

### 3. First dashboard sign-in

**LAN HTTPS mode — first sign-in from another device:**

1. Connect to a trusted local network from which the server or container IP is reachable.
2. Open the exact URL printed by the installer, for example `https://192.168.1.50:17890/`. Your browser may warn that the certificate is self-signed rather than issued by a publicly trusted CA.
3. Before entering your password, inspect the browser's certificate details and compare its SHA256 fingerprint with the fingerprint printed in the installer console. If your browser cannot display the certificate, do not bypass the warning: use a trusted SSH connection to retrieve the public certificate or use local-only access. Never accept a mismatched fingerprint.
4. After verification, accept an exception for this dashboard only (if supported by your browser), or import the verified public certificate into the client's trust store. Sign in with the username and password chosen during installation.

To display the fingerprint and validity dates again, run **on the server or inside the container console**:

```bash
sudo openssl x509 -in /var/lib/hydraroute/panel-tls/panel.crt -noout -fingerprint -sha256 -dates
```

Omit `sudo` as root. The certificate is valid for 365 days. Automatic renewal is not implemented in v1.0.4. Before expiry or when changing the selected IP, manually replace the certificate and, if necessary, adjust the HTTPS listener address according to the [authentication documentation](docs/PANEL-AUTH.md). Reserve the IP in DHCP to keep the dashboard address stable. Do not expose port 17890 to the internet.

**Localhost-only mode or an existing v1.0.0 installation:** open [http://127.0.0.1:17890/](http://127.0.0.1:17890/) on the target device itself. For remote access, use an SSH tunnel to the target Linux host or container with a reachable SSH server. Your computer's loopback address is not the remote server's address.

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

1. In the Hydra / GeoData section, download the GeoIP and GeoSite databases you need. Built-in providers are available. At the bottom of the GeoIP / GeoSite card, enable “Использовать подключение для загрузки Geo-файлов” (Use a connection for downloads) to select an enabled Xray SOCKS5 profile, or disable it for direct downloads. Save the setting; an unavailable profile stops the download without a direct fallback. Public-address DNS validation and SHA-256 checks remain active; local file uploads do not use the channel. For Geo-Aggregator, explicitly confirm “Загрузить как основные” to download and validate the standard Xray pair against current rules, then activate it with rollback. Check the required categories; additional databases can appear separately from standard files. The Delete button next to a source removes only unused additional files and the saved list; active standard files are protected, and the button is disabled whenever any category from the files to be removed is referenced by saved rules (including disabled rules).
2. In Connections, add a subscription or supported links. Select nodes, filters, balancing strategy and refresh settings.
3. After the first valid connection is added, Xray starts automatically once configuration preparation and validation succeed. No manual start is needed. If startup fails, check the connection settings, required GeoData and event log; if Xray was manually stopped, use the start button. In Monitor, confirm completion of the first full probe round.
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

The panel update button checks newer stable **Core** releases, verifies checksum and architecture, backs up the previous executable and performs readiness checks with rollback on failure. Replacing assets under the same release version does not automatically trigger a reinstall. Updating Core from v1.0.0 preserves existing administrator credentials and does not automatically enable LAN HTTPS.

**Important:** in v1.0.4, the standard panel update and installer option 1 update Core only, retaining the modified Xray. Joint in-place updates of both components are not yet implemented. Separate Xray updates are not recommended for users. Fresh installation or clean reinstall installs a compatible Core and modified Xray from the same release; during a clean reinstall, old settings remain in a private backup and are not restored automatically.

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

If the target cannot reach GitHub, download `install.sh`, `SHA256SUMS`, `hrapi-linux-<arch>`, `xray-linux-<arch>`, `hydraroute-core.service`, `hydraroute-update.service` and `hydraroute-core.conf` from the release on another computer. Replace `<arch>` with `arm64` or `amd64`. Transfer the files to one directory on the target. In `--bundle` mode prerequisites must already be installed. For a clean reinstall of an existing installation, also include `uninstall.sh` from the same release. In LXC run as root: the first command is read-only and the install command is `bash install.sh --bundle .`. On ordinary Linux with sudo:

```bash
bash install.sh --verify-only --bundle .
sudo bash install.sh --bundle .
```

### 8. Uninstall HydraRoute Core — step by step

Uninstalling stops the dashboard and its proxy connections. Settings, subscriptions and databases are retained in a private backup. The script targets standard v1.0.0–v1.0.4 installations. It refuses unknown units, systemd overrides, symlinks or nested mounts rather than removing unrelated configuration. The recognized stock LXC compatibility drop-in is preserved.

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

<a name="docker-install-en"></a>

### Docker — install a published image

**1. Prepare the Linux host.** On clean Debian 13 and Ubuntu 24.04/26.04 systems with systemd (AMD64/ARM64), the one-line command below automatically installs missing Docker Engine, Compose and utilities through APT. Package installation requires root/sudo and configured distribution repositories. On other Linux distributions, including Debian 12, install Docker and Compose supporting `up --wait` first using the [official instructions](https://docs.docker.com/engine/install/). A working Docker installation is retained; an inaccessible daemon, conflicting packages or a plan requiring removals/downgrades stops setup with diagnostics. A fresh host permits only dependency updates required by the requested packages; with existing Docker, upgrades to installed packages are refused. A newly installed system Docker daemon may configure its own networking rules.

If Docker is already installed, you can optionally check access:

```bash
docker info
docker compose version
```

**2. Choose one network mode.** No Go or local build is required. The bootstrap detects the Docker Engine architecture and verifies the archive checksums.

**Bridge (default):** isolated container network, local HTTPS dashboard at https://127.0.0.1:17890/.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f"'
```

**Host (alternative):** Linux host networking, local host applications can use Core's loopback SOCKS5/DNS. Default panel: https://127.0.0.1:17891/. Check for port conflicts and do not run a conflicting native installation.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f" --host-network'
```

For trusted LAN HTTPS access, export variables **before installation**, replacing the example with the host's actual private IPv4:
- Bridge: `export HR_PANEL_BIND_IP=192.168.1.10 HR_PANEL_HOST=192.168.1.10 HR_PANEL_PORT=17890`.
- Host: `export HR_PANEL_LISTEN_IP=192.168.1.10 HR_PANEL_HOST=192.168.1.10 HR_PANEL_PORT=17891`.

Persist the selected network variables in the installed bundle's `.env` without removing `HRCORE_IMAGE`. Do not expose the dashboard or SOCKS5 to the internet. Bridge SOCKS5/DNS remain container-loopback-only; simple port publishing does not expose them to the LAN. Trusted client containers may use `network_mode: "service:core"`; remote clients require a separately secured transport.

**3. Set up the administrator.** Press Enter for `hydraroutecore` or choose a username, enter and confirm a password of 12–1024 bytes. There is no default password. Verify the printed HTTPS certificate fingerprint before login. For remote access to the default local Bridge dashboard, use `ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP`, then open https://127.0.0.1:17890/. In Host mode use port 17891 on both sides.

**4. Manage the container.** When Docker is provisioned automatically through sudo, the project belongs to root; use a root shell (`sudo -i`) to manage it. The installer never adds users to the docker group. With an accessible existing Docker engine, the current user is retained. The default Compose directory is `$HOME/.local/share/hydraroute-core/docker` (or HRCORE_DOCKER_DIR). These examples use Bridge; for Host add `-f compose.host.yaml` after `docker compose` in every command.

```bash
cd "$HOME/.local/share/hydraroute-core/docker"
docker compose ps
docker compose logs -f core
```

Press Ctrl+C to exit log viewing. Restart with `docker compose restart core`, stop with `docker compose stop`, start with `docker compose up -d --wait`.

**5. Update or remove.** Settings, authentication, TLS and GeoData persist in the named volume. Make a private backup before updating. Verify/load the new release image archive or select a reviewed GHCR digest, set the matching image in `.env`, and run `docker compose up -d --wait`. Do not use the system update agent in Docker. `docker compose down` removes the container and preserves data; `docker compose down -v` also deletes the volume — only after backup and checking the correct project. The external bootstrap never overwrites an existing installation directory; resume an interrupted installation using the printed command.

[Detailed GHCR, networking, backup, restore and rollback instructions](deploy/docker/README.md#english). The native systemd installer is not intended for Docker.

### Verified platforms and limitations

- v1.0.3: Hysteria2 Salamander and Gecko verified on AMD64/ARM64 using isolated tunnels with the unchanged Xray. Both real subscriptions on NanoPC T6 imported 198 links each without skips (21 Hysteria2 and 177 VLESS); 17 of 21 Hysteria2 nodes passed one complete Google probe round. Node availability varies; live Gecko provider interoperability was not tested.

- v1.0.2: [Core CI](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078858), [LXC](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078918), [Docker](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078855), [publication](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078899). LXC CI uses Debian 12 and Ubuntu 24.04 on AMD64/ARM64 with a private TLS fixture and local bundle; Docker CI covers bridge and host on both architectures.
- On 7 December 2026, v1.0.2 passed 72/72 Proxmox VE 9.3.1 checks: unprivileged Debian 13 and Ubuntu 24.04 LXC on AMD64 and ARM64, AppArmor enforce and standard Nesting. Tests ran in isolated QEMU TCG VMs; this is not native ARM64 hardware certification. The Ubuntu ARM64 template used a verified Canonical rootfs with dev/ entries excluded during preparation.
- Prior v1.0.1 evidence: clean Debian 13 AMD64/ARM64 and official Proxmox VE 9.3 ARM64 with Debian 13: installation, authentication, reboot, uninstall preview/cancellation/removal and reinstall verified without Tailscale. Ubuntu 24.04 ARM64 on Proxmox passed basic dashboard and removal tests.
- v1.0.1 uninstaller acceptance verified coexistence with a separate running Xray, independent services/files, routes, DNS and firewall. Unknown nonstandard installations require manual review.
- XDrive (Google Drive / Yandex Disk): client UI and configuration are implemented, but real cloud traffic has not passed acceptance. Experimental; see [limitations](docs/XDRIVE.md).
- CI and Proxmox checks do not guarantee compatibility with arbitrary host policies. Live GeoData internet presets and real XDrive cloud traffic were outside final acceptance. Docker and native installs use different update paths; the native updater replaces Core, not the modified Xray.

[Technical documentation](docs/TECHNICAL.md) · [LXC installation](docs/INSTALL-LXC.md) · [Authentication](docs/PANEL-AUTH.md) · [Releases](https://github.com/Xenofan-git/HydraRoute-Core/releases)
