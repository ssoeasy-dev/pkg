# pkg/http — общий HTTP-кит

Модуль `github.com/ssoeasy-dev/pkg/http` — единый набор для HTTP-слоя сервисов
(`order.api`, `ar.api`, `admin.api` и др.): маппинг ошибок `errors/v2` в
HTTP-статусы, JSON-конверты ответов, middleware, раздача встраиваемой статики,
cookie/CSRF.

Требования: Go 1.26.11, [`pkg/errors/v2`](../errors), [`pkg/logger/v2`](../logger).
См. ADR 0002, п. 11 «Общий HTTP-кит».

## Установка

```
go get github.com/ssoeasy-dev/pkg/http@v0.1.0
```

Внутри монорепозитория `sso/pkg` модули связаны через `replace` (как в
`pkg/grpc`):

```
replace github.com/ssoeasy-dev/pkg/errors/v2 => ../errors
replace github.com/ssoeasy-dev/pkg/logger/v2 => ../logger
```

## Ошибки: `StatusFromError` и `MapStatusCodeToError`

Публичный текст ошибки — `errors.Public(err)` / `err.Error()`; техническая
цепочка (`errors.Technical(err)`) в тело ответа не попадает никогда — только в
лог.

### `StatusFromError(err error) int`

| Kind (`errors/v2`) | HTTP-статус |
|---|---|
| `ErrInvalidArgument` | 400 |
| `ErrUnauthenticated` | 401 |
| `ErrPermissionDenied` | 403 |
| `ErrNotFound` | 404 |
| `ErrAlreadyExists` | 409 |
| `ErrConflict` | 409 |
| `ErrFailedPrecondition` | 422 |
| `ErrTooManyRequests` | 429 |
| `ErrCanceled` | 499 (client closed request) |
| `ErrInternal` | 500 |
| `ErrUnknown` | 500 |
| `ErrUnavailable` | 503 |
| `ErrDeadlineExceeded` | 504 |

- `nil` → 200 (успех; `WriteError` при `nil` не вызывается, но если это
  произошло — отвечает 500 с `ErrInternal` и пишет запись в лог).
- plain-ошибка без `Kind` (в т.ч. `fmt.Errorf` без `%w` на sentinel) → 500.
- `Kind` ищется по всей цепочке (`errors.Kind`), `errors.Is`/`As` работают.

### `MapStatusCodeToError(status int) error`

Обратный маппинг (сигнатура сохранена с v1):

| HTTP | `errors/v2` sentinel |
|---|---|
| 400 | `ErrInvalidArgument` |
| 401 | `ErrUnauthenticated` |
| 403 | `ErrPermissionDenied` |
| 404 | `ErrNotFound` |
| 409 | `ErrConflict` |
| 410 | `ErrNotFound` |
| 422 | `ErrFailedPrecondition` |
| 429 | `ErrTooManyRequests` |
| 499 | `ErrCanceled` |
| 500 | `ErrInternal` |
| 502 | `ErrUnavailable` |
| 503 | `ErrUnavailable` |
| 504 | `ErrDeadlineExceeded` |
| прочие | `ErrUnknown` |

В `errors/v2` нет `ErrGone`/`ErrBadGateway`/`ErrGatewayTimeout`, поэтому взяты
семантически ближайшие виды: 410 → `ErrNotFound` (ресурс больше не существует),
422 → `ErrFailedPrecondition`, 499 → `ErrCanceled`, 502 → `ErrUnavailable`
(шлюз не получил валидный ответ), 504 → `ErrDeadlineExceeded`.

## Ответы: `WriteJSON` и `WriteError`

Единые JSON-конверты:

```json
{"data": ...}
{"errors": ["..."]}
```

### `WriteJSON(w http.ResponseWriter, status int, v any)`

- `Content-Type: application/json`, указанный статус (`0` → 200), тело
  `{"data": v}`. `WriteJSON(w, 200, nil)` даёт `{"data":null}`.
- При ошибке сериализации не паникует: логирует, отвечает 500 с конвертом
  `{"errors":["internal error"]}`.

### `WriteError(w http.ResponseWriter, r *http.Request, err error)`

- Статус — `StatusFromError(err)`, тело — `{"errors":[<публичный текст>]}`,
  `Content-Type: application/json`.
