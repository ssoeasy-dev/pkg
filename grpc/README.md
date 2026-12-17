# pkg/grpc

Настройка gRPC-сервера со стандартным набором интерцепторов и gRPC-клиент для
Go-микросервисов SSO Easy.

## Установка

```bash
go get github.com/ssoeasy-dev/pkg/grpc@latest
```

## Быстрый старт

```go
import pkggrpc "github.com/ssoeasy-dev/pkg/grpc"

// Создание сервера со стандартными интерцепторами
srv := pkggrpc.NewServer(":50052", log)

// Регистрация gRPC-сервисов
pb.RegisterMyServiceServer(srv.GetGRPCServer(), &myHandler{})

// Опционально: gRPC reflection (для grpcurl, Evans)
srv.RegisterReflection()

// Запуск в горутине (блокирующий)
go func() {
    if err := srv.Start(); err != nil {
        log.Error(ctx, "gRPC server error", map[string]any{"error": err})
    }
}()

// Graceful shutdown
srv.Stop()
```

## Встроенные интерцепторы

`NewServer` применяет следующую цепочку **в порядке выполнения**:

| Интерцептор                      | Тип    | Описание                                                                                    |
| -------------------------------- | ------ | ------------------------------------------------------------------------------------------- |
| `TraceIDInterceptor()`           | Unary  | Читает `x-trace-id` из metadata; генерирует UUID если отсутствует → `logger.TraceIDKey`     |
| `RequestIDInterceptor()`         | Unary  | Читает `x-request-id` из metadata; генерирует UUID если отсутствует → `logger.RequestIDKey` |
| `LoggingInterceptor(log)`        | Unary  | Логирует метод, длительность и gRPC статус; ошибки — на Error, успех — на Info              |
| `RecoveryInterceptor(log)`       | Unary  | Перехватывает panic, логирует stack trace, возвращает `codes.Internal`                      |
| `StreamRecoveryInterceptor(log)` | Stream | То же для stream-хендлеров                                                                  |

`IdentityInterceptor` / `StreamIdentityInterceptor` в цепочку `NewServer` по
умолчанию не входят — они регистрируются явно (см. раздел
«Identity-интерцептор») через `Interceptors` или собственный `grpc.NewServer`.

### Заголовки сквозных метаданных

```go
pkggrpc.HeaderTraceID   // "x-trace-id"
pkggrpc.HeaderRequestID // "x-request-id"
pkggrpc.HeaderClientID  // "x-client-id"  — id компании/клиента
pkggrpc.HeaderUserID    // "x-user-id"    — id пользователя
pkggrpc.HeaderServiceID // "x-service-id" — id сервиса
```

Серверные интерцепторы автоматически пробрасывают `x-trace-id` и `x-request-id`
из gRPC metadata в контекст (`logger.TraceIDKey` / `logger.RequestIDKey`).
Значения затем доступны через логгер, который читает их из контекста при каждом
вызове.

Идентификаторы клиента, пользователя и сервиса задаются в контексте хелперами
пакета (ключи контекста приватные, поэтому HTTP-слой и gRPC-клиент используют
одни и те же значения):

```go
ctx = pkggrpc.WithClientID(ctx, clientID)   // pkggrpc.ClientIDFromContext(ctx)
ctx = pkggrpc.WithUserID(ctx, userID)       // pkggrpc.UserIDFromContext(ctx)
ctx = pkggrpc.WithServiceID(ctx, serviceID) // pkggrpc.ServiceIDFromContext(ctx)
```

`x-user-role` не передаётся. `x-service-id` — UUID верхнеуровневой группировки
фото-центра (photo-centre); если значение не задано, заголовок `x-service-id`
не отправляется.

## Identity-интерцептор

`IdentityInterceptor(opts, options...)` (unary) и
`StreamIdentityInterceptor(opts, options...)` (stream) читают входящие gRPC
metadata `x-client-id`, `x-user-id`, `x-service-id` и кладут значения в
контекст через `WithClientID`, `WithUserID` и `WithServiceID` — те же ключи,
что читают `ClientIDFromContext` / `UserIDFromContext` /
`ServiceIDFromContext` и `metadataPairs`. Ошибка возвращается до вызова
хендлера. Функциональные опции `WithPublicService` / `WithPublicMethod`
исключают выбранные сервисы и методы из проверки обязательности `Require*`
(см. «Публичные сервисы и методы»).

```go
srv := pkggrpc.NewServer(":50052", log, &pkggrpc.Interceptors{
    Unary: []pkggrpc.UnaryServerInterceptor{
        pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{
            RequireClientID:  true,
            RequireUserID:    true,
            RequireServiceID: true,
        }),
    },
    Stream: []pkggrpc.StreamServerInterceptor{
        pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{
            RequireClientID:  true,
            RequireUserID:    true,
            RequireServiceID: true,
        }),
    },
})
```

В собственном `grpc.NewServer`:

