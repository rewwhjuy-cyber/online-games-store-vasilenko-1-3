# Реестр дефектов и исправлений

| Файл/функция | Риск/исходный недостаток | Исправление или контроль |
|---|---|---|
| `internal/config/config.go:Load` | Предсказуемый JWT secret по умолчанию | Обязательный `JWT_SECRET`, минимум 32 байта; ошибка при запуске |
| `internal/httpapi/server.go:decode` | Неправильный JSON/лишние значения | Ограничение тела 1 MiB, `DisallowUnknownFields`, ровно одно JSON-значение |
| `internal/httpapi/server.go:cart` | Ошибка области видимости суммы | Явное накопление `total`, проверка переполнения |
| `internal/httpapi/server.go:createOrder` | Риск oversell при конкуренции | PostgreSQL transaction, `FOR UPDATE`, условное списание `stock >= quantity`; порядок блокировок по `g.id` |
| `internal/httpapi/server.go:auth` | JWT с устаревшей ролью | Текущая роль каждый запрос читается из PostgreSQL |
| `internal/httpapi/server.go:listOrders` | Нет поиска и whitelist сортировки заказов | Добавлены фильтр `status`, поиск по ID/названию игры и `safeOrderSort` |
| `internal/httpapi/server.go:getOrder` | Не проверялась ошибка итерации строк | Добавлена проверка `rows.Err()` |
| `internal/httpapi/server.go:audit` | Не проверялась ошибка итерации строк | Добавлена проверка `rows.Err()` |
| `internal/httpapi/server.go:changeOrderStatus` | Риск повторного возврата остатка | Статус блокируется `FOR UPDATE`; переход проверяет конечный автомат; повторная отмена отклоняется |

## Примеры до/после

### JWT secret

До: `env("JWT_SECRET", "development-only-change-this-secret-32chars")`.

После: `JWT_SECRET` читается без значения по умолчанию; отсутствие или длина менее 32 байт возвращает понятную ошибку конфигурации.

### Сортировка заказов

До: сортировка была фиксирована только по времени создания.

После: `safeOrderSort` допускает только `oldest`, `total_asc`, `total_desc`, `status`; любые другие значения используют `o.created_at DESC`. Пользовательский текст не попадает в SQL.

### Проверка чтения строк

До: после `for rows.Next()` в нескольких обработчиках не проверялся `rows.Err()`.

После: ошибка итерации приводит к HTTP 500, а не к частичному успешному JSON-ответу.
