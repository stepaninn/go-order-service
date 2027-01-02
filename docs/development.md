# Разработка и тестирование

[README](../README.md) · [Конфигурация](#конфигурация) · [Миграции](#локальный-запуск-и-миграции) · [Тесты](#тесты) · [CI](#ci)

Все команды выполняются из корня проекта. Для локального запуска подготовьте `.env` по [инструкции](../README.md#быстрый-запуск)

## Локальный запуск и миграции

Для запуска приложения на хосте нужны Go 1.22 или новее и тот же `.env`. В этом варианте в Docker работают только база и миграции. Если контейнер `app` уже запущен, сначала остановите его командой `docker compose stop app`

```bash
docker compose up -d --wait db
docker compose run --rm --build migrate
go mod download
go run ./cmd/api
```

Команда `docker compose run --rm --build migrate` применяет все новые миграции из [migrations](../migrations/). Для проверки отката на отдельной учебной базе остановите приложение и выполните команды по порядку

```bash
docker compose run --rm --entrypoint sh migrate -c 'goose -dir /migrations postgres "$DATABASE_URL" status'
docker compose run --rm --entrypoint sh migrate -c 'goose -dir /migrations postgres "$DATABASE_URL" down'
docker compose run --rm migrate
```

`down` откатывает одну последнюю миграцию. Откат первой миграции удаляет таблицы вместе с данными

## Конфигурация

Значения из [.env.example](../.env.example) рассчитаны на локальный запуск. В Compose приложение обращается к PostgreSQL по адресу `db:5432`, а порты на хосте настраиваются отдельно

| Переменные | Значения в примере | Назначение |
| --- | --- | --- |
| `POSTGRES_DB`, `POSTGRES_USER` | `orders`, `orders` | Имя базы и пользователь |
| `POSTGRES_PASSWORD` | Задаётся в `.env` | Пароль пользователя PostgreSQL |
| `POSTGRES_PORT` | `5432` | Порт базы на хосте |
| `DATABASE_URL` | Собирается из `POSTGRES_*` | Строка подключения приложения к базе |
| `HTTP_PORT`, `GRPC_PORT` | `8080`, `9090` | Порты API на хосте |
| `HTTP_ADDR`, `GRPC_ADDR` | `localhost:8080`, `localhost:9090` | Адреса серверов при запуске через Go |
| `DB_MAX_CONNS`, `DB_MAX_IDLE_CONNS` | `10`, `5` | Лимиты открытых и простаивающих соединений |
| `DB_MAX_CONN_LIFETIME` | `30m` | Срок жизни соединения |
| `DB_QUERY_TIMEOUT`, `DB_PING_TIMEOUT` | `3s`, `5s` | Таймауты операций и проверки базы при запуске |
| `JWT_SECRET` | Задаётся в `.env` | Секрет HS256, минимум 32 байта |
| `JWT_TTL` | `15m` | Срок действия JWT |
| `AUTH_LOGIN` | `student` | Логин учебного пользователя |
| `AUTH_PASSWORD_HASH` | Задаётся в `.env` | Bcrypt-хеш пароля для входа в API |
| `WORKER_COUNT`, `WORKER_QUEUE_SIZE` | `4`, `32` | Число воркеров и размер очереди |
| `WORKER_TASK_DELAY` | `200ms` | Задержка при формировании чека |
| `SHUTDOWN_TIMEOUT` | `10s` | Общий таймаут остановки |

## Генерация кода

[Сгенерированные файлы](../gen/orders/v1/) хранятся в репозитории. После изменения контракта для повторной генерации нужны `protoc` и два плагина

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.2
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
export PATH="$PATH:$(go env GOPATH)/bin"

protoc -I proto \
  --go_out=. --go_opt=module=example.com/order-service \
  --go-grpc_out=. --go-grpc_opt=module=example.com/order-service \
  proto/orders/v1/orders.proto
```

После изменения аннотаций HTTP-обработчиков команда `go generate .` обновляет [Swagger](../gen/swagger/swagger.yaml)

## Логи и остановка

HTTP-сервер добавляет к запросу `X-Request-ID` и записывает его в JSON-лог вместе с методом, путём, статусом ответа и временем обработки. Запись `receipt created` содержит ID заказа и номер воркера

```bash
docker compose logs app
```

Команда `docker compose down` останавливает окружение и сохраняет данные в томе `postgres_data`. При локальном запуске приложение можно остановить сочетанием `Ctrl+C`

## Тесты

Без `TEST_DATABASE_URL` выполняются тесты бизнес-логики, HTTP, gRPC, пула воркеров и остановки приложения. Тесты gRPC используют `bufconn` и проверяют оба метода через сгенерированный клиент. Тесты PostgreSQL без отдельной базы пропускаются

```bash
go test ./...
go test -race ./...
go test ./internal/service/... -cover
go vet ./...
go build ./...
```

### Интеграционные тесты PostgreSQL

Для тестов нужна отдельная база `orders_test`. Создайте её один раз в контейнере PostgreSQL из Docker Compose. Пример использует пользователя `orders` и порт `5432` из `.env.example`

```bash
docker compose up -d --wait db
docker compose exec db createdb -U orders orders_test
```

Для запуска тестов подставьте вместо `PASSWORD` значение `POSTGRES_PASSWORD` из `.env`

```bash
TEST_DATABASE_URL='postgres://orders:PASSWORD@localhost:5432/orders_test?sslmode=disable' \
  go test -count=1 -race -v ./internal/postgres
```

Каждый тест создаёт свою схему, применяет миграции через Goose и удаляет схему при завершении. База `orders_test` остаётся для следующих запусков. Флаг `-count=1` отключает кеширование результатов

В [тестах репозитория](../internal/postgres/order_test.go) проверяю сохранность заказов после переподключения, откат транзакций, отмену запроса и откат последней миграции с повторным применением

В `TestOrderConcurrentUpdateStatus` восемь горутин одновременно переводят один заказ из `new` в `processing`. Успешно пройти должен только один переход. В истории должны остаться две записи

В [тестах списка заказов](../internal/postgres/list_orders_test.go) проверяю число запросов, порядок заказов с одинаковым временем создания и переход на следующую страницу после удаления граничного заказа. Отдельно проверяю [фильтры вместе с курсором](../internal/postgres/list_orders_filters_test.go)

## CI

При каждом push в `main` и pull request в эту ветку [GitHub Actions](../.github/workflows/ci.yaml) поднимает PostgreSQL 16, проверяет форматирование, запускает `go vet` и тесты с `-race`, выводит покрытие и собирает проект. Затем Docker собирает образы приложения и миграций