```go
srv := goGrpc.NewServer(
    goGrpc.ChainUnaryInterceptor(
        pkggrpc.TraceIDInterceptor(),
        pkggrpc.RequestIDInterceptor(),
        pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{RequireClientID: true}),
        pkggrpc.RecoveryInterceptor(log),
    ),
    goGrpc.ChainStreamInterceptor(
        pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{RequireClientID: true}),
        pkggrpc.StreamRecoveryInterceptor(log),
    ),
)
```

### Опции

```go
type pkggrpc.IdentityOptions struct {
    RequireClientID  bool // обязателен x-client-id (UUID компании/клиента)
    RequireUserID    bool // обязателен x-user-id (непустая строка)
    RequireServiceID bool // обязателен x-service-id (UUID photo-centre)
}
```

Нулевое значение `IdentityOptions{}` — все заголовки необязательны.

### Публичные сервисы и методы

По умолчанию требования `RequireClientID` / `RequireUserID` /
`RequireServiceID` применяются ко всем методам. Чтобы пропустить проверку
обязательности для публичных RPC (например, публичных методов заказа или
health-check), передайте функциональные опции:

```go
pkggrpc.IdentityInterceptor(
    pkggrpc.IdentityOptions{RequireClientID: true, RequireServiceID: true},
    pkggrpc.WithPublicService("orders.v1.PublicFormService"),
    pkggrpc.WithPublicService("grpc.health.v1.Health"),
    // точечно один метод; можно передавать pb.Service_Method_FullMethodName:
    // pkggrpc.WithPublicMethod("/orders.v1.PublicFormService/GetByToken"),
)
```

Те же опции принимает `StreamIdentityInterceptor`:

```go
pkggrpc.StreamIdentityInterceptor(
    pkggrpc.IdentityOptions{RequireClientID: true, RequireServiceID: true},
    pkggrpc.WithPublicService("orders.v1.PublicFormService"),
)
```

```go
type pkggrpc.IdentityOption func(*identityConfig) // приватный тип конфигурации

func pkggrpc.WithPublicService(service string) pkggrpc.IdentityOption
func pkggrpc.WithPublicMethod(method string) pkggrpc.IdentityOption
```

- `WithPublicService(service)` — весь gRPC-сервис: `service` — имя сервиса
  (`orders.v1.PublicFormService`, можно с ведущим `/`); матчится
  `FullMethod` с префиксом `/<service>/`. Health-check сервис не захардкожен —
  передайте `WithPublicService("grpc.health.v1.Health")` явно.
- `WithPublicMethod(method)` — точечно один RPC: полный путь
  `/orders.v1.PublicFormService/GetByToken`; ведущий `/` нормализуется
  (можно передать без него, а также сгенерированную константу
  `*_FullMethodName`). Совпадение с `FullMethod` точное.
- Ведущие/завершающие слэши нормализуются; пустая строка (или `/`) —
  опция игнорируется, паники нет. Можно передавать несколько опций.
- **Семантика public:** требования `Require*` не действуют — отсутствие
  заголовков не ошибка и хендлер вызывается с пустой identity в контексте.
  Однако **присутствующие metadata продолжают валидироваться и класться в
  контекст как обычно**: невалидный присутствующий `x-client-id` /
  `x-service-id` → `codes.Unauthenticated`; отсутствующий необязательный
  заголовок не затирает значение, уже имеющееся в контексте.
- Для непубличных методов ошибки прежние: отсутствие обязательного →
  `<header> is required`; невалидный UUID/nil → `invalid <header>: ...`.
- Публичность применяется одинаково к unary и stream методам.

### Поведение

- Берётся первое непустое значение заголовка из входящих metadata; ключи
  metadata регистронезависимы (gRPC приводит их к нижнему регистру).
- Если необязательный заголовок отсутствует или пуст, значение в контексте не
  меняется (ранее установленное через `With*` сохраняется). Если заголовок
  присутствует, он перезаписывает значение в контексте.
- `x-client-id` и `x-service-id` валидируются через `uuid.Parse` и должны быть
  непустыми UUID, отличными от `uuid.Nil`. Невалидное значение (или `uuid.Nil`)
  → `status.Error(codes.Unauthenticated, "invalid x-client-id: ...")` /
  `"invalid x-service-id: ..."`; хендлер не вызывается.
- `x-user-id` не валидируется по формату — достаточно непустой строки.
- Отсутствие обязательного заголовка (при `Require* == true`) →
  `status.Error(codes.Unauthenticated, "<header> is required")` (например,
  `x-client-id is required`); хендлер не вызывается.
- Ошибка хендлера возвращается без изменений.
- Stream-вариант кладёт контекст в `ServerStream` (`ss.Context()`).

### Отличие от TraceIDInterceptor / RequestIDInterceptor

`TraceIDInterceptor` и `RequestIDInterceptor` — корреляционные: при
отсутствии заголовка они генерируют новый UUID и никогда не отклоняют вызов.
Identity-заголовки, наоборот, никогда не генерируются: отсутствие
обязательного или невалидное значение — это `codes.Unauthenticated`.

### Цепочка сервисов

