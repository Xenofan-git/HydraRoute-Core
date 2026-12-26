# HydraRoute Core in Docker / HydraRoute Core в Docker

**Docker deployment for v1.0.4.** Verified release image archives can be loaded without Go or a registry account. Use the matching source revision for local builds. Native host TProxy is not supported in Docker (including Host networking); the standard SOCKS5 policy remains available.

## Русский

Docker-вариант предназначен для Linux AMD64 и ARM64 с Docker Engine и Docker Compose v2.
Core и собственный модифицированный Xray 26.11.9 (ревизия `4e91203`) работают в
одном контейнере; systemd внутри контейнера не нужен. При сборке Xray, его
лицензия MPL-2.0, манифест и соответствующий исходный код проверяются по
закреплённым SHA-256 и включаются в образ. Образ работает от UID/GID 10001,
с read-only rootfs, без capabilities, privileged, Docker socket и монтирования
системных каталогов хоста.

### 1. Установка

Для установки готового образа используйте команду ниже. На чистых Debian 13 и Ubuntu 24.04/26.04 (AMD64/ARM64, systemd) недостающие Docker Engine, Compose и утилиты устанавливаются автоматически через настроенные APT-репозитории. Нужны root/sudo и интернет. На остальных Linux Docker и Compose с поддержкой `up --wait` подготавливаются заранее. Компиляция и Go не нужны. Работающий Docker не заменяется, конфликтующие пакеты не удаляются, недоступный демон не перезапускается. APT выводит план установки. На чистом хосте допускаются необходимые обновления зависимостей; удаления, понижения версий и полное обновление системы не выполняются. При существующем Docker обновления установленных пакетов отклоняются. Новый Docker может настроить собственные сетевые правила. При первой установке через sudo проект принадлежит root (управление через `sudo -i`); группа docker не изменяется.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f"'
```

Каталог установки по умолчанию: `$HOME/.local/share/hydraroute-core/docker` (можно изменить через `HRCORE_DOCKER_DIR`). Скрипт определяет архитектуру **Docker Engine**, проверяет SHA-256 архива образа и комплекта Compose, загружает образ и ставит панель. Для Host замените заключительное `bash "$f"` в однострочной команде на `bash "$f" --host-network`. Команда не заменяет существующий каталог.

**Вариант GHCR без Go:** следующий пример проверяет архив Compose и закрепляет опубликованный мультиархитектурный дайджест. Docker сам выбирает Linux AMD64 или ARM64. Проверьте, что строка inspect показывает вашу архитектуру и ревизию `69c51d29f3039ae6c20ee7e4b5ac4623badd3e17`. Дайджест идентифицирует содержимое образа, а не независимую подпись автора. Не заменяйте его произвольным тегом. Для Host используйте `bash install.sh --host-network` в последней строке.

```bash
(
  set -eu
  umask 077
  base=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4
  dest="${HRCORE_DOCKER_DIR:-$HOME/.local/share/hydraroute-core/docker}"
  image=ghcr.io/xenofan-git/hydraroute-core@sha256:e6ed5216b526156bf2bb3b4a73a52b04eacc30879001535c7ed576641efa8aea
  test ! -e "$dest" && test ! -L "$dest"
  files=$(mktemp -d)
  stage=
  cleanup() { rm -rf -- "$files"; if [[ -n "$stage" ]]; then rm -rf -- "$stage"; fi; }
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  for name in SHA256SUMS docker-compose-bundle.tar.gz; do
    curl -fsSL --proto '=https' --proto-redir '=https' "$base/$name" -o "$files/$name"
  done
  expected=$(awk '$2=="docker-compose-bundle.tar.gz" {
    if (++count!=1 || length($1)!=64 || $1!~/^[0-9a-f]+$/) exit 2
    hash=$1
  } END {if (count!=1) exit 2; print hash}' "$files/SHA256SUMS")
  (cd "$files"; printf '%s  %s\n' "$expected" docker-compose-bundle.tar.gz | sha256sum -c -)
  docker pull "$image"
  case "$(docker info --format '{{.Architecture}}')" in
    x86_64|amd64) arch=amd64;;
    aarch64|arm64) arch=arm64;;
    *) echo "Unsupported Docker Engine architecture" >&2; exit 1;;
  esac
  actual=$(docker image inspect --format '{{.Os}}/{{.Architecture}} {{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
  printf '%s\n' "$actual"
  test "$actual" = "linux/$arch 69c51d29f3039ae6c20ee7e4b5ac4623badd3e17"
  parent=$(dirname -- "$dest")
  mkdir -p -- "$parent"
  stage=$(mktemp -d -- "$parent/.hrcore-ghcr.XXXXXXXX")
  tar -xzf "$files/docker-compose-bundle.tar.gz" -C "$stage" --no-same-owner
  for required in install.sh compose.yaml compose.host.yaml; do
    [[ -f "$stage/$required" && ! -L "$stage/$required" ]]
  done
  bash -n "$stage/install.sh"
  [[ ! -e "$stage/.env" && ! -L "$stage/.env" ]]
  printf 'HRCORE_IMAGE=%s\n' "$image" > "$stage/.env"
  mv -T -n -- "$stage" "$dest"
  if [[ -d "$stage" ]]; then
    echo "Installation directory appeared concurrently; no files replaced: $dest" >&2
    exit 1
  fi
  stage=
  cd "$dest"
  bash install.sh
)
```

Если GHCR недоступен, используйте проверенный архив релиза. В этом примере сбой до переименования не создаёт конечный каталог: команду можно выполнить заново. После переименования продолжайте из проверенного каталога командой `bash install.sh` (для Host с `--host-network`), не заменяя каталог или том. Внезапная остановка процесса без возможности очистки может оставить временную скрытую папку рядом, но она не блокирует повторную установку. Не запускайте два экземпляра одновременно с одним томом.

**Локальная сборка (не нужна для готового образа):**
Установите Docker Engine, Compose v2, Git, Go (версия в go.mod) и curl на
машине для сборки. Для готового опубликованного образа Go не потребуется.
Из корня соответствующей версии репозитория:

```bash
HRCORE_IMAGE=hydraroute-core:local bash deploy/docker/install.sh
```

Скрипт проверяет Docker и Compose, при необходимости собирает локальный образ
`hydraroute-core:local`, запрашивает логин (по умолчанию hydraroutecore) и пароль
(12–1024 байта, ввод скрыт), запускает контейнер и выводит URL и SHA-256
отпечаток сертификата. Существующая учётная запись не перезаписывается.
Пароль передаётся по stdin, не в аргументах, Dockerfile, Compose или переменных
окружения. Повторный запуск работающей установки не меняет настройки.

Если у вас уже есть конкретный доверенный образ, задайте
`HRCORE_IMAGE=имя_образа:тег` при запуске. Указывайте проверенный тег/дайджест,
а не непроверенный образ стороннего автора. Существующие сборки для systemd
не являются Docker-образами.

По умолчанию HTTPS-панель доступна на **https://127.0.0.1:17890/**.
На удалённом сервере используйте SSH-туннель, например:
```bash
ssh -N -L 17890:127.0.0.1:17890 USER@SERVER_IP
```

Проверьте отпечаток самоподписанного сертификата перед вводом пароля.
Сертификат и ключ хранятся в томе, срок сертификата — 365 дней.
Не публикуйте панель или SOCKS5 в открытый интернет.

### 2. Сеть и доступ

**Bridge (по умолчанию)** — отдельное сетевое пространство контейнера, в котором
Core слушает на loopback HTTP для healthcheck и на конкретном IPv4 интерфейса
контейнера для HTTPS. Docker публикует только выбранный HTTPS-порт хоста.
Для доступа из доверенной LAN перед однострочной установкой экспортируйте эти переменные в текущей оболочке, например `export HR_PANEL_BIND_IP=… HR_PANEL_HOST=… HR_PANEL_PORT=17890`. Не создавайте каталог установки заранее: внешний загрузчик откажется его перезаписывать. При ручной подготовке комплекта запишите значения в `.env` перед запуском. IP замените на фактический частный IPv4 хоста:

```dotenv
HR_PANEL_BIND_IP=192.168.10.219
HR_PANEL_HOST=192.168.10.219
HR_PANEL_PORT=17890
```

После установки сохраните выбранные сетевые переменные в `.env` установленного комплекта, не удаляя заданный `HRCORE_IMAGE`. Docker перенаправляет порт на конкретный IP контейнера, который определяется
заново при каждом запуске. Host/Origin и SAN сертификата проверяются в Core.
При смене адреса панели или истечении сертификата остановите контейнер, сделайте
резервную копию тома, затем отдельно перенесите старый каталог сертификата:
```bash
# В каталоге установленного Compose-комплекта
docker compose stop
docker compose run --rm -T --no-deps --entrypoint sh core -c 'set -eu; cd /var/lib/hydraroute; test ! -e panel-tls.previous; mv panel-tls panel-tls.previous'
docker compose up -d --wait
```
При запуске создаётся новый сертификат. Проверьте новый отпечаток. Не удаляйте
старый ключ до успешной проверки. Если используете host-режим, передавайте
один и тот же `-f compose.host.yaml` во всех командах.

**SOCKS5 и DNS:** как и в обычном Core, внутренние SOCKS5 (например 16090,
16091 и общий 16080) и DNS (например 5353) слушают только loopback. Не
ослабляем эту защиту для Docker. В bridge-режиме клиентские контейнеры,
которым нужно доверенное локальное соединение с Core, подключаются к его
сетевому пространству через `network_mode: "service:core"` в том же
Compose-проекте. Например, приложение в такой сети обращается к
`socks5h://127.0.0.1:16080`, когда общий SOCKS5 включён в панели.
Этот режим также открывает клиенту внутренние loopback-порты; используйте
только доверенные приложения. Простой проброс порта через `ports:`
не делает loopback SOCKS5 доступным на хосте. Домашний роутер не может напрямую подключиться к loopback Core по LAN: нужен отдельно настроенный защищённый транспорт, например SSH-проброс или VPN с контролем доступа.