- В логгер кита пишется одна запись `http error response` с полями `status`,
  `kind`, `technical` (`errors.Technical(err)`), `method`, `path` (и
  `nil_error: true` при `err == nil`).
- Публичный текст берётся так:
  - для структурированной `*errors.Error` (`errors.New/NewCause/Wrap/WrapKind`)
    — `errors.Public(err)`, т.е. только публичная цепочка сообщений;
  - для «голого» sentinel (`errors.ErrPermissionDenied`,
    `errors.ErrDeadlineExceeded`, `errors.ErrInvalidArgument`, ...) — текст
    самого sentinel (например, `"permission denied"`,
    `"context deadline exceeded"`), потому что `errors.Public` для plain-ошибок
    возвращает generic `"internal error"`;
  - для любой другой plain-ошибки — `"internal error"`; её текст уходит только
    в лог.
- `WriteErrorWithStatus(w, r, status, err)` — то же с явным статусом (например,
  413 в `BodyLimit`). Некорректный статус или 200 пересчитываются через
  `StatusFromError` (для 200 — 500).

### Логгер

Технические подробности пишутся в `pkg/logger/v2` (`logger.Logger`). По
умолчанию — `logger.NewLogger(logger.Production, "http")`. Замена (обычно один
раз при старте приложения или в тестах):

```go
http.SetErrorLogger(logger.NewLogger(logger.Development, "order-api"))
```

`SetErrorLogger(nil)` возвращает дефолтный логгер. Переключение
конкурентно-безопасно (RWMutex); чтение — `http.ErrorLogger()`. Логгер
`logger/v2` сам добавляет `service`, `trace-id` и `request-id` из контекста
запроса.

## Context-хелперы

```go
http.WithRequestID(ctx, id) / http.RequestIDFromContext(ctx)
http.WithTraceID(ctx, id)   / http.TraceIDFromContext(ctx)
```

Константы заголовков:

```go
http.HeaderRequestID = "X-Request-ID"
http.HeaderTraceID   = "X-Trace-ID"
```

`WithRequestID` кладёт значение под `logger.RequestIDKey`, а `WithTraceID` —
под `logger.TraceIDKey`. Поэтому оба значения автоматически попадают в логи
`logger/v2` и в исходящие gRPC-метаданные `x-request-id` / `x-trace-id` (их
читает gRPC-клиент из `pkg/grpc`). `pkg/http` импортирует только
`pkg/logger/v2` (общие ключи контекста), но не `pkg/grpc`.

Оба хелпера безопасны при `ctx == nil` (используется `context.Background()`),
`FromContext(nil)` возвращает `""`.

Идентификаторы запроса `x-client-id`, `x-user-id`, `x-service-id` задаются
контекстными хелперами `pkg/grpc` (`pkggrpc.WithClientID`, `WithUserID`,
`WithServiceID`) — чтобы HTTP-слой и gRPC-клиент использовали одни и те же
ключи контекста. `pkg/http` от `pkg/grpc` не зависит.

## Middleware

Все конструкторы имеют единый вид

```go
func X(...) func(http.Handler) http.Handler
```

то есть возвращают `Middleware` (`type Middleware = func(http.Handler) http.Handler`).
Сборка:

```go
h := http.Chain(mux,
    http.TraceID(),                   // снаружи: сквозной trace доступен всем ниже
    http.RequestID(),                 // request id на каждый запрос, доступен ниже
    http.Recover(),                   // ловит панику хендлера и пишет 500
    http.Timeout(10*time.Second),
    http.BodyLimit(1<<20),
    http.CORS(http.CORSOptions{...}),
    http.CSRF(http.CSRFOptions{...}),
)
// Chain(h, A, B) == A(B(h)): A выполняется раньше B.
```

Рекомендуемый порядок: `TraceID`, `RequestID`, `Recover`, `Timeout`,
`BodyLimit`, `CORS`, `CSRF`. `TraceID` и `RequestID` — снаружи, чтобы
идентификаторы были в контексте всех нижележащих middleware и хендлеров
(включая логи `Recover` и `Timeout`). `Recover` — снаружи `Timeout`/`BodyLimit`/
`CSRF`, чтобы паника в любом из них превращалась в 500.

### Разница trace-id и request-id

