# Native panel authentication / Встроенная авторизация

HydraRoute Core embeds the original dark violet login page and its CSS/JS.
No Python login gateway, Nginx, hardware name or fixed network address is
required. The default HTTP listener remains loopback-only.

## Установка и миграция

Новая установка запрашивает имя администратора и пароль в терминале. В v1.0.1 логин по умолчанию — `hydraroutecore` (Enter); свой логин также допустим. Существующие учётные записи не меняются.
Пароль: 12–1024 байта, без перевода строки. Стандартного пароля нет.
В существующей установке **до замены рабочего бинарника** задайте пароль
кандидату от имени пользователя службы (при нестандартной установке
используйте её фактические пути):

```bash
read -r -s -p 'Пароль администратора: ' HR_PASSWORD; echo
printf '%s\n' "$HR_PASSWORD" | sudo -u hydraroute /path/to/candidate/hrapi -auth-init -auth-user hydraroutecore -state-dir /var/lib/hydraroute/state
unset HR_PASSWORD
```

Команда читает пароль из stdin, не из аргументов процесса, и не заменяет
существующий файл авторизации. При повторном использовании прежнего пароля
он должен удовлетворять новой политике длины. Старый APR1-хеш Nginx не
импортируется. Без подготовленного файла учётной записи вход и все
управляющие API закрыты; локальный healthz остаётся доступен установщику.

Хранилище: state/auth/credentials.json (0600), каталог auth (0700).
Соль 32 байта, PBKDF2-HMAC-SHA256, 600000 итераций. Хеш сохраняется атомарно
и синхронизируется с диском. Сеансы: случайный 256-битный токен, на сервере
хранится только его SHA-256; срок 8 часов, HttpOnly, SameSite=Strict, без
постоянного хранения. Выход отзывает текущий сеанс; смена пароля в
«Настройки → Авторизация» отзывает все сеансы. После перезапуска Core вход
потребуется снова, пароль сохраняется. Ограничение: пять попыток в минуту
на экземпляр (при использовании одного администратора и прокси, общая
защита от перебора). Отдельно ограничено число активных сессий.

## Доступ без Nginx

В новом установщике можно выбрать частный IPv4 для панели по HTTPS на порту 17890; при единственном адресе он выбран по умолчанию. Установщик создаёт самоподписанный сертификат, выводит его отпечаток и проверяет страницу входа и отказ API без сессии. Используйте фиксированный IP, следите за сроком сертификата (365 дней) и не пробрасывайте порт в интернет. Проверяйте отпечаток сертификата перед вводом пароля.

Для существующих установок и режима только localhost откройте http://127.0.0.1:17890/ непосредственно или через SSH-туннель. Для прямого HTTPS входа в существующей установке добавьте к её ExecStart:

```text
-https-listen 192.0.2.10:8443 -https-authority panel.example.org:8443 -https-cert /etc/hydraroute/tls/fullchain.pem -https-key /etc/hydraroute/tls/privkey.pem
```

Замените примеры на конкретный IP интерфейса и реальное имя/порт.
Сертификат должен быть действительным и содержать соответствующий SAN;
файлы доступны пользователю hydraroute, ключ не доступен посторонним.
TLS 1.2+, явный Host, проверка Origin, Secure cookie. Wildcard IP запрещён.
Рекомендуется доступ только через доверенную LAN или Tailscale и firewall.
Сам Core не выпускает сертификаты и не изменяет firewall; установщик v1.0.1 создаёт локальный самоподписанный сертификат для выбранного LAN IP. Используйте порт
выше 1024 для стандартной службы без привилегий. После обновления
сертификата перезапустите службу. Локальный HTTP healthz остаётся доступным,
но на нативном HTTPS он требует входа.

При использовании существующего HTTPS reverse proxy можно включить
-auth-secure-cookie. Прокси должен проверять внешний Host/Origin перед
преобразованием их в точный loopback authority, не публиковать внутренний
healthz без необходимости и сохранять Cookie/Set-Cookie. Не доверяйте
произвольным X-Forwarded-* заголовкам. Удалять прежнюю внешнюю авторизацию
только после проверки входа и отказа в доступе без сессии на новом Core.

## English summary

Fresh installations prompt for the administrator username and password. In v1.0.1, press Enter to use the default username `hydraroutecore`, or enter your own. Existing credentials remain unchanged.
Existing installations require explicit one-time provisioning before a
binary swap; the command never replaces an existing account. All management
routes require a server-side session. The local HTTP /healthz endpoint is
retained for installer/update-agent readiness. Native HTTPS can be enabled
using the four options above with a specific interface IP, exact authority,
and a matching certificate. The default loopback listener remains
unchanged. All active sessions are invalidated on restart or password
change. The original password remains stored only as a salted hash.