**Host networking (явный альтернативный режим Linux):**
```bash
HRCORE_IMAGE=hydraroute-core:local bash deploy/docker/install.sh --host-network
```
Панель по умолчанию: https://127.0.0.1:17891/.
Для HTTPS на частном LAN IP задайте `HR_PANEL_HOST`, `HR_PANEL_LISTEN_IP` и `HR_PANEL_PORT` (обычно 17891); IP в первых двух переменных укажите одинаковый. Перед однострочной установкой экспортируйте переменные, а после установки сохраните их в `.env`. В Host нет публикации портов Docker: доступ регулируют сетевой адрес и правила хоста. В Bridge также закрепите частный IP и ограничьте доступ правилами сети, не пробрасывайте порты в интернет.
В этом режиме Core использует сетевое пространство хоста, а не отдельную
Docker-сеть. Локальные приложения хоста могут обращаться к SOCKS5 и DNS
Core по 127.0.0.1. Убедитесь, что 17890, 17891, 16285, выбранные SOCKS5/DNS
порты свободны; параллельная штатная установка Core с теми же портами
не допускается. Host-режим не предназначен для Docker Desktop и не
обеспечивает сетевую изоляцию от хоста. Для доступа других устройств
LAN к SOCKS5 необходим отдельно настроенный защищённый транспорт/прокси,
как и в штатной установке. Доступ к физическим интерфейсам зависит от
сетевого режима; дополнительные привилегии автоматически не выдаются.