- **trace-id** (`X-Trace-ID`) — сквозной идентификатор операции; может
  объединять **несколько запросов** (например, HTTP-запрос → вызовы gRPC или
  серию запросов клиента в рамках одной операции). Валидный входящий
  `X-Trace-ID` переиспользуется без изменений.
- **request-id** (`X-Request-ID`) — идентификатор **каждого HTTP-запроса**;
  генерируется на каждый запрос, даже если клиент прислал свой (невалидный)
  заголовок. Валидный входящий `X-Request-ID` переиспользуется в рамках этого
  запроса.

`TraceID` не ломает `RequestID`: при общем входящем `X-Trace-ID` два запроса
получают одинаковый trace-id и разные request-id.

### `TraceID()`

Обеспечивает сквозной trace-id:

1. Читает `X-Trace-ID` из запроса, обрезает пробелы по краям (`TrimSpace`).
   Если результат валиден (непустой печатный ASCII ≤128 байт — те же правила,
   что у `RequestID`) — переиспользует его без изменений (приоритет у
   входящего заголовка, даже если в контексте уже есть другой trace-id).
2. Если входящего заголовка нет, но в контексте уже есть trace-id
   (`WithTraceID` / `logger.TraceIDKey`) — сохраняет существующее значение, а
   не генерирует новое. Это поведение важно при повторном вызове middleware
   (например, при вложенных `Chain` или монтировании под-хендлеров) и при
   передаче trace из внешнего кода — trace объединяет несколько запросов.
3. Если заголовок отсутствует и в контексте пусто — генерирует UUID
   (`uuid.NewString()`).
4. Невалидный непустой входящий заголовок (пробелы внутри, управляющие
   символы, длина >128) не переиспользуется: генерируется новый UUID
   (значение из контекста в этом случае не применяется).

Итоговое значение кладётся в `r.Context()` через `WithTraceID` (ключ
`logger.TraceIDKey`, откуда его читают `logger/v2` и `pkg/grpc`) и
устанавливается в ответный заголовок `X-Trace-ID`. Доступно в хендлере через
`TraceIDFromContext(r.Context())`. Middleware безопасно при пустом/`nil`
контексте запроса.

### `RequestID()`

Берёт `X-Request-ID` из запроса (trim, только печатный ASCII до 128 символов)
или генерирует UUID; кладёт в контекст (`WithRequestID`) и возвращает в
ответном заголовке `X-Request-ID`. Доступно через `RequestIDFromContext`.
В отличие от `TraceID`, request-id выдаётся на каждый запрос и не
переиспользует значение из контекста.

### `Recover()`

Паника → лог `http panic recovered` с полями `panic`, `stack` (`debug.Stack()`),
`method`, `path`; ответ 500 через `WriteError(ErrInternal)` — детали паники в
тело не попадают. `http.ErrAbortHandler` пробрасывается как штатная паника
net/http для обрыва соединения.

### `Timeout(d time.Duration)`

`context.WithTimeout` для запроса; хендлер выполняется в горутине, ответ
буферизуется (`timeoutWriter`), поэтому горутина таймаута не гоняется за
`http.ResponseWriter`. Если хендлер не успел начать ответ — 504 через
`WriteError(ErrDeadlineExceeded)` без ожидания хендлера. Если хендлер уже начал
или закончил ответ — 504 не пишется (двойного ответа нет): буферизованный ответ
отдаётся как есть, а факт таймаута после начала ответа логируется
(`http request timed out after response started`). `d <= 0` отключает
middleware. Паника хендлера пробрасывается дальше (её ловит `Recover`).

### `BodyLimit(n int64)`

Ограничивает тело запроса через `http.MaxBytesReader`:

- `Content-Length > n` или превышение при чтении (в т.ч. неучтённом) → 413
  `StatusRequestEntityTooLarge` с JSON-конвертом
  `{"errors":["request body too large"]}` (`WriteErrorWithStatus`);
- прочая ошибка чтения тела → 400 `ErrInvalidArgument` с публичным текстом
  `"failed to read request body"`;
- тело вычитывается в память (до `n` байт) и подменяется читаемым `r.Body`,
  `r.ContentLength` обновляется — хендлер видит обычное тело;
- `n <= 0` — ограничение выключено.

### `CORS(opts CORSOptions)`

```go
http.CORS(http.CORSOptions{
    AllowedOrigins:   []string{"https://admin.example.com"},
    AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE"},
    AllowedHeaders:   []string{"Content-Type", "X-CSRF-Token"},
    AllowCredentials: true,
    MaxAge:           600,
})
```

