# pkg/errors

Структурированные ошибки для Go-микросервисов SSO Easy. Разделяют
безопасное публичное сообщение и техническую цепочку для логов,
а также типизируют ошибки через sentinel-виды.

## Установка

```bash
go get github.com/ssoeasy-dev/pkg/errors@latest
```

## Модель

Каждая ошибка пакета описывается тремя компонентами:

| Поле     | Назначение                                                    |
| -------- | ------------------------------------------------------------- |
| `kind`   | sentinel для `errors.Is` (`ErrNotFound`, `ErrInternal`, ...)  |
| `public` | безопасное сообщение для клиента                              |
| `cause`  | вложенная ошибка, детали которой видны только в `Technical()` |

- `Error()` возвращает **только публичную цепочку** — безопасно отдавать клиенту.
- `Technical(err)` возвращает **полную цепочку** с деталями — только для логов.

## Быстрый старт

```go
import "github.com/ssoeasy-dev/pkg/errors"

// Создание leaf-ошибки: kind + публичное сообщение.
err := errors.New(errors.ErrNotFound, "user not found")

// Форматированный вариант.
err := errors.Newf(errors.ErrNotFound, "user %d not found", 42)

// Проверка вида.
if errors.Is(err, errors.ErrNotFound) {
    // ...
}

// Извлечение вида.
kind := errors.Kind(err) // errors.ErrNotFound

// Публичное сообщение — клиенту.
fmt.Println(errors.Public(err)) // "user 42 not found"

// Полная цепочка — в лог.
fmt.Println(errors.Technical(err)) // "user 42 not found"
```

## Sentinels

13 видов, покрывающих типовые сценарии сервиса.

```go
// Валидация и состояние
errors.ErrInvalidArgument
errors.ErrFailedPrecondition
errors.ErrAlreadyExists
errors.ErrNotFound
errors.ErrConflict

// Auth
errors.ErrUnauthenticated
errors.ErrPermissionDenied

// Инфраструктура
errors.ErrInternal
errors.ErrUnavailable
errors.ErrDeadlineExceeded
errors.ErrCanceled
errors.ErrTooManyRequests

// Fallback
errors.ErrUnknown
```

Все виды сравниваются через `errors.Is` / `errors.Kind`.

## Создание ошибок

### `New(kind error, public string) error`

Leaf-ошибка: вид + публичное сообщение. `cause` отсутствует.

```go
err := errors.New(errors.ErrNotFound, "user not found")
```

### `Newf(kind error, format string, args ...any) error`

Форматированный `New`.

### `NewCause(kind error, cause error, public string) error`

Leaf с причиной. Детали `cause` видны только в `Technical()`.

```go
dbErr := sql.ErrConnDone
err := errors.NewCause(errors.ErrUnavailable, dbErr, "failed to fetch user")

err.Error()           // "failed to fetch user"
errors.Technical(err) // "failed to fetch user: sql: connection is already closed"
```

### `NewCausef(kind error, cause error, format string, args ...any) error`

Форматированный `NewCause`.

### `Wrap(err error, public string) error`

Добавляет публичный контекст. Вид наследуется через цепочку.
`Wrap(nil, ...)` возвращает `nil`.

```go
err := errors.Wrap(errors.New(errors.ErrNotFound, "not found"), "get user")
err.Error() // "get user: not found"
```

### `Wrapf(err error, format string, args ...any) error`

Форматированный `Wrap`.

### `WrapKind(kind, err error, public string) error`

Добавляет контекст **и** переопределяет вид. `WrapKind(_, nil, ...)` → `nil`.

```go
err := errors.WrapKind(errors.ErrPermissionDenied,
    errors.New(errors.ErrInternal, "db error"),
    "not allowed")
errors.Kind(err) // errors.ErrPermissionDenied
```

### `WithKind(err error, kind error) error`

Меняет вид, сохраняя всю цепочку и публичное сообщение.

```go
err := errors.WithKind(errors.New(errors.ErrInternal, "safe msg"),
    errors.ErrInvalidArgument)
errors.Kind(err) // errors.ErrInvalidArgument
err.Error()      // "safe msg"
```

## Инспекция

### `Kind(err error) error`

Возвращает первый установленный вид в цепочке. `nil` → `ErrUnknown`.
Работает для `New`, `NewCause`, `Wrap`, `WrapKind`, `WithKind`,
а также для `fmt.Errorf("...: %w", err)` и `Wrap(sentinel, ...)`.

```go
errors.Kind(errors.Wrap(errors.New(errors.ErrNotFound, "x"), "y")) // ErrNotFound
errors.Kind(errors.Wrap(errors.ErrNotFound, "y"))                  // ErrNotFound
errors.Kind(fmt.Errorf("ctx: %w", errors.ErrCanceled))             // ErrCanceled
errors.Kind(errors.New("plain"))                                   // ErrUnknown
```

### `Public(err error) string`

Публичное сообщение. Для plain-ошибок → `ErrInternal.Error()`. `nil` → `""`.

### `Technical(err error) string`

Полная техническая строка для логов. Для plain-ошибок → `err.Error()`. `nil` → `""`.

### `Is(err, target error) bool`

Re-export `errors.Is`.

### `As(err error, target any) bool`

Re-export `errors.As`.

### `Unwrap(err error) error`

Re-export `errors.Unwrap`.

## Пример: полный цикл

```go
func (s *Service) GetUser(ctx context.Context, id int64) (*User, error) {
    u, err := s.repo.Find(ctx, id)
    if err != nil {
        if stderrors.Is(err, sql.ErrNoRows) {
            return nil, errors.Newf(errors.ErrNotFound, "user %d not found", id)
        }
        return nil, errors.NewCause(errors.ErrInternal, err, "failed to fetch user")
    }
    return u, nil
}

// На уровне handler:
if err := s.GetUser(ctx, id); err != nil {
    log.Error("get user failed",
        slog.String("kind", errors.Kind(err).Error()),
        slog.String("public", errors.Public(err)),
        slog.String("technical", errors.Technical(err)),
    )
    // клиенту — только Public
    http.Error(w, errors.Public(err), statusFromKind(errors.Kind(err)))
}
```

## Тесты

```bash
go test -race -count=1 ./...
```

## Лицензия

MIT — см. [LICENSE](../LICENSE).

## Контакты

- Email: [morewiktor@yandex.ru](mailto:morewiktor@yandex.ru)
- Telegram: [@MoreWiktor](https://t.me/MoreWiktor)
- GitHub: [@MoreWiktor](https://github.com/MoreWiktor)