### 3. Управление, обновление и удаление

Выполняйте команды из каталога установки Compose (по умолчанию `$HOME/.local/share/hydraroute-core/docker`; для сборки из исходников — `deploy/docker`). Для host-режима добавляйте
`-f compose.host.yaml` после `docker compose`.

```bash
docker compose ps
docker compose logs -f core
docker compose restart core
docker compose stop
docker compose up -d --wait
```

Все настройки, шифрованные подписки и ключ шифрования, база геоданных,
конфигурация Xray, DNS, правила, авторизация и TLS сохраняются в именованном
томе `hydraroute-core_data` (по умолчанию). Два Core не могут одновременно
открывать один том: это блокируется файловой блокировкой.
При изменении имени Compose-проекта используется другой том.
Не удаляйте том и не используйте один том одновременно для systemd и Docker.

Контейнер обновляется **заменой образа**, а не перезаписью исполняемого
файла через системный агент. В панели это явно указано, кнопка системной
установки неактивна. Для обновления локальной сборки после проверки нового
коммита:
```bash
bash build.sh hydraroute-core:local
HRCORE_IMAGE=hydraroute-core:local docker compose up -d --force-recreate --wait
```
Для обновления из архива нового релиза скачайте архив вашей архитектуры и
SHA256SUMS, проверьте хеш, выполните `docker load -i архив.tar.gz`, затем
укажите новый тег `HRCORE_IMAGE=hydraroute-core:НОВАЯ_ВЕРСИЯ` в .env.
После резервного копирования и проверки совместимости Compose запустите
`docker compose up -d --wait`. Для доступного проверенного образа реестра
можно вместо загрузки архива использовать `docker compose pull core`. Перед заменой сделайте резервную копию
данных. Для отката используйте предыдущий проверенный образ; совместимость
форматов данных при понижении версии требует отдельной проверки.

