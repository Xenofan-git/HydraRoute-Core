# XDrive (Google Drive / Яндекс Диск)

> Experimental in v1.0.1: real cloud traffic has not been accepted. Do not treat successful configuration validation as a working cloud session.

HRCore client integration for the existing Xray 26.11.9 revision 4e91203.
The server must already be configured for encrypted VLESS over the same XDrive
storage account/folder. HRCore does not provision server or cloud accounts.

## Panel

Open **Сеть → Подключения → Добавить подключение**, open the XDrive tab and select Google Drive or Яндекс Диск. Enter the VLESS UUID, server-provided VLESS
Encryption and existing shared folder identifier/name. Google Drive requires
Client ID, Client Secret, Refresh Token; Yandex Disk requires login and a
WebDAV application password. Use a single folder ID/name consisting of ASCII
letters, digits, dot, underscore or hyphen (up to 128 characters). The folder
must already exist. The client uses cloud API endpoints, not the placeholder
VLESS host in its generated link.

A single manual XDrive profile can be updated by entering a replacement
private link in its settings. Empty input preserves credentials. The stored
node identity is retained.

## Private share links

There is no established interoperable URI syntax confirmed for this revision.
HRCore supports the following extension:
`vless://UUID@127.0.0.1:443?type=xdrive&security=tls&encryption=ENC&xdrive=URLENCODED_JSON#NAME`.
Use ordinary URL query encoding. The JSON object contains
`service` ("google-drive" or "yandex-disk"), `remoteFolder` and `secrets`
(three strings for Google, two for Yandex). `extra` is accepted instead of
`xdrive`, but not together with it. These links contain credentials; never
share them publicly or paste them in logs. Arbitrary templates, local
storage, S3 and custom TLS SNI are not supported by this HRCore extension.

Yandex uses the fixed HTTPS WebDAV template from the pinned upstream
yandex_live_test.go, not an arbitrary template supplied by a subscription.
The Google Drive provider is native. Encrypted VLESS is mandatory; native
settings.multiplex is generated automatically. Legacy outbound mux and
profile packet masks are not applied to XDrive nodes. Balancer/Observatory
selection uses the existing node contract; direct ICMP is not applicable.

Profiles use the existing encrypted store. The generated Xray runtime JSON
necessarily contains credentials and is protected with mode 0600. Preview
and metadata omit links and secrets. Raw Xray validation output is suppressed
for configurations containing XDrive. Real cloud runtime logging, provider
authentication, service quotas, throughput and end-to-end sessions require
separate live acceptance. No real cloud account was used in offline tests.
