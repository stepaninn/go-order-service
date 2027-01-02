# API заказов

[README](../README.md) · [REST API](#rest-api) · [Фильтры и пагинация](#фильтры-и-пагинация) · [Ошибки](#ошибки-api) · [gRPC](#grpc)

Запустите сервис по [инструкции](../README.md#быстрый-запуск). Выполняйте команды из корня проекта в одном терминале, чтобы сохранить `TOKEN`, `ORDERS` и `ID` для следующих запросов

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

Первый запрос вернёт `401`. Второй покажет первую страницу заказов

```bash
curl -i http://localhost:8080/api/v1/orders
curl -i http://localhost:8080/api/v1/orders -H "Authorization: Bearer $TOKEN"
```

В [Swagger UI](http://localhost:8080/swagger/index.html) выполните `POST /api/v1/auth/login`, скопируйте `access_token` и введите в **Authorize** значение `Bearer <токен>` вместе с префиксом

### Создание заказа и смена статуса

Цена задаётся целым числом в минимальных денежных единицах. Создадим заказ на две клавиатуры по 500 и сохраним его ID для следующих запросов

```bash
ORDERS=http://localhost:8080/api/v1/orders
ORDER=$(curl -fsS "$ORDERS" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":500}]}')

echo "$ORDER" | jq .
ID=$(echo "$ORDER" | jq -r '.id')
```

Сервис сам посчитает сумму `1000` и присвоит заказу статус `new`. Переведём заказ в обработку и запросим историю

```bash
curl -fsS "$ORDERS/$ID" -H "Authorization: Bearer $TOKEN"

curl -fsS -X PATCH "$ORDERS/$ID/status" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"status":"processing"}'

curl -fsS "$ORDERS/$ID/history" -H "Authorization: Bearer $TOKEN"
```

В истории будет две записи. Сначала `new`, затем `processing`. У каждой записи есть время изменения `changed_at`

### Фильтры и пагинация

`GET /api/v1/orders` возвращает сначала новые заказы. Если время создания совпадает, первым идёт заказ с большим ID

| Параметр | Что задаёт |
| --- | --- |
| `limit` | Размер страницы от 1 до 100 заказов. По умолчанию 20 |
| `status` | Текущий статус заказа — `new`, `processing`, `completed` или `cancelled` |
| `created_from` | Начало периода включительно, в формате RFC 3339 |
| `created_to` | Конец периода без включения границы, в формате RFC 3339 |
| `cursor` | Значение `next_cursor` из предыдущего ответа |

Все параметры необязательны. Каждый можно передать один раз. Фильтры работают вместе. Если указаны обе даты, `created_from` должна быть раньше `created_to`

Например, так можно получить заказы за январь 2026 года, которые сейчас в обработке

```bash
curl -fsSG "$ORDERS" -H "Authorization: Bearer $TOKEN" \
  --data-urlencode 'status=processing' \
  --data-urlencode 'created_from=2026-01-01T00:00:00Z' \
  --data-urlencode 'created_to=2026-02-01T00:00:00Z'
```

Если подходящих заказов нет, ответ выглядит так

```json
{
  "orders": [],
  "next_cursor": null,
  "has_more": false
}
```

Чтобы увидеть переход между страницами, создайте хотя бы два заказа. Запросим по одному заказу за раз

```bash
PAGE=$(curl -fsS "$ORDERS?limit=1" -H "Authorization: Bearer $TOKEN")
echo "$PAGE" | jq .

if echo "$PAGE" | jq -e '.has_more' >/dev/null; then
  CURSOR=$(echo "$PAGE" | jq -r '.next_cursor')
  curl -fsSG "$ORDERS" -H "Authorization: Bearer $TOKEN" \
    --data-urlencode 'limit=1' \
    --data-urlencode "cursor=$CURSOR"
fi
```

Пока `has_more` равен `true`, передавайте `next_cursor` в следующий запрос без изменений. Размер страницы можно менять. Если хотите поменять фильтры, начните с первой страницы без курсора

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
| `400` | `INVALID_LIMIT` | Размер страницы вне диапазона 1–100 или параметр указан неверно |
| `400` | `INVALID_FILTER` | Некорректный статус или период создания |
| `400` | `INVALID_CURSOR` | Некорректный курсор или фильтры отличаются от предыдущего запроса |
| `401` | `INVALID_CREDENTIALS` | Неверный логин или пароль |
| `401` | `UNAUTHORIZED` | Токен отсутствует, повреждён или просрочен либо неверна схема авторизации |
| `404` | `ORDER_NOT_FOUND` | Заказ не найден |
| `409` | `INVALID_STATUS_TRANSITION` | Переход статуса запрещён |
| `500` | `INTERNAL_ERROR` | Внутренняя ошибка |
| `503` | `OPERATION_TIMEOUT` | Истекло время выполнения операции |

## gRPC

Контракт [orders.v1.OrderService](../proto/orders/v1/orders.proto) содержит два метода. `GetOrder` возвращает заказ с позициями, `GetOrderHistory` возвращает историю статусов. Оба метода принимают ID заказа

В примере используется `ID` из запроса на создание заказа. Клиент подключается к локальному gRPC-серверу без JWT и TLS

```bash
go run ./cmd/grpc-client -id "$ID"
go run ./cmd/grpc-client -id "$ID" -history
```

У заказа из примера сумма равна `1000`, текущий статус соответствует `processing`, а история содержит два события в порядке `new → processing`. Клиент выводит ответ в формате ProtoJSON, поэтому значения `int64` отображаются в кавычках

По умолчанию клиент подключается к `localhost:9090` и ждёт ответ до трёх секунд. Адрес можно изменить флагом `-address`. Для неположительного ID сервер возвращает `InvalidArgument`, для отсутствующего заказа — `NotFound`

При запуске через Compose сохранность данных можно проверить после перезапуска приложения

```bash
docker compose restart app
docker compose up -d --wait --no-deps app
curl -fsS -H "Authorization: Bearer $TOKEN" "$ORDERS/$ID"
go run ./cmd/grpc-client -id "$ID" -history
```
