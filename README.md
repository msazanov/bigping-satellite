# BigPing Satellite

Клиент со встроенным Xray-core для доступа к согласованному TCP-сервису устройства через хаб. Поддерживает VLESS поверх TCP с TLS, обратный туннель и опциональный SOCKS5 на 127.0.0.1. Для этих двух направлений нужны разные UUID.

## Установка

Скачайте установщик из [Releases](https://github.com/msazanov/bigping-satellite/releases). Установщик сверяет SHA-256 бинарника с файлом того же релиза. Запускайте после проверки скрипта. Права администратора не требуются.

Linux amd64, 386, arm64, armv7 и macOS Intel или Apple Silicon

```sh
curl -fLsS https://github.com/msazanov/bigping-satellite/releases/latest/download/install.sh -o install.sh
sh install.sh
"$HOME/.local/bin/satellite" version
```

Windows x64 и ARM64, PowerShell

```powershell
Invoke-WebRequest https://github.com/msazanov/bigping-satellite/releases/latest/download/install.ps1 -OutFile install.ps1
.\install.ps1
& "$env:LOCALAPPDATA\BigPing\bin\satellite.exe" version
```

## Подключение

Потребуются действующий HTTPS-шлюз BigPing, одноразовый код из личного чата и отдельный приватный профиль транспорта от оператора хаба. Установщик не запускает фоновый сервис. Введите код только в терминале, не передавайте его в параметрах команды.

```sh
satellite -gateway https://gateway.example.invalid pair
satellite -allow home:tcp:8123 -transport /private/transport.json run
```

Храните каталог `.satellite` и профиль транспорта в приватном каталоге пользователя. На Unix файл профиля должен иметь режим 0600. На Windows ограничьте права ACL. Запускайте обе команды из одного каталога или укажите один и тот же `-state`. Без профиля выполняется только синхронизация. При потере авторизации соединения закрываются после обмена со шлюзом. SOCKS5 доступен локальным процессам без пароля, не включайте его на общем компьютере.

Профиль содержит Device, Service, Selection, UUID, Address, Ingress, Certificate и ServerName. Поля ForwardUUID и Socks включают прямой прокси. Необязательный массив Fallbacks содержит до трёх альтернативных адресов IP:порт того же TLS-хаба. При ошибке установления TCP клиент перебирает их по порядку, до трёх секунд на попытку. Новые соединения снова проверяют основной адрес. Сертификат и идентичность хаба остаются прежними. Ошибка TLS не разрешает небезопасное соединение. Открытые TCP-сессии после разрыва восстанавливает приложение.

## Сборка

```sh
go mod verify
go test ./...
./build.sh dist
./docker-context.sh dist /tmp/satellite-build /etc/ssl/certs/ca-certificates.crt
docker build --network=none -t bigping-satellite /tmp/satellite-build
docker run --rm bigping-satellite version
```

Используйте публичный набор корневых сертификатов без частных корней. Для Docker сохраняйте том /state между запусками. Loopback относится к контейнеру. Не отправляйте состояние устройства в контекст сборки.

CI проверяет зависимости, запускает тесты и собирает восемь бинарников. Теги v* публикуют готовые сборки в GitHub Releases. Dependabot проверяет Go-модули и GitHub Actions еженедельно.

В клиент встроен [Xray-core 26.10.31](https://github.com/XTLS/Xray-core/tree/a4a3dff5b20c2faae567b742c172c7b95e75c083) под MPL-2.0. Версии зависимостей указаны в go.mod и go.sum.
