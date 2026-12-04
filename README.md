# PepeRate

Публичная карта сообщества Minecraft-сервера PepeLand.

## Запуск в Windows

Запустите Docker Desktop и выполните команды в PowerShell из корня проекта.

```powershell
docker compose up --build
```

Откройте [localhost:8080](http://localhost:8080). Если порт занят, задайте `$env:PEPERATE_HTTP_PORT = '8081'` в той же консоли перед запуском. PostgreSQL запускается первым, затем Compose выполняет миграции и поднимает API и Caddy. Только Caddy публикует порт на хосте.

### Если Docker не запускается после перезагрузки этого ПК

Проверьте `docker version`. Если в выводе есть версия Server, переходите к `docker compose up -d`. Если движок недоступен и повторился знакомый сбой Docker Desktop, полностью закройте Docker Desktop через меню в трее. Для восстановления на этом ПК помогало переименование двух служебных каталогов с сохранением копий. Выполните в PowerShell после выхода из Docker Desktop.

```powershell
if (Get-Process 'Docker Desktop','com.docker.backend' -ErrorAction SilentlyContinue) {
    throw 'Дождитесь полного завершения Docker Desktop'
}
$localRoot = (Resolve-Path -LiteralPath $env:LOCALAPPDATA).Path
$stamp = Get-Date -Format yyyyMMdd-HHmmss
foreach ($relative in @('docker-secrets-engine', 'Docker\run')) {
    $path = Join-Path $localRoot $relative
    if (Test-Path -LiteralPath $path -PathType Container) {
        $dir = Get-Item -LiteralPath $path -Force
        if ($dir.FullName -ne $path -or ($dir.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Проверьте путь к служебной папке: $path"
        }
        Rename-Item -LiteralPath $dir.FullName -NewName ($dir.Name + '.peperate-backup-' + $stamp) -ErrorAction Stop
    }
}
docker desktop start --detach
```

Когда `docker version` снова показывает Server, запустите `docker compose up -d` из корня проекта и проверьте сайт по командам ниже. Папки с суффиксом даты остаются рядом с исходными, именованные тома Compose сохраняются.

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

## Вход через Discord

Администратор указывает в локальном `.env` настройки приложения Discord. В Compose их получает сервис `api`.

| Переменная | Значение |
| --- | --- |
| `DISCORD_CLIENT_ID` | ID приложения Discord |
| `DISCORD_CLIENT_SECRET` | Секрет приложения |
| `DISCORD_GUILD_ID` | ID сервера PWGood |
| `DISCORD_PLAYER_ROLE_ID` | ID роли игрока |
| `DISCORD_ADMIN_USER_IDS` | Discord user ID администраторов через запятую. Пустое значение разрешено |
| `DISCORD_REDIRECT_URI` | Полный адрес возврата, зарегистрированный в Discord Developer Portal. По умолчанию `http://localhost:8080/api/v1/auth/discord/callback`. При изменении `PEPERATE_HTTP_PORT` локальный адрес использует новый порт |

После изменения настроек выполните `docker compose up -d --build`. Откройте сайт на том же адресе, для которого зарегистрирован возврат. Кнопка «Войти через Discord» запрашивает доступ к имени аккаунта и данным участника сервера (`identify`, `guilds.members.read`). Через меню аккаунта можно посмотреть статус роли, увидеть отметку администратора и выйти. Карта работает и при отключённом входе.

Сессия сайта действует семь дней. Сервер хранит хеш идентификатора сессии, шифрует токены Discord ключом, производным от секрета приложения, и обновляет их при перепроверке. После смены секрета пользователю потребуется повторно войти для обновления роли. Для домена используется HTTPS и cookie с флагом Secure. Локальный HTTP поддерживается на loopback-адресе.

Сервер запоминает подтверждённую роль на 15 минут. При следующем обращении к сессии после этого срока он автоматически сверяет роль с Discord. Одной проверки достаточно для всех открытых сессий аккаунта. Если Discord сообщает о снятии роли или временно недоступен, права игрока отключаются во всех сессиях. В обоих случаях меню показывает кнопку «Проверить роль». В течение минуты после проверки кнопка показывает оставшееся время. Это ограничение действует на сервере для всех сессий аккаунта. При подтверждённой роли меню показывает только её статус, а перепроверка выполняется автоматически. Административные права проверяются отдельно по текущему списку Discord user ID.

**Маршруты API**

- `GET /api/v1/auth/discord/login` начинает вход. `GET /api/v1/auth/discord/callback` принимает одноразовый ответ Discord и возвращает браузер на карту.
- `GET /api/v1/auth/session` возвращает `loginAvailable` и `user`. Для гостя `user` равен `null`. У вошедшего доступны `discordId`, `username`, `isPlayer`, `isAdmin`, `roleStatus`, `nextRoleCheckAt`.
- `POST /api/v1/auth/role/recheck` возвращает обновлённую сессию либо HTTP 429 с `Retry-After` при кулдауне, 503 при временном сбое или 401, если нужно войти заново.
- `POST /api/v1/auth/logout` завершает текущую сессию и возвращает HTTP 204. Оба POST требуют заголовок `Origin` с адресом сайта.

Интеграционные тесты используют отдельный PostgreSQL и имитацию Discord. Перед `go -C api test -count=1 ./internal/auth` задайте в PowerShell `$env:PEPERATE_TEST_DATABASE_URL` со строкой подключения к тестовой БД. Тесты создают и удаляют собственные временные схемы.

## Профили игроков

При первом входе через Discord сайт предлагает указать ник Minecraft Java и показывает превью скина. Настройку можно отложить и открыть позже в меню аккаунта через «Мой профиль». Подходят от 3 до 16 латинских букв, цифр или знаков подчёркивания. Сохранение доступно при любом статусе роли PWGood. Введённый ник служит для отображения и поиска, а права остаются привязаны к Discord user ID. У нескольких профилей может быть один ник Minecraft.

В «Поиске игроков» введите начало ника Minecraft или Discord без учёта регистра. Запрос с `@` ищет только по Discord. Рядом с каждым ником Minecraft показано имя Discord. Выбор результата открывает профиль этого Discord-аккаунта. В поиске участвуют аккаунты с сохранённым профилем.

Сервер получает публичный скин Minecraft Java, накладывает внешний слой лица на основной и кэширует результат в памяти. Когда источник временно недоступен, сервер по возможности использует ранее полученное изображение. Если подходящего изображения нет, показывается стандартный аватар. Сохранение профиля доступно и в этом случае.

Маршруты ниже требуют сессию Discord любого статуса роли. Запись также проверяет `Origin` сайта.

- `GET /api/v1/profiles/me` возвращает `profile`. До настройки значение равно `null`.
- `PUT /api/v1/profiles/me` принимает `{"minecraftUsername":"Example_123"}` и возвращает сохранённый `profile`. Повторный запрос возвращает уже созданный профиль.
- `GET /api/v1/profiles?q=example` возвращает до 20 элементов в массиве `profiles`. Сначала идут точные совпадения. `GET /api/v1/profiles/{discordId}` возвращает выбранный `profile` либо HTTP 404. У профиля есть поля `discordId`, `discordUsername` и `minecraftUsername`.
- `GET /api/v1/profiles/avatar?username=Example_123` возвращает PNG лица 8 × 8. Заголовок `X-Avatar-Fallback: true` отмечает стандартный аватар.

Проверки профилей используют тот же `PEPERATE_TEST_DATABASE_URL`. Запустите `go -C api test -count=1 ./internal/httpapi ./internal/skins`.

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