- `AllowedOrigins` — белый список точных origin. Пустой список = CORS выключен
  (ни один origin не разрешён) — безопасно по умолчанию.
- `"*"` работает только при `AllowCredentials == false`
  (`Access-Control-Allow-Origin: *`). При `AllowCredentials == true` `"*"`
  игнорируется, разрешены только точные значения, и в ответ подставляется
  конкретный `Origin` (произвольный Origin никогда не отражается).
- Дефолты: методы `GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS`; заголовки
  `Accept, Authorization, Content-Type, X-CSRF-Token, X-Request-ID, X-Trace-ID`;
  `AllowCredentials=false`; `MaxAge=600` (`0` → 600, `< 0` — заголовок не
  отправляется).
- Preflight (`OPTIONS` + `Origin` + `Access-Control-Request-Method`)
  обрабатывается без вызова `next`: разрешённый — 204 с
  `Access-Control-Allow-Origin/Methods/Headers/Max-Age`,
  `Access-Control-Allow-Credentials` (если включено) и `Vary: Origin`;
  запрещённый origin/метод/заголовок — 403 через
  `WriteError(ErrPermissionDenied)`.
- Обычный запрос с разрешённым `Origin` получает `Access-Control-Allow-Origin`
  (и `Access-Control-Allow-Credentials`, если включено) и `Vary: Origin`;
  запрос с запрещённым origin — без CORS-заголовков, `next` вызывается.

## Статика: `Static(fsys fs.FS, opts StaticOptions) http.Handler`

```go
//go:embed dist/*
var dist embed.FS

sub, _ := fs.Sub(dist, "dist")
handler := http.Static(sub, http.StaticOptions{
    Fallback: "index.html", // SPA-fallback; пусто — выключен
})
mux.Handle("/", handler) // в SPA лучше "/" (а не /static/), чтобы fallback
                         // работал и для /orders/42
```

- Только `GET` и `HEAD` (остальные → 405, `Allow: GET, HEAD`); `HEAD` возвращает
  заголовки без тела.
- `ETag` — SHA-256 содержимого в кавычках: `"<hex>"`. `If-None-Match` (точное
  значение, список через запятую, `W/`-префикс, `*`) → 304 без тела.
- `Cache-Control`:
  - файлы с хэшем в имени (сегмент из 8..64 hex-символов, например
    `app.3f2a9c1d.js`) → `public, max-age=31536000, immutable` (можно
    переопределить `Immutable`/`ImmutableCacheControl`);
  - остальные (включая `index.html`) → `no-cache` (ревалидация по ETag;
    можно переопределить `NoCacheControl`).
- gzip: при `Accept-Encoding: gzip` (`q=0` учитывается) для сжимаемых типов
  (`text/*`, `javascript`, `json`, `xml`, `svg`, `wasm`) размером
  ≥ `MinGzipSize` (по умолчанию 1024 байт; `0` → 1024; `< 0` — gzip выключен)
  отдаётся сжатое тело `Content-Encoding: gzip`; сжатие кэшируется в памяти по
  хэшу (ETag); для сжимаемых файлов добавляется `Vary: Accept-Encoding`.
- `Fallback`: для пути, который не является файлом, без расширения (`path.Ext`)
  и не `/api`, не `/api/...` отдаётся указанный файл (обычно `index.html`);
  запросы с расширением и `/api/*` не заворачиваются, при отсутствии файла
  fallback — 404.
- Директория → `index.html` внутри неё. 404 — обычный `http.NotFound` (текст,
  не JSON).
