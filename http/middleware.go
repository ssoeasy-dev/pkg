package http

import (
	"bytes"
	"context"
	stderrors "errors"
	"io"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/google/uuid"
	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
)

// Middleware — стандартный вид middleware-конструктора пакета:
// функция принимает опции и возвращает обёртку над http.Handler.
// Все middleware кита (Recover, RequestID, Timeout, BodyLimit, CORS, CSRF)
// следуют этому стилю и собираются через Chain.
type Middleware = func(http.Handler) http.Handler

// Chain оборачивает h перечисленными middleware в порядке выполнения:
// Chain(h, A, B) выполнит A(B(h)).
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

// Recover перехватывает panic в хендлере, логирует значение и stack trace
// и отвечает 500 с JSON-конвертом через WriteError(ErrInternal).
// Технические детали паники в тело ответа не попадают.
func Recover() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					// http.ErrAbortHandler — служебная паника net/http для обрыва
					// соединения; пробрасываем как есть.
					if rec == http.ErrAbortHandler {
						panic(rec)
					}
					fields := map[string]any{
						"panic":  rec,
						"stack":  string(debug.Stack()),
						"method": r.Method,
					}
					if r.URL != nil {
						fields["path"] = r.URL.Path
					}
					logError(r.Context(), "http panic recovered", fields)
					WriteError(w, r, pkgerrors.ErrInternal)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// RequestID читает X-Request-ID из запроса, а при отсутствии генерирует UUID,
// кладёт значение в контекст (WithRequestID / logger.RequestIDKey) и
// возвращает его в ответном заголовке X-Request-ID. Доступно через
// RequestIDFromContext и автоматически попадает в логи logger/v2 и в
// исходящие gRPC-метаданные x-request-id.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := strings.TrimSpace(r.Header.Get(HeaderRequestID))
			if !validRequestID(id) {
				id = uuid.NewString()
			}
			w.Header().Set(HeaderRequestID, id)
			ctx := WithRequestID(r.Context(), id)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// TraceID обеспечивает сквозной trace id. В отличие от RequestID, trace id
// не обязан генерироваться на каждый запрос: он объединяет несколько запросов
// (например, цепочку HTTP → gRPC), поэтому валидный входящий заголовок
// переиспользуется, а уже установленное в контексте значение сохраняется.
//
// Приоритет источников:
//  1. валидный входящий X-Trace-ID (TrimSpace; непустой печатный ASCII до
//     128 байт) — переиспользуется без изменений;
//  2. значение из контекста (WithTraceID / logger.TraceIDKey), если входящего
//     заголовка нет (повторный вызов middleware или trace задан вызывающим) —
//     сохраняется;
//  3. иначе генерируется новый UUID.
//
// Невалидный непустой входящий заголовок не переиспользуется — генерируется
// новый UUID (значение из контекста в этом случае не используется, чтобы
// клиент не мог «подменить» невалидным заголовком валидный trace). Значение
// кладётся в контекст через WithTraceID и возвращается в ответном заголовке
// X-Trace-ID.
func TraceID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			header := strings.TrimSpace(r.Header.Get(HeaderTraceID))

			var id string
			switch {
			case validRequestID(header):
				id = header
			case header == "":
				id = TraceIDFromContext(ctx)
				if !validRequestID(id) {
					id = uuid.NewString()
				}
			default:
				id = uuid.NewString()
			}

			w.Header().Set(HeaderTraceID, id)
			next.ServeHTTP(w, r.WithContext(WithTraceID(ctx, id)))
		})
	}
}

// validRequestID пропускает непустые printable-ASCII идентификаторы длиной
// до 128 символов; всё остальное заменяется сгенерированным UUID, чтобы
// не пускать управляющие символы в заголовки и логи. Общее правило для
// X-Request-ID и X-Trace-ID.
func validRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

// BodyLimit ограничивает размер тела запроса n байтами (http.MaxBytesReader).
// При превышении отвечает 413 с JSON-конвертом через WriteErrorWithStatus и
// не вызывает следующий хендлер. Тело до n байт буферизуется и подменяется
// в r.Body, чтобы хендлер получил его целиком; r.ContentLength уточняется.
//
// Предназначен для JSON API (небольшие тела); для потоковой загрузки
// больших файлов используйте presigned upload. n <= 0 отключает лимит.
func BodyLimit(n int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if n <= 0 || r.Body == nil || r.Body == http.NoBody {
				next.ServeHTTP(w, r)
				return
			}
			if r.ContentLength > n {
				WriteErrorWithStatus(w, r, http.StatusRequestEntityTooLarge,
					pkgerrors.New(pkgerrors.ErrInvalidArgument, "request body too large"))
				return
			}

			orig := r.Body
			defer func() { _ = orig.Close() }()

			limited := http.MaxBytesReader(w, orig, n)
			data, err := io.ReadAll(limited)
			if err != nil {
				var maxErr *http.MaxBytesError
				if stderrors.As(err, &maxErr) {
					WriteErrorWithStatus(w, r, http.StatusRequestEntityTooLarge,
						pkgerrors.New(pkgerrors.ErrInvalidArgument, "request body too large"))
					return
				}
				logError(r.Context(), "http request body read failed", map[string]any{
					"error":  err.Error(),
					"method": r.Method,
				})
				WriteError(w, r, pkgerrors.NewCause(pkgerrors.ErrInvalidArgument, err, "failed to read request body"))
				return
			}

			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
			next.ServeHTTP(w, r)
		})
	}
}