Резервная копия (сначала остановить службу; архив содержит конфиденциальные
данные, храните его с правами 0600):
```bash
docker compose stop
(set -eC; umask 077; docker compose run --rm -T --no-deps --entrypoint tar core -C /var/lib/hydraroute -cpf - . > hydraroute-data.tar; sha256sum hydraroute-data.tar > hydraroute-data.tar.sha256)
docker compose up -d --wait
```

Для восстановления используйте **собственный проверенный архив** с файлом `.sha256` и совместимый закреплённый образ. Храните копию вместе с контрольной суммой; для следующей копии выбирайте другой путь, команда не перезаписывает существующие файлы. Сначала восстановите в отдельный новый том проекта `hydraroute-restore` через Bridge; остановите тестовую копию после проверки. Новый том может содержать пустые системные каталоги образа, но команда откажется писать поверх имеющихся файлов. Извлечение работает от UID/GID 10001, сохраняет права архива и не заимствует его владельцев. При проверке реальной копии сначала изолируйте исходящий трафик тестовой сети, чтобы не запускать записи подписок и прокси в рабочей среде. Используйте имя/IP из SAN сертификата; пример ниже подходит для локального сертификата на `127.0.0.1`, а для LAN-сертификата сохраняйте его имя и доверенную тестовую сеть. Не запускайте восстановление параллельно с другим процессом, использующим тот же том.

```bash
# bridge recovery project; choose an unused port
(
  set -eu
  backup="$PWD/hydraroute-data.tar"
  compose=(docker compose -f compose.yaml -p hydraroute-restore)
  test -s "$backup"
  sha256sum -c "$backup.sha256"
  test -z "$("${compose[@]}" ps --status running -q core)"
  "${compose[@]}" run --rm -T --no-deps --entrypoint sh core \
    -c 'set -eu; cd /var/lib/hydraroute; test -z "$(find . -mindepth 1 ! -type d -print -quit)"; tar --no-same-owner -xpf -' < "$backup"
  HR_PANEL_BIND_IP=127.0.0.1 HR_PANEL_HOST=127.0.0.1 HR_PANEL_PORT=27890 "${compose[@]}" up -d --wait
)
```

Проверьте вход, отпечаток, настройки и передачу трафика. Для отката сначала сохраните текущий том, затем выберите прежний проверенный дайджест/образ в `.env` и запустите `docker compose up -d --wait` с прежним режимом сети. Если старый образ несовместим с новым состоянием, не открывайте им рабочий том: восстановите сохранённую до обновления копию в отдельный том, проверьте и только затем переключайте. У базового v1.0.4 нет предыдущего официального Docker-релиза для автоматического отката.

Удалить контейнеры и сеть, оставив настройки:
```bash
docker compose down
```
Только для окончательного удаления после резервного копирования:
```bash
docker compose down -v
```
Вторая команда удаляет и том с настройками, учётными данными и ключами.
Ни одна из этих команд не удаляет штатные systemd-службы или другие
Compose-проекты.

Опциональный отдельный SmartDNS не входит в базовый образ, как и в базовый
нативный установщик. Встроенный Core DNS используется штатно. Первичная
проверка Docker покрывает базовый жизненный цикл, HTTPS, Xray, SOCKS5 и
сохранение состояния; работа всех внешних провайдеров и физические интерфейсы
хоста требуют отдельных испытаний.