- Безопасность: `path.Clean("/" + URL)`, отклоняются сегменты `..`, `\`, NUL,
  проверка `fs.ValidPath`; чтение только через переданный `fs.FS`. Никогда не
  отдаёт файлы вне `fs.FS`.
- `Content-Type` — детерминированная таблица по расширению → `mime.TypeByExtension`
  → `http.DetectContentType`; `X-Content-Type-Options: nosniff`.
- Файлы кэшируются в памяти по имени (содержимое + ETag + Content-Type +
  gzip-представление). Для `embed.FS` это дешёво и потокобезопасно.

## Cookie и CSRF

Константы:

```go
http.SessionCookieName = "vh_session"   // HttpOnly
http.CSRFCookieName    = "vh_csrf"      // читаемая JS, HttpOnly=false
http.CSRFCookieHeader  = "X-CSRF-Token"
```

```go
http.CookieOptions{Path: "/", Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 3600}
```

- `SetSessionCookie(w, value, opts)` — `HttpOnly=true`; `ClearSessionCookie(w, opts)`
  (`MaxAge=-1`, `Expires=Unix(1,0)`).
- `SetCSRFCookie(w, value, opts)` — `HttpOnly=false`; `ClearCSRFCookie(w, opts)`.
- `GenerateToken() (string, error)` — 32 случайных байта `crypto/rand`,
  base64url без паддинга (43 символа).
- Дефолты `CookieOptions`: `Path="/"`, `SameSite=Lax`, `MaxAge=0` (session
  cookie). `Secure` по умолчанию `false` — включайте в HTTPS-окружении.

### `CSRF(opts CSRFOptions)`

Double-submit cookie:

```go
http.CSRF(http.CSRFOptions{
    Secure:    true,
    SkipPaths: []string{"/api/v1/webhooks/yookassa"}, // вебхук без CSRF-заголовка
    // Skip: func(r *http.Request) bool { ... }         // например, по префиксу
})
```

- Безопасные методы `GET`, `HEAD`, `OPTIONS`, `TRACE` пропускаются; если cookie
  `vh_csrf` отсутствует, middleware генерирует токен и ставит cookie
  (HttpOnly=false) — чтобы клиент мог прочитать его и отправлять в заголовке.
- Небезопасные методы (`POST`, `PUT`, `PATCH`, `DELETE` и любые другие) требуют
  непустой cookie `vh_csrf` и совпадения заголовка `X-CSRF-Token` (или
  `HeaderName`) с ней; сравнение constant-time (`crypto/subtle`).
- Нет cookie/заголовка или несовпадение → 403 через
  `WriteError(ErrPermissionDenied)` с JSON-конвертом
  `{"errors":["permission denied"]}`.
- `SkipPaths` — точное совпадение `r.URL.Path`; `Skip` — предикат (проверяется
  раньше `SkipPaths` и метода). Для вебхуков (YooKassa) исключение задаётся
  `SkipPaths`/`Skip`.
- `CookieName`, `HeaderName`, `Path`, `Domain`, `Secure`, `SameSite`, `MaxAge` —
  настройки cookie.

## Пример: минимальный API-сервер

```go
func main() {
    http.SetErrorLogger(logger.NewLogger(logger.Production, "admin-api"))

    mux := gohttp.NewServeMux()
    mux.HandleFunc("GET /api/v1/orders/{id}", func(w gohttp.ResponseWriter, r *gohttp.Request) {
        order, err := repo.Get(r.Context(), r.PathValue("id"))
        if err != nil {
            httppkg.WriteError(w, r, err) // статус и конверт по Kind
            return
        }
        httppkg.WriteJSON(w, gohttp.StatusOK, order)
    })

    // статика SPA на "/" — ниже или отдельным mux с приоритетом API
    handler := httppkg.Chain(mux,
        httppkg.TraceID(),
        httppkg.RequestID(),
        httppkg.Recover(),
        httppkg.Timeout(10*time.Second),
        httppkg.BodyLimit(1<<20),
        httppkg.CORS(httppkg.CORSOptions{AllowedOrigins: []string{"https://admin.example.com"}, AllowCredentials: true}),
        httppkg.CSRF(httppkg.CSRFOptions{Secure: true}),
    )
    log.Fatal(gohttp.ListenAndServe(":8080", handler))
}
```

Больше примеров — в `*_test.go` модуля: `errors_test.go`, `response_test.go`,
`middleware_test.go`, `static_test.go`, `cookies_csrf_test.go`.

## Тесты

```
go test -race ./...
```

Тесты покрывают маппинг всех 13 `Kind` и обратный маппинг статусов, конверты и
утечку технических деталей, все middleware (включая `TraceID`: переиспользование
валидного входящего заголовка, замена невалидного/отсутствующего на UUID,
общий trace-id и разные request-id у двух запросов, сохранение значения из
контекста при повторном вызове), статику (ETag/304, gzip, immutable/кэш,
SPA-fallback, 404, path traversal) и cookie/CSRF.
