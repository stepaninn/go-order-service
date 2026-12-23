# Сервис заказов на Go

Сервис принимает заказы через REST, рассчитывает стоимость и сохраняет каждое изменение статуса. Получить заказ и его историю можно через REST или gRPC

В версии `current-control` заказы хранились в памяти процесса. В итоговой версии я перенёс данные в PostgreSQL, объединил связанные записи в транзакции и вынес формирование чеков в пул воркеров. Для запуска приложения вместе с базой и миграциями добавил Docker Compose

## Быстрый запуск

Для запуска нужны Docker с Compose v2 и свободные порты `5432`, `8080` и `9090`. Для примеров понадобятся Go 1.22+, OpenSSL, curl и jq. Команды выполняются из корня проекта.

При первом запуске создайте `.env`, сгенерируйте ключ JWT и bcrypt-хеш пароля. В примерах используются логин `student` и учебный пароль `demo-pass`.

```bash
cp -n .env.example .env
openssl rand -base64 32
printf '%s' 'demo-pass' | go run ./cmd/hash-password
```

В `.env` задайте `POSTGRES_PASSWORD`, скопируйте ключ в `JWT_SECRET`, а хеш в `AUTH_PASSWORD_HASH`. Хеш заключите в одинарные кавычки, чтобы сохранить символы `$`.

```bash
docker compose config --quiet
docker compose up --build -d --wait
docker compose ps -a
curl -fsS http://localhost:8080/health
```

Compose запускает PostgreSQL 16, ждёт готовности базы и применяет миграции через Goose. После успешного завершения `migrate` с кодом `0` запускается `app`. Когда приложение готово, `GET /health` возвращает `{"status":"ok"}`