## English

Linux AMD64/ARM64, Docker Engine and Compose v2. The image contains Core and
the project-modified Xray 26.11.9 (4e91203), pinned by SHA-256 along with
its license, build manifest and corresponding source. It runs as UID/GID
10001 with a read-only root filesystem, no Linux capabilities, no privileged
mode and no host Docker socket. No systemd is required. Corrections to the
separately published provenance files do not modify the existing images;
their embedded historical notice remains unchanged.

### Install: release archive or GHCR

On clean Debian 13 and Ubuntu 24.04/26.04 hosts (AMD64/ARM64, systemd), the one-line launcher and archive bootstrap automatically install missing Docker Engine, Compose and utilities through configured APT repositories. Internet and root/sudo are required. Other Linux hosts need Docker and Compose with `up --wait` prepared first. A working engine is retained, no conflicting packages are removed, an unavailable daemon is not restarted, and APT plans requiring removals or downgrades are refused. On a fresh host, required dependency updates are allowed and the plan is printed; no system-wide upgrade is performed. With existing Docker, upgrades to installed packages are refused. A newly installed Docker daemon may configure its own networking rules. Initial provisioning via sudo creates a root-owned project (manage it via `sudo -i`); docker group membership is not changed. The archive bootstrap selects the Docker Engine architecture, verifies the image archive and Compose bundle against SHA256SUMS, and requires no Go. It refuses to overwrite an existing Compose directory. The default directory is `$HOME/.local/share/hydraroute-core/docker`; set `HRCORE_DOCKER_DIR` to change it. For Host, replace the final `bash "$f"` with `bash "$f" --host-network`.

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; if ! command -v curl >/dev/null || [[ -f /etc/debian_version && ! -s /etc/ssl/certs/ca-certificates.crt ]]; then . /etc/os-release; case "${ID:-}:${VERSION_ID:-}" in debian:13|ubuntu:24.04|ubuntu:26.04) ;; *) echo "Install curl and CA certificates manually on this system." >&2; exit 1;; esac; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; "${admin[@]}" apt-get update; plan=$("${admin[@]}" env LC_ALL=C apt-get -s --no-remove --no-install-recommends install curl ca-certificates); printf "%s\\n" "$plan"; if grep -Eq "^Remv |^Purg |[1-9][0-9]* downgraded" <<<"$plan"; then echo "APT requires removal or downgrade; review manually." >&2; exit 1; fi; if command -v docker >/dev/null || command -v dockerd >/dev/null || [[ -e /var/lib/docker || -e /var/lib/containerd || -e /etc/docker || -e /var/run/docker.sock ]]; then if grep -Eq "^Inst [^ ]+ \\[" <<<"$plan"; then echo "Existing Docker: prepare curl/CA dependencies manually to avoid upgrading installed packages." >&2; exit 1; fi; fi; "${admin[@]}" env LC_ALL=C apt-get -y --no-remove --no-install-recommends install curl ca-certificates; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4/docker-install.sh -o "$f"; bash "$f"'
```

For a direct GHCR install, verify the Compose bundle before unpacking it and pin the multi-platform index digest. Docker selects the AMD64 or ARM64 image. Check that the inspect output shows your architecture and source revision `69c51d29f3039ae6c20ee7e4b5ac4623badd3e17`. A digest identifies image content; it is not an independent publisher signature. For Host, use `bash install.sh --host-network` as the last command.

```bash
(
  set -eu
  umask 077
  base=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.4
  dest="${HRCORE_DOCKER_DIR:-$HOME/.local/share/hydraroute-core/docker}"
  image=ghcr.io/xenofan-git/hydraroute-core@sha256:e6ed5216b526156bf2bb3b4a73a52b04eacc30879001535c7ed576641efa8aea
  test ! -e "$dest" && test ! -L "$dest"
  files=$(mktemp -d)
  stage=
  cleanup() { rm -rf -- "$files"; if [[ -n "$stage" ]]; then rm -rf -- "$stage"; fi; }
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  for name in SHA256SUMS docker-compose-bundle.tar.gz; do
    curl -fsSL --proto '=https' --proto-redir '=https' "$base/$name" -o "$files/$name"
  done
  expected=$(awk '$2=="docker-compose-bundle.tar.gz" {
    if (++count!=1 || length($1)!=64 || $1!~/^[0-9a-f]+$/) exit 2
    hash=$1
  } END {if (count!=1) exit 2; print hash}' "$files/SHA256SUMS")
  (cd "$files"; printf '%s  %s\n' "$expected" docker-compose-bundle.tar.gz | sha256sum -c -)
  docker pull "$image"
  case "$(docker info --format '{{.Architecture}}')" in
    x86_64|amd64) arch=amd64;;
    aarch64|arm64) arch=arm64;;
    *) echo "Unsupported Docker Engine architecture" >&2; exit 1;;
  esac
  actual=$(docker image inspect --format '{{.Os}}/{{.Architecture}} {{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
  printf '%s\n' "$actual"
  test "$actual" = "linux/$arch 69c51d29f3039ae6c20ee7e4b5ac4623badd3e17"
  parent=$(dirname -- "$dest")
  mkdir -p -- "$parent"
  stage=$(mktemp -d -- "$parent/.hrcore-ghcr.XXXXXXXX")
  tar -xzf "$files/docker-compose-bundle.tar.gz" -C "$stage" --no-same-owner
  for required in install.sh compose.yaml compose.host.yaml; do
    [[ -f "$stage/$required" && ! -L "$stage/$required" ]]
  done
  bash -n "$stage/install.sh"
  [[ ! -e "$stage/.env" && ! -L "$stage/.env" ]]
  printf 'HRCORE_IMAGE=%s\n' "$image" > "$stage/.env"
  mv -T -n -- "$stage" "$dest"
  if [[ -d "$stage" ]]; then
    echo "Installation directory appeared concurrently; no files replaced: $dest" >&2
    exit 1
  fi
  stage=
  cd "$dest"
  bash install.sh
)
```

If GHCR is unavailable, use the verified release archive instead. This example does not produce a final directory if interrupted before the rename: rerun it. After the rename, resume from the verified directory with `bash install.sh` (add `--host-network` for Host), without replacing the existing directory or volume. A hard interruption can leave a hidden staging directory alongside it, but will not block a retry. Do not start two instances against one volume.

For local builds, build/install from a matching reviewed source checkout (Go from go.mod, Git, curl and Docker required):
```bash
HRCORE_IMAGE=hydraroute-core:local bash deploy/docker/install.sh
```
The installer creates an administrator interactively (default username
hydraroutecore, no default password), preserves existing credentials, and
prints the HTTPS URL and certificate fingerprint. Password is passed via
stdin only. Select a trusted image with `HRCORE_IMAGE`; do not substitute a mutable tag for a verified digest without checking it.

Default bridge network publishes HTTPS on https://127.0.0.1:17890/ only.
For a trusted LAN, export `HR_PANEL_BIND_IP`, `HR_PANEL_HOST` and `HR_PANEL_PORT` before the archive one-liner, or place them in the verified bundle’s `.env` before the inner installer. Do not precreate the archive bootstrap destination. Use the actual private IPv4 of the host for both bind IP and panel host, and restrict LAN access with network rules. Match the host and verify the
self-signed certificate fingerprint. Save the selected network variables in the installed bundle’s `.env` without removing `HRCORE_IMAGE`. SSH port forwarding is recommended
for remote access. The certificate persists in the volume (365-day validity);
stop and back up the service before explicitly moving panel-tls aside to
regenerate it.

SOCKS5 and DNS retain their loopback-only boundary. In bridge mode, trusted
client containers can join the Core network namespace using
network_mode: "service:core" in the same project. Linux-only host networking
is available via `bash deploy/docker/install.sh --host-network`; the
default panel is https://127.0.0.1:17891/. Host mode uses the host network
stack and allows local host applications to use loopback SOCKS5/DNS, but
does not isolate networking from the host. Ensure ports are free and do not
run a conflicting native Core. For LAN HTTPS in Host, set `HR_PANEL_HOST` and `HR_PANEL_LISTEN_IP` to the same private host IPv4, choose a free `HR_PANEL_PORT` (normally 17891), and restrict access with host/network rules. Use SSH forwarding or a secured VPN/transport with explicit authentication/access controls for remote SOCKS5 clients; a home router next to Core cannot directly reach its loopback SOCKS5. Do not expose unauthenticated SOCKS5 to the internet.

Run Compose commands from the installed Compose directory (or deploy/docker for source builds) (use -f compose.host.yaml for
host mode). Named volume hydraroute-core_data stores the complete private
state, credentials, subscription encryption key, certificate, configuration
and GeoData; do not share it between running instances.

```bash
docker compose ps
docker compose logs -f core
docker compose restart core
docker compose stop
docker compose up -d --wait
```

### Updates, backup, restore and rollback

Updates replace the whole image. The panel disables the system update
agent in Docker. Stop the service and make a private backup before changing
images, using the same Compose project and file (`-f compose.host.yaml` for Host).
Keep the archive and its checksum private: the archive contains credentials and encryption material. Use a new filename for later backups; the command refuses to overwrite a file.

```bash
docker compose stop
(set -eC; umask 077; docker compose run --rm -T --no-deps --entrypoint tar core -C /var/lib/hydraroute -cpf - . > hydraroute-data.tar; sha256sum hydraroute-data.tar > hydraroute-data.tar.sha256)
docker compose up -d --wait
```

For restoration, use your own verified backup with its `.sha256` file and a compatible reviewed image. First restore to a fresh, separate Compose project and volume. The image may seed empty directories; the command refuses to overwrite existing files. Extraction preserves modes and runs as UID/GID 10001 without restoring archive ownership. The example uses Bridge with an unused local port and a certificate issued for 127.0.0.1; match the saved certificate SAN and use a trusted disposable network if restoring a LAN certificate. Restrict egress when restoring a real backup in a test environment, so saved subscriptions and proxies do not make unintended requests. Stop the test instance when checked and never start two processes using one volume.

```bash
# bridge recovery project; choose an unused port
(
  set -eu
  backup="$PWD/hydraroute-data.tar"
  compose=(docker compose -f compose.yaml -p hydraroute-restore)
  test -s "$backup"
  sha256sum -c "$backup.sha256"
  test -z "$("${compose[@]}" ps --status running -q core)"
  "${compose[@]}" run --rm -T --no-deps --entrypoint sh core \
    -c 'set -eu; cd /var/lib/hydraroute; test -z "$(find . -mindepth 1 ! -type d -print -quit)"; tar --no-same-owner -xpf -' < "$backup"
  HR_PANEL_BIND_IP=127.0.0.1 HR_PANEL_HOST=127.0.0.1 HR_PANEL_PORT=27890 "${compose[@]}" up -d --wait
)
```

Verify login, certificate fingerprint, settings and traffic. For an update, verify/load the new release archive or choose a reviewed registry digest, set `HRCORE_IMAGE` in `.env`, and run `docker compose up -d --wait` using the same network mode. For rollback, back up current state, select the previous verified image/digest and recreate. If state is incompatible, do not point the earlier image at the active volume: restore the pre-update backup separately, verify, then switch. There is no earlier official Docker image baseline for v1.0.4.

`docker compose down` removes containers and keeps the data volume.
`docker compose down -v` also permanently removes that volume, including configuration, credentials and keys; use it only after backing up and confirming the correct Compose project. Optional external SmartDNS is not bundled. Provider-specific connectivity and host-interface operations are outside the initial Docker CI smoke tests.

## Development acceptance

```bash
bash deploy/docker/build.sh hydraroute-core:ci v1.0.4
bash tests/docker/smoke.sh bridge
bash tests/docker/smoke.sh host
```
Run on a dedicated Linux Docker runner. These tests use private disposable
projects/volumes and a local VLESS fixture forwarding to a public GitHub HTTPS test resource, never production data. The test does not proxy requests to the protected loopback management API. CI builds
natively on AMD64 and ARM64, tests both networking modes, HTTPS/auth,
restricted updater, real modified Xray/SOCKS5 and state persistence across
container recreation. Only passing images are exported as CI artifacts.
