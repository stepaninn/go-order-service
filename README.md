# Сервис заказов на Go

Сервис принимает заказы через REST, считает общую стоимость и хранит историю статусов в PostgreSQL. Получить заказ и его историю можно через REST или gRPC. Формирование чеков имитирует пул воркеров

Я начал этот проект на курсе по Go. После курса добавил фильтрацию по статусу и дате создания, сделал курсорную пагинацию и устранил N+1 при загрузке заказов. Раньше для 20 заказов сервис выполнял 41 `SELECT`, сейчас хватает трёх

**Стек** · Go, Chi, gRPC, Protobuf, PostgreSQL 16, sqlx, pgx, Goose, JWT, Docker Compose, GitHub Actions

[Быстрый запуск](#быстрый-запуск) · [REST API](docs/api.md#rest-api) · [gRPC](docs/api.md#grpc) · [Архитектура](#архитектура) · [Разработка и тесты](docs/development.md)

## Быстрый запуск

Для запуска нужны Docker с Compose v2, Go 1.22+ и OpenSSL. По умолчанию сервис и база занимают порты `8080`, `9090` и `5432`. Для запросов к REST API понадобятся curl и jq. Команды выполняются из корня проекта

При первом запуске создайте `.env`, сгенерируйте ключ JWT и bcrypt-хеш пароля. В примерах используются логин `student` и учебный пароль `demo-pass`

```bash
cp -n .env.example .env
openssl rand -base64 32
printf '%s' 'demo-pass' | go run ./cmd/hash-password
```

В `.env` задайте `POSTGRES_PASSWORD`, скопируйте ключ в `JWT_SECRET`, а хеш в `AUTH_PASSWORD_HASH`. Хеш заключите в одинарные кавычки, чтобы сохранить символы `$`

```bash
docker compose config --quiet
docker compose up --build -d --wait
docker compose ps -a
curl -fsS http://localhost:8080/health
```

Compose запускает PostgreSQL 16, ждёт готовности базы и применяет миграции через Goose. После успешного завершения `migrate` с кодом `0` запускается `app`. `GET /health` возвращает `{"status":"ok"}`. Этот запрос проверяет только HTTP-сервер

[Swagger UI](http://localhost:8080/swagger/index.html) · [Спецификация JSON](http://localhost:8080/swagger/doc.json)

## Первый заказ

Получим JWT и создадим заказ на две клавиатуры по 500

```bash
TOKEN=$(curl -fsS http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"login":"student","password":"demo-pass"}' | jq -r '.access_token')

ORDERS=http://localhost:8080/api/v1/orders
ORDER=$(curl -fsS "$ORDERS" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":500}]}')

echo "$ORDER" | jq .
ID=$(echo "$ORDER" | jq -r '.id')
```

В ответе придёт заказ со статусом `new` и суммой `1000`. По его ID можно получить тот же заказ через gRPC

```bash
go run ./cmd/grpc-client -id "$ID"
```

[Смена статуса и история](docs/api.md#создание-заказа-и-смена-статуса) · [Фильтры и пагинация](docs/api.md#фильтры-и-пагинация)

## Архитектура

REST и gRPC используют один `OrderService`. При создании заказа сервис сохраняет заказ, позиции и первый статус в одной транзакции. После успешного `Commit` передаёт заказ в очередь чеков

```mermaid
flowchart LR
    REST[REST] --> HTTP[Chi]
    HTTP -->|Вход и проверка токена| JWT[JWT Manager]
    HTTP -->|Заказы| S[OrderService]
    RPC[gRPC] -->|Заказ и история| S
    S --> R[OrderRepository]
    R --> DB[(PostgreSQL)]
    S -->|После создания заказа| Q[Очередь чеков]
    Q --> W[Воркеры]
```

[Структура проекта](docs/architecture.md#структура-проекта) · [Схема базы данных](docs/architecture.md#хранение-данных) · [Очередь чеков](docs/architecture.md#очередь-чеков)

## Как я оптимизировал список заказов

**N+1**. Раньше для каждого заказа я отдельно запрашивал позиции и историю. Теперь собираю ID заказов на странице и загружаю все позиции одним запросом, а всю историю ещё одним. Число `SELECT` проверяю в [интеграционном тесте](internal/postgres/list_orders_test.go) через трассировку pgx

**Курсорная пагинация**. Сортирую заказы по времени создания и ID от новых к старым. Если несколько заказов созданы в один момент, по ID определяю, с какого заказа продолжить выборку

[Как устроены запросы](docs/architecture.md#как-я-устранил-n1) · [Как работает курсор](docs/architecture.md#как-работает-курсор)

## Ограничения

- Очередь чеков хранится в памяти. При аварийном завершении процесса необработанные задачи теряются. Автоматического повтора нет
- Каждая страница отражает состояние базы на момент запроса. Если статус заказа изменился, он может попасть в выборку по фильтру или выпасть из неё
- JWT защищает только HTTP-маршруты заказов. У единственной учётной записи есть доступ ко всем заказам. Локальный gRPC работает без JWT и TLS

## Тесты

```bash
go test -race ./...
```

Без `TEST_DATABASE_URL` тесты PostgreSQL пропускаются. В [GitHub Actions](.github/workflows/ci.yaml) они запускаются на отдельной базе PostgreSQL 16

[Локальный запуск и миграции](docs/development.md#локальный-запуск-и-миграции) · [Интеграционные тесты](docs/development.md#интеграционные-тесты-postgresql)
