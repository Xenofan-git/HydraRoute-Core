# HydraRoute Core in Docker / HydraRoute Core в Docker

**Docker deployment for v1.0.2.** Verified release image archives can be loaded without Go or a registry account. Use the matching source revision for local builds.

## Русский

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

Каталог установки по умолчанию: `$HOME/.local/share/hydraroute-core/docker`. Команда не заменяет существующий каталог. Для host networking передайте скрипту `--host-network`. Для новой локальной сборки из исходников используйте отдельную команду ниже.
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
Для доступа по доверенной локальной сети создайте `.env` в каталоге Compose
до первого запуска (IP замените на фактический частный IPv4 хоста):

```dotenv
HR_PANEL_BIND_IP=192.168.10.219
HR_PANEL_HOST=192.168.10.219
HR_PANEL_PORT=17890
```

Docker перенаправляет порт на конкретный IP контейнера, который определяется
заново при каждом запуске. Host/Origin и SAN сертификата проверяются в Core.
При смене адреса панели или истечении сертификата остановите контейнер, сделайте
резервную копию тома, затем отдельно перенесите старый каталог сертификата:
```bash
cd deploy/docker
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
не делает loopback SOCKS5 доступным на хосте.

**Host networking (явный альтернативный режим Linux):**
```bash
HRCORE_IMAGE=hydraroute-core:local bash deploy/docker/install.sh --host-network
```
Панель по умолчанию: https://127.0.0.1:17891/.
Для HTTPS на частном LAN IP укажите в .env `HR_PANEL_HOST`,
`HR_PANEL_LISTEN_IP` и `HR_PANEL_PORT` (обычно 17891).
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
(umask 077; docker compose run --rm -T --no-deps --entrypoint tar core -C /var/lib/hydraroute -cpf - . > hydraroute-data.tar)
docker compose up -d --wait
```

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
mode and no host Docker socket. No systemd is required.

Install a verified release archive without Go using the one-line command in the Russian section above. For local builds, build/install from a matching reviewed source checkout (Go from go.mod, Git,
curl and Docker required for a source build):
```bash
HRCORE_IMAGE=hydraroute-core:local bash deploy/docker/install.sh
```
The installer creates an administrator interactively (default username
hydraroutecore, no default password), preserves existing credentials, and
prints the HTTPS URL and certificate fingerprint. Password is passed via
stdin only. A published image can be selected with HRCORE_IMAGE; do not assume
a registry tag exists before publication.

Default bridge network publishes HTTPS on https://127.0.0.1:17890/ only.
For a trusted LAN use HR_PANEL_BIND_IP, HR_PANEL_HOST and HR_PANEL_PORT in
deploy/docker/.env before initial startup; match the host and verify the
self-signed certificate fingerprint. SSH port forwarding is recommended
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
run a conflicting native Core. Use an independently secured transport to
serve remote SOCKS5 clients. Do not expose unauthenticated SOCKS5 to the internet.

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

Updates replace the whole image. The panel disables the system update
agent in Docker. Back up the stopped volume first; rebuild with
`bash build.sh hydraroute-core:local` and
`docker compose up -d --force-recreate --wait`, or select a reviewed
registry image in HRCORE_IMAGE and use Compose pull/up. Previous image
rollback requires compatible state. Compose down retains data, down -v
permanently deletes the volume. The backup command and TLS rotation procedure
are shown in the Russian section above. Optional external SmartDNS is not
bundled. Provider-specific connectivity and host-interface operations are
outside the initial container lifecycle smoke tests.

## Development acceptance

```bash
bash deploy/docker/build.sh hydraroute-core:ci v1.0.2
bash tests/docker/smoke.sh bridge
bash tests/docker/smoke.sh host
```
Run on a dedicated Linux Docker runner. These tests use private disposable
projects/volumes and a local VLESS fixture forwarding to a public GitHub HTTPS test resource, never production data. The test does not proxy requests to the protected loopback management API. CI builds
natively on AMD64 and ARM64, tests both networking modes, HTTPS/auth,
restricted updater, real modified Xray/SOCKS5 and state persistence across
container recreation. Only passing images are exported as CI artifacts.
