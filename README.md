# PepeRate

Публичная карта сообщества Minecraft-сервера PepeLand.

## Запуск в Windows

Запустите Docker Desktop и выполните команды в PowerShell из корня проекта.

```powershell
docker compose up --build
```

Откройте [localhost:8080](http://localhost:8080). Если порт занят, задайте `$env:PEPERATE_HTTP_PORT = '8081'` в той же консоли перед запуском. PostgreSQL запускается первым, затем Compose выполняет миграции и поднимает API и Caddy. Только Caddy публикует порт на хосте.

## Сборка и проверки

Во второй консоли проверьте API и состояние контейнеров.

```powershell
docker compose ps -a
Invoke-RestMethod http://localhost:8080/api/v1/health
(Invoke-RestMethod http://localhost:8080/api/v1/worlds).worlds | Format-Table
```

Для сборки образов отдельно от запуска используйте `docker compose build`. С установленными Go и Node код можно проверить локально.

```powershell
go -C api vet ./...
go -C api test ./...
npm --prefix web ci
npm --prefix web run build
```

`docker compose down` останавливает сервисы и сохраняет именованные тома. Следующий `docker compose up --build` использует те же данные. В PostgreSQL миры имеют постоянные идентификаторы `mp1`, `mp2`, `mf` и `tz`. Caddy обслуживает `/public/` из отдельного тома, подключённого только для чтения.