После `IdentityInterceptor` значения лежат в `WithClientID` / `WithUserID` /
`WithServiceID`, а `metadataPairs` gRPC-клиента передаёт `x-client-id`,
`x-user-id`, `x-service-id` дальше без изменений. Поэтому identity
пробрасывается по цепочке `order.api → order.svc → payment.svc`: хендлер
читает значения через `ClientIDFromContext` / `UserIDFromContext` /
`ServiceIDFromContext`, а исходящий вызов `Dial`-клиента автоматически
добавляет их в metadata (`service-id` — UUID верхнеуровневой группировки
photo-centre).

## Использование интерцепторов отдельно

Все интерцепторы экспортированы — можно использовать в собственной конфигурации:

```go
import (
    pkggrpc "github.com/ssoeasy-dev/pkg/grpc"
    goGrpc "google.golang.org/grpc"
)

// Сервер без логирования (только трассировка и recovery)
srv := goGrpc.NewServer(
    goGrpc.ChainUnaryInterceptor(
        pkggrpc.TraceIDInterceptor(),
        pkggrpc.RequestIDInterceptor(),
        pkggrpc.RecoveryInterceptor(log),
        myCustomRateLimitInterceptor(),
    ),
    goGrpc.ChainStreamInterceptor(
        pkggrpc.StreamRecoveryInterceptor(log),
    ),
)
```

## Интеграция с api-gateway

`auth.api` пробрасывает `x-trace-id` и `x-request-id` в gRPC metadata через `contextInterceptor` при каждом исходящем вызове. Трейс-контекст сквозной: HTTP → gRPC metadata → context → логгер.

Клиентская сторона:

```go
// При исходящем gRPC-вызове: добавляем trace-id из AsyncLocalStorage
metadata.AppendToOutgoingContext(ctx,
    pkggrpc.HeaderTraceID,   traceId,
    pkggrpc.HeaderRequestID, requestId,
)
```

## gRPC-клиент

Клиент для вызовов внутренних сервисов (ленивый dial, метаданные и per-call
таймаут):

```go
import pkggrpc "github.com/ssoeasy-dev/pkg/grpc"

conn, err := pkggrpc.Dial(ctx, "orders:50051",
    pkggrpc.WithTimeout(3*time.Second), // per-call таймаут, если в ctx нет дедлайна
)
if err != nil {
    return err
}
defer conn.Close()

orders := ordersv1.NewOrdersClient(conn)
// ctx обычно приходит из HTTP-хендлера
ctx = pkggrpc.WithClientID(ctx, clientID)
ctx = pkggrpc.WithUserID(ctx, userID)
resp, err := orders.GetOrder(ctx, &ordersv1.GetOrderRequest{Id: id})
```

- `Dial(ctx, addr, opts...)` создаёт `*grpc.ClientConn` лениво (`grpc.NewClient`),
  по умолчанию **insecure** (plaintext, внутренняя сеть); TLS включается
  `WithTLS(cfg)` (при `nil` — `MinVersion: TLS 1.2`), `WithInsecure()` явно
  выбирает plaintext.
- В каждый unary и stream вызов добавляются исходящие метаданные из контекста
  (пустые значения не отправляются):
  - `x-trace-id` — из `logger.TraceIDKey`;
  - `x-request-id` — из `logger.RequestIDKey` (его ставит `pkg/http`
    `RequestID()` / `WithRequestID`);
  - `x-client-id` — из `WithClientID`;
  - `x-user-id` — из `WithUserID`;
  - `x-service-id` — из `WithServiceID` (если не задан → заголовок не уходит).
- Per-call таймаут: `DefaultTimeout = 5s`; `WithTimeout(d)` меняет его,
  `d <= 0` отключает. Применяется, только если в контексте вызова ещё нет
  дедлайна (существующий дедлайн вызывающего не переопределяется). Для stream
  таймер живёт до завершения потока (ошибка `RecvMsg`/`CloseSend`).
- `WithDialOptions(opts...)` — дополнительные `grpc.DialOption` (например,
  `WithContextDialer` в тестах). Перехватчики метаданных/таймаута добавляются
  раньше через `WithChainUnaryInterceptor`/`WithChainStreamInterceptor` и
  остаются в цепочке.
- Экспортированы и отдельные конструкторы: `NewUnaryMetadataInterceptor`,
  `NewStreamMetadataInterceptor`, `NewUnaryTimeoutInterceptor`,
  `NewStreamTimeoutInterceptor` — если нужно собрать свой `grpc.NewClient`.

## Тесты

```bash
# Unit-тесты (без внешних зависимостей)
go test -v -race ./...

# Интеграционные тесты (запускают реальный gRPC-сервер)
go test -v -race -tags=integration ./...
```

## Лицензия

MIT — см. [LICENSE](../LICENSE).

## Контакты

- Email: morewiktor@yandex.ru
- Telegram: [@MoreWiktor](https://t.me/MoreWiktor)
- GitHub: [@MoreWiktor](https://github.com/MoreWiktor)