[Swagger UI](http://localhost:8080/swagger/index.html) · [Спецификация JSON](http://localhost:8080/swagger/doc.json)

## Локальный запуск и миграции

Для запуска приложения на хосте нужны Go 1.22 или новее и тот же `.env`. В этом варианте в Docker работают только база и миграции. Если контейнер `app` уже запущен, сначала остановите его командой `docker compose stop app`

```bash
docker compose up -d --wait db
docker compose run --rm --build migrate
go mod download
go run ./cmd/api
```

Команда `docker compose run --rm --build migrate` применяет все новые миграции из [migrations](migrations/). Для проверки отката на отдельной учебной базе остановите приложение и выполните команды по порядку

```bash
docker compose run --rm --entrypoint sh migrate -c 'goose -dir /migrations postgres "$DATABASE_URL" status'
docker compose run --rm --entrypoint sh migrate -c 'goose -dir /migrations postgres "$DATABASE_URL" down'
docker compose run --rm migrate
```

`down` откатывает одну последнюю миграцию. Откат первой миграции удаляет таблицы вместе с данными

## REST API

| Метод | Путь | Назначение | Доступ | Успех |
| --- | --- | --- | --- | --- |
| `GET` | `/health` | Проверка доступности | Публичный | `200` |
| `GET` | `/swagger/*` | Swagger UI и спецификация | Публичный | `200` |
| `POST` | `/api/v1/auth/login` | Получение токена | Публичный | `200` |
| `POST` | `/api/v1/orders` | Создание заказа | JWT | `201` |
| `GET` | `/api/v1/orders` | Список заказов | JWT | `200` |
| `GET` | `/api/v1/orders/{id}` | Получение заказа по ID | JWT | `200` |
| `PATCH` | `/api/v1/orders/{id}/status` | Изменение статуса | JWT | `200` |
| `GET` | `/api/v1/orders/{id}/history` | История статусов | JWT | `200` |

### JWT

`POST /api/v1/auth/login` принимает логин и пароль и возвращает JWT. По умолчанию токен действует 15 минут

```bash
TOKEN=$(curl -fsS http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"login":"student","password":"demo-pass"}' | jq -r '.access_token')
```

Без токена API вернёт `401`, с действующим токеном: список заказов

```bash
curl -i http://localhost:8080/api/v1/orders
curl -i http://localhost:8080/api/v1/orders -H "Authorization: Bearer $TOKEN"
```

В [Swagger UI](http://localhost:8080/swagger/index.html) выполните `POST /api/v1/auth/login`, скопируйте `access_token` и введите в **Authorize** значение `Bearer <токен>` вместе с префиксом

### Создание заказа и смена статуса

Цена задаётся целым числом в минимальных денежных единицах. В примере заказ состоит из двух клавиатур по 500 каждая

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/orders \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":500}]}'
```

Сервер присвоит заказу положительный целочисленный ID и вернёт заказ с итоговой стоимостью `1000`, статусом `new` и временем создания

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/orders/1

curl -fsS -H "Authorization: Bearer $TOKEN" -X PATCH http://localhost:8080/api/v1/orders/1/status \
  -H 'Content-Type: application/json' \
  -d '{"status":"processing"}'

curl -fsS -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/orders/1/history
```

История содержит начальный статус и все последующие изменения. Записи возвращаются от ранних к поздним с полями `status` и `changed_at`. Список заказов также отсортирован от ранних к поздним и возвращает `[]`, если заказов ещё нет

### Правила для заказов

Заказ должен содержать хотя бы один товар. Название товара должно содержать хотя бы один непробельный символ. Количество и цена должны быть положительными. Сумма произведений цены на количество по всем позициям должна помещаться в `int64`

| Текущий статус | Допустимые переходы |
| --- | --- |
| `new` | `processing`, `cancelled` |
| `processing` | `completed`, `cancelled` |
| `completed`, `cancelled` | Конечные статусы |

При успешном переходе API возвращает обновлённый заказ и сохраняет изменение в истории. Повторная установка текущего статуса возвращает `409 Conflict`

### Ошибки API

Обработчики входа и заказов возвращают ошибки с текстом в поле `error` и кодом в поле `code`

```json
{
  "error": "status transition is not allowed",
  "code": "INVALID_STATUS_TRANSITION"
}
```

| HTTP-код | Поле `code` | Причина |
| --- | --- | --- |
| `400` | `INVALID_JSON` | Некорректный JSON, неизвестные поля или несколько JSON-значений в теле запроса |
| `400` | `INVALID_ID` | Некорректный идентификатор |
| `400` | `INVALID_ORDER` | Заказ не прошёл валидацию |
| `400` | `INVALID_STATUS` | Неизвестный или пустой статус |
| `401` | `INVALID_CREDENTIALS` | Неверный логин или пароль |
| `401` | `UNAUTHORIZED` | Токен отсутствует, повреждён или просрочен либо неверна схема авторизации |
| `404` | `ORDER_NOT_FOUND` | Заказ не найден |
| `409` | `INVALID_STATUS_TRANSITION` | Переход статуса запрещён |
| `500` | `INTERNAL_ERROR` | Внутренняя ошибка |
| `503` | `OPERATION_TIMEOUT` | Истекло время выполнения операции |

## gRPC

Контракт [orders.v1.OrderService](proto/orders/v1/orders.proto) содержит два метода. `GetOrder` возвращает заказ с позициями, `GetOrderHistory` возвращает историю статусов. Оба метода принимают ID заказа

Для проверки нужен Go 1.22 или новее. После выполнения примера с REST передайте клиенту ID созданного заказа

```bash
go run ./cmd/grpc-client -id 1
go run ./cmd/grpc-client -id 1 -history
```

У заказа из примера сумма равна `1000`, текущий статус соответствует `processing`, а история содержит два события в порядке `new → processing`. Клиент выводит ответ в формате ProtoJSON, поэтому значения `int64` отображаются в кавычках

По умолчанию клиент подключается к `localhost:9090` и ждёт ответ до трёх секунд. Адрес можно изменить флагом `-address`. Для неположительного ID сервер возвращает `InvalidArgument`, для отсутствующего заказа: `NotFound`

При запуске через Compose сохранность данных можно проверить после перезапуска приложения

```bash
docker compose restart app
docker compose up -d --wait --no-deps app
curl -fsS -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/orders/1
go run ./cmd/grpc-client -id 1 -history
```

### Генерация кода

[Сгенерированные файлы](gen/orders/v1/) хранятся в репозитории. После изменения контракта для повторной генерации нужны `protoc` и два плагина:

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.2
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
export PATH="$PATH:$(go env GOPATH)/bin"

protoc -I proto \
  --go_out=. --go_opt=module=example.com/order-service \
  --go-grpc_out=. --go-grpc_opt=module=example.com/order-service \
  proto/orders/v1/orders.proto
```

После изменения аннотаций HTTP-обработчиков команда `go generate .` обновляет [Swagger](docs/)

## Логи и остановка

HTTP-сервер добавляет к запросу `X-Request-ID` и записывает его в JSON-лог вместе с методом, путём, статусом ответа и временем обработки. Запись `receipt created` содержит ID заказа и номер воркера

```bash
docker compose logs app
```

Команда `docker compose down` останавливает окружение и сохраняет данные в томе `postgres_data`. При локальном запуске приложение можно остановить сочетанием `Ctrl+C`

## Архитектура

В [cmd/api](cmd/api/main.go) HTTP и gRPC серверы получают один экземпляр `OrderService`. Оба обработчика передают контекст запроса до репозитория, где на операции с базой дополнительно действует `DB_QUERY_TIMEOUT`

| Пакет | Задача |
| --- | --- |
| [handler](internal/handler/) | Маршрутизация Chi, разбор JSON, HTTP-ответы, идентификаторы запросов и обработка паник |
| [auth](internal/auth/) | Выпуск и проверка JWT с подписью HS256, проверка издателя и срока действия |
| [grpcapi](internal/grpcapi/) | Обработка RPC, преобразование моделей в Protobuf и ошибок в коды gRPC |
| [service](internal/service/) | Валидация, расчёт стоимости, проверка переходов статуса и постановка заказов в очередь |
| [order](internal/order/) | Модели заказа, предметные ошибки и интерфейс репозитория |
| [postgres](internal/postgres/) | SQL-запросы, транзакции и пул соединений |
| [pool](internal/pool/) | Очередь чеков и управление воркерами |
| [config](internal/config/) | Загрузка и проверка настроек |

### Хранение данных

| Таблица | Данные |
| --- | --- |
| `orders` | ID заказа, сумма, текущий статус и время создания |
| `items` | Название, количество и цена каждой позиции |
| `history` | Статус и время перехода для каждого события |

Поля `items.order_id` и `history.order_id` ссылаются на `orders.id`. Для выборки позиций и истории по заказу созданы индексы `(order_id, id)` и `(order_id, changed_at, id)`

При создании заказа репозиторий в одной транзакции записывает заказ, все позиции и первое событие `new`. При смене статуса обновление заказа и запись в историю также проходят в одной транзакции. Если запись истории завершается ошибкой, PostgreSQL откатывает изменения при вызове `Rollback`

При одновременных запросах на смену статуса условие `WHERE id = $2 AND status = $3` проверяет, что статус остался прежним. Если другой запрос уже изменил его, повторное обновление не затронет ни одной строки и API вернёт `409 Conflict`

### Очередь чеков

После успешного `Commit` сервис передаёт заказ в канал. По умолчанию четыре воркера обрабатывают заказы параллельно, ещё 32 заказа могут ждать в очереди. Воркеры имитируют формирование чека и записывают результат в JSON-лог с полями `worker_id` и `order_id`

Если очередь заполнена, `Submit` ждёт свободного места вместе с HTTP-запросом. После постановки заказа в очередь клиент получает ответ, даже если чек ещё не готов. Если запрос отменён до постановки в очередь, заказ остаётся в базе, а ошибка попадает в лог

### Остановка приложения

При `SIGINT` или `SIGTERM` HTTP и gRPC параллельно прекращают приём запросов и ждут завершения активных вызовов. Затем пул закрывает приём задач и обрабатывает остаток очереди. Перед выходом приложение закрывает соединения с PostgreSQL

На остановку серверов и обработку очереди выделен общий `SHUTDOWN_TIMEOUT`. При его истечении приложение принудительно закрывает активные соединения серверов и отменяет контекст незавершённых воркеров

## Конфигурация

Значения из [.env.example](.env.example) рассчитаны на локальный запуск. В Compose приложение обращается к PostgreSQL по адресу `db:5432`, а порты на хосте настраиваются отдельно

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

## Ограничения

Очередь чеков хранится в памяти. При аварийном завершении процесса необработанные задачи теряются, автоматического повтора нет. Список заказов возвращается целиком без пагинации. JWT защищает только HTTP-маршруты заказов. У учебной учётной записи есть доступ ко всем заказам. Ролей, регистрации и обновления токенов нет. Локальный gRPC работает без JWT и TLS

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

- `TestOrderAfterReconnect` закрывает пул соединений и через новый пул сверяет заказ, позиции, сумму, время создания, статус и историю
- `TestCreateOrderRollback` вызывает ошибку записи истории и проверяет, что все три таблицы остались пустыми
- `TestUpdateStatusRollback` вызывает ту же ошибку при смене статуса и сверяет заказ и историю с состоянием до операции
- `TestOrderConcurrentUpdateStatus` запускает восемь одновременных переходов из `new` в `processing`. Должен пройти один переход с одной новой записью истории
- `TestOrderCancelled` проверяет, что при отменённом контексте заказ не записывается
- `TestMigrationsDownUp` откатывает последнюю миграцию, проверяет удаление четырёх ограничений, повторно применяет миграцию и проверяет восстановление ограничений и создание заказа
