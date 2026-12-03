# pkg/logger

Структурированный логгер на базе `log/slog` для Go-микросервисов SSO Easy.
Поддерживает propagation `trace-id` и `request-id` из контекста, а также
произвольных пользовательских ключей.

## Установка

Модуль версии v2:

```bash
go get github.com/ssoeasy-dev/pkg/logger/v2@latest
```

## Использование

```go
import "github.com/ssoeasy-dev/pkg/logger"

log := logger.NewLogger(logger.Development, "auth.svc")

log.Info(ctx, "User registered", map[string]any{"user_id": id})
log.Warn(ctx, "Retry attempt", map[string]any{"retry": 2})
log.Error(ctx, "DB error", map[string]any{"error": err})
log.Debug(ctx, "Token parsed", map[string]any{"claims": claims}) // только в Development
```

## API

```go
func NewLogger(env Environment, service string, opts ...LoggerOption) Logger

type Logger interface {
    Debug(ctx context.Context, msg string, fields map[string]any)
    Info(ctx context.Context, msg string, fields map[string]any)
    Warn(ctx context.Context, msg string, fields map[string]any)
    Error(ctx context.Context, msg string, fields map[string]any)
}
```

`NewLogger` возвращает интерфейс `Logger` — принимайте его в сигнатурах,
это упрощает мокирование в тестах:

```go
func NewServer(addr string, log logger.Logger) *Server { ... }
```

## Окружения

| Константа          | Вывод                  | Уровень | Формат |
| ------------------ | ---------------------- | ------- | ------ |
| `Production`       | `os.Stdout`            | Info    | JSON   |
| `Development`      | `os.Stdout`            | Debug   | text   |
| `Test`             | `io.Discard`           | Debug   | text   |
| *(неизвестное)*    | `os.Stdout`            | Info    | JSON   |

В `Production` вызовы `Debug` **молча игнорируются** (фильтр по уровню
в `slog.HandlerOptions`). В `Test` вывод по умолчанию идёт в `io.Discard`,
но переопределяется опцией `WithOutput` — это удобно для юнит-тестов.

## Опции

```go
// Куда писать. nil игнорируется.
func WithOutput(w io.Writer) LoggerOption

// Добавить свой контекстный ключ, чьё string-значение
// будет попадать в каждую запись. Дубликаты игнорируются.
func AddLogCtxValueOpt(key ContextKey) LoggerOption
```

Пример:

```go
const TenantIDKey logger.ContextKey = "tenant-id"

log := logger.NewLogger(
    logger.Production,
    "billing.svc",
    logger.AddLogCtxValueOpt(TenantIDKey),
)

ctx = context.WithValue(ctx, logger.TraceIDKey, "trace-abc")
ctx = context.WithValue(ctx, logger.RequestIDKey, "req-xyz")
ctx = context.WithValue(ctx, TenantIDKey, "acme")

log.Info(ctx, "invoice issued", map[string]any{"invoice_id": 42})
```

## Контекст

Стандартные ключи:

```go
logger.TraceIDKey   // logger.ContextKey("trace-id")
logger.RequestIDKey // logger.ContextKey("request-id")
```

Значение должно быть `string`; пустые строки и значения нестрокового
типа молча опускаются.

`nil`-контекст безопасен — внутри подменяется на `context.Background()`.

## Формат вывода

`Production` (JSON):

```json
{"time":"2025-01-01T12:00:00Z","level":"INFO","msg":"handled","service":"auth.svc","trace-id":"abc","request-id":"xyz","user_id":1}
```

`Development` (text, стандартный `slog`):

```
time=2025-01-01T12:00:00Z level=INFO msg=handled service=auth.svc trace-id=abc request-id=xyz user_id=1
```

Порядок атрибутов: `service`, затем сконфигурированные контекстные ключи
(по умолчанию `trace-id`, `request-id`), затем пользовательские поля
`fields` **в алфавитном порядке** — вывод детерминирован.

## Мокирование в тестах

`Logger` — интерфейс, мокируется без внешних зависимостей:

```go
type noopLogger struct{}

func (noopLogger) Debug(context.Context, string, map[string]any) {}
func (noopLogger) Info(context.Context, string, map[string]any)  {}
func (noopLogger) Warn(context.Context, string, map[string]any)  {}
func (noopLogger) Error(context.Context, string, map[string]any) {}

svc := NewService(noopLogger{})
```

Либо `testify/mock` по стандартной схеме. Для тестов, проверяющих
фактический вывод, используйте `WithOutput(&bytes.Buffer{})`.

## Лицензия

MIT — см. [LICENSE](../LICENSE).

## Контакты

- Email: morewiktor@yandex.ru
- Telegram: [@MoreWiktor](https://t.me/MoreWiktor)
- GitHub: [@MoreWiktor](https://github.com/MoreWiktor)
