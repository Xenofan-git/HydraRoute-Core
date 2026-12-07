# HydraRoute Core: установка и эксплуатация

[English](Quick-Start-EN) · [Релизы](https://github.com/Xenofan-git/HydraRoute-Core/releases) · [README](https://github.com/Xenofan-git/HydraRoute-Core#readme)

Выберите один режим: штатная установка Debian/Ubuntu с systemd (в том числе системный LXC) либо Docker Engine + Compose v2 на Linux. Для v1.0.2 предусмотрены AMD64 и ARM64; Docker и системный установщик не используют один том.

## Linux и непривилегированный LXC: одна команда

Запустите команду в интерактивной консоли целевой системы, для Proxmox — **в контейнере**, а не на самом хосте. Нужны работающий systemd (PID 1), доступ к APT и GitHub, свободный порт 17890. В LXC используйте root, на обычном Linux можно использовать sudo. Установщик ставит недостающие зависимости. Сохраняйте профиль AppArmor; не делайте контейнер привилегированным. Подробнее в [инструкции для LXC](https://github.com/Xenofan-git/HydraRoute-Core/blob/main/docs/INSTALL-LXC.md).

```bash
bash -c 'set -eu; export PATH="$PATH:/usr/sbin:/sbin"; admin=(); if (( EUID != 0 )); then admin=(sudo); fi; if [[ $(cat /proc/1/comm) != systemd ]]; then echo "ERROR: A running Debian/Ubuntu system with systemd is required." >&2; exit 1; fi; missing=(); for item in curl:curl python3:python3 flock:util-linux runuser:util-linux awk:mawk sha256sum:coreutils od:coreutils tr:coreutils mktemp:coreutils install:coreutils ip:iproute2 openssl:openssl; do command -v "${item%%:*}" >/dev/null || missing+=("${item#*:}"); done; [[ -s /etc/ssl/certs/ca-certificates.crt ]] || missing+=(ca-certificates); if (( ${#missing[@]} )); then "${admin[@]}" apt-get update; "${admin[@]}" apt-get install -y --no-install-recommends "${missing[@]}"; fi; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" --retry 2 https://github.com/Xenofan-git/HydraRoute-Core/releases/latest/download/install.sh -o "$f"; "${admin[@]}" bash "$f"'
```

Выберите частный IPv4 для HTTPS или `local` для локального режима с SSH-туннелем. Логин по умолчанию `hydraroutecore`; можно задать свой. Пароля по умолчанию нет; введите и подтвердите 12–1024 байта. Проверьте показанный отпечаток HTTPS перед входом. При повторном запуске выберите обновление Core с сохранением настроек, чистую переустановку с резервной копией или отмену. В нативной установке кнопка обновляет Core, не модифицированный Xray. Не отключайте авторизацию и не публикуйте порты панели в интернете. Для нативного удаления с приватной резервной копией используйте [инструкцию удаления](https://github.com/Xenofan-git/HydraRoute-Core#readme); команды Compose к нативной установке не относятся.

## Docker: готовый образ или GHCR

Docker-вариант предназначен для Linux AMD64 и ARM64 с Docker Engine и Docker Compose v2.
Core и собственный модифицированный Xray 26.11.9 (ревизия `4e91203`) работают в
одном контейнере; systemd внутри контейнера не нужен. При сборке Xray, его
лицензия MPL-2.0, манифест и соответствующий исходный код проверяются по
закреплённым SHA-256 и включаются в образ. Образ работает от UID/GID 10001,
с read-only rootfs, без capabilities, privileged, Docker socket и монтирования
системных каталогов хоста.

### 1. Установка

Для установки готового образа используйте команду ниже. Требуются Docker Engine, Compose v2, curl, tar и sha256sum. Компиляция и Go не нужны.

```bash
bash -c 'set -eu; f=$(mktemp); trap "rm -f -- $(printf %q "$f")" EXIT; curl -fsSL --proto "=https" --proto-redir "=https" https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.2/docker-install.sh -o "$f"; bash "$f"'
```

Каталог установки по умолчанию: `$HOME/.local/share/hydraroute-core/docker` (можно изменить через `HRCORE_DOCKER_DIR`). Скрипт определяет архитектуру **Docker Engine**, проверяет SHA-256 архива образа и комплекта Compose, загружает образ и ставит панель. Для Host замените заключительное `bash "$f"` в однострочной команде на `bash "$f" --host-network`. Команда не заменяет существующий каталог.

**Вариант GHCR без Go:** следующий пример проверяет архив Compose и закрепляет опубликованный мультиархитектурный дайджест. Docker сам выбирает Linux AMD64 или ARM64. Проверьте, что строка inspect показывает вашу архитектуру и ревизию `69c51d29f3039ae6c20ee7e4b5ac4623badd3e17`. Дайджест идентифицирует содержимое образа, а не независимую подпись автора. Не заменяйте его произвольным тегом. Для Host используйте `bash install.sh --host-network` в последней строке.

```bash
(
  set -eu
  umask 077
  base=https://github.com/Xenofan-git/HydraRoute-Core/releases/download/v1.0.2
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

Если GHCR недоступен, используйте архив релиза. В опубликованном загрузчике v1.0.2 прерывание распаковки могло оставить неполный каталог. В подготовленном исправлении архив проверяется и распаковывается в приватный соседний каталог, затем готовый комплект атомарно переносится на место без перезаписи. Пример для GHCR тоже подготавливает приватный соседний каталог. Если запуск прервался до атомарного переноса, итогового каталога нет и внешний запуск можно повторить. Если итоговый каталог уже создан, не удаляйте его и постоянный том: сравните установочные файлы со свежим проверенным комплектом и запустите внутри него `HRCORE_IMAGE=hydraroute-core:v1.0.2 bash install.sh` (с `--host-network` для Host). Для прямого GHCR используйте сохранённый в `.env` дайджест. При неполном каталоге подготовьте новый проверенный комплект и разберите состояние старого тома перед повторной попыткой. Не запускайте два экземпляра на одном томе.

Установщик запрашивает логин администратора и подтверждение пароля; пароля по умолчанию нет. При наличии учётной записи пароль не сбрасывается. После запуска выводятся адрес панели и SHA-256 отпечаток сертификата.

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
установки неактивна.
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

Проверьте вход, отпечаток, настройки и передачу трафика. Для отката сначала сохраните текущий том, затем выберите прежний проверенный дайджест/образ в `.env` и запустите `docker compose up -d --wait` с прежним режимом сети. Если старый образ несовместим с новым состоянием, не открывайте им рабочий том: восстановите сохранённую до обновления копию в отдельный том, проверьте и только затем переключайте. У базового v1.0.2 нет предыдущего официального Docker-релиза для автоматического отката.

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


## Что нельзя считать проверенным

[Docker CI v1.0.2](https://github.com/Xenofan-git/HydraRoute-Core/actions/runs/47693078855) проверяет Bridge и Host на обеих архитектурах в контролируемых средах. Проверка образа, HTTPS и SOCKS5 не заменяет полную приёмку резервного восстановления, веб-обновлений, DNS/GeoData и восстановления после отказов на вашем хосте. Внешний SmartDNS не входит в базовый образ; стенд не использует облачные подключения XDrive без разрешения. Политику безопасности контейнера не ослабляйте ради установки.
