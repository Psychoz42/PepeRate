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

## Импорт карты

После запуска Compose выполните в PowerShell из корня проекта:

```powershell
$mp1Map = (Resolve-Path '2026-12-02_17.13.01_x-2560_z-2560.png').Path
docker compose run --rm -T --no-deps -v "${mp1Map}:/input.png:ro" api import-map -world mp1 -file /input.png -origin-x 2560 -origin-z 2560
$mp2Map = (Resolve-Path '2026-11-29_20.22.20_x-3072_z-3072.png').Path
docker compose run --rm -T --no-deps -v "${mp2Map}:/input.png:ro" api import-map -world mp2 -file /input.png -origin-x 3072 -origin-z 3072
(Invoke-RestMethod http://localhost:8080/api/v1/worlds/mp1/map).map
(Invoke-RestMethod http://localhost:8080/api/v1/worlds/mp2/map).map
```

Для другого экспорта замените путь, мир и привязку. Импортер принимает квадратный PNG с севером сверху, один пиксель на блок. `-origin-x` и `-origin-z` задают узел пиксельной сетки, соответствующий игровому (0, 0), в пикселях вправо и вниз от левого верхнего угла. Для этих двух экспортов привязка рассчитана по X и Z в именах файлов. Ориентацию и координаты предстоит сверить с игровыми ориентирами.

Готовая версия получает собственный URL. Оригинал сохраняется в томе `private_files` по пути `maps/<мир>/<версия>/original.png`. После записи всех тайлов команда атомарно переименовывает временный каталог и переключает мир на готовую версию в транзакции PostgreSQL. Во время импорта предыдущая карта доступна по прежнему адресу. При принудительном завершении могут остаться временные файлы или готовый каталог без записи в БД.

`GET /api/v1/worlds/{id}/map` возвращает объект `map` со значениями `version`, `size`, `originX`, `originZ`, `bounds`, `tileSize`, `minZoom`, `maxZoom` и `tileUrl`. Для мира без карты значение `map` равно `null`, неизвестный мир возвращает HTTP 404. В `bounds` нижние границы `minX`, `minZ` включены, верхние `maxX`, `maxZ` исключены. На уровне `maxZoom` каждый блок занимает один пиксель. На уровне `z` один пиксель покрывает сторону в `2^(maxZoom - z)` блоков. Колонка `{x}` и строка `{y}` в шаблоне `tileUrl` отсчитываются от левого верхнего угла PNG. Размер тайла — 256 × 256, поля за границей источника прозрачны.

## Демонстрационные места

После запуска Compose и импорта тестовой карты МП1 выполните в PowerShell:

```powershell
docker compose exec -T api peperate seed-demo
$pointsUrl = 'http://localhost:8080/api/v1/worlds/mp1/points'
(Invoke-RestMethod $pointsUrl).points | Format-Table
(Invoke-RestMethod "$pointsUrl/demo-mp1-fountain").point
(Invoke-RestMethod "$pointsUrl/demo-mp1-workshop").point
```

Команда добавляет в МП1 две вымышленные точки. У площади возле фонтана есть иллюстрация и три оценки, у мастерской на холме — три соавтора. Повторный запуск сохраняет существующие записи без дублирования. Иллюстрация доступна по адресу `/public/demo/fountain-v1.webp` из тома `public_files`.

- `GET /api/v1/worlds/{id}/points` возвращает массив `points` с идентификаторами, типами, названиями и целыми координатами блоков. Для мира без опубликованных мест массив пуст. Неизвестный мир возвращает HTTP 404.
- `GET /api/v1/worlds/{id}/points/{pointId}` возвращает объект `point` с описанием, авторами, фотографиями, рейтингом и опубликованными отзывами. Среднее `rating.average` равно `null`, если опубликованных оценок нет. Отсутствующая или неопубликованная точка и обращение к точке в другом мире возвращают HTTP 404.
