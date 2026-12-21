package http

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
)

// Timeout ограничивает время выполнения запроса длительностью d.
// Контекст запроса получает context.WithTimeout; хендлер выполняется в
// отдельной горутине, а его ответ буферизуется, чтобы не было гонки за
// http.ResponseWriter.
//
// Если хендлер не успел начать ответ к моменту истечения дедлайна,
// middleware отвечает 504 с JSON-конвертом через WriteError(ErrDeadlineExceeded),
// не дожидаясь хендлера. Если хендлер уже начал/завершил ответ — 504 не
// пишется (двойного ответа нет): буферизованный ответ отдаётся как есть.
// d <= 0 отключает middleware.
func Timeout(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		if d <= 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()

			tw := newTimeoutWriter()
			done := make(chan struct{})
			panicCh := make(chan any, 1)

			go func() {
				// defer'ы LIFO: сначала recover (отправит panic в канал),
				// затем close(done) — к моменту закрытия done паника уже в канале.
				defer close(done)
				defer func() {
					if p := recover(); p != nil {
						panicCh <- p
					}
				}()
				next.ServeHTTP(tw, r.WithContext(ctx))
			}()

			finish := func() {
				if p, ok := drainPanic(panicCh); ok {
					panic(p)
				}
				started := tw.markTimedOut()
				if started {
					// Хендлер уже начал отвечать — не перетираем его ответ 504.
					if errors.Is(ctx.Err(), context.DeadlineExceeded) {
						logError(r.Context(), "http request timed out after response started", map[string]any{
							"method":  r.Method,
							"timeout": d.String(),
						})
					}
					tw.commit(w)
					return
				}
				// Хендлер ничего не записал: если дедлайн истёк — отвечаем 504.
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					WriteError(w, r, pkgerrors.ErrDeadlineExceeded)
				}
			}

			select {
			case <-done:
				finish()
			case <-ctx.Done():
				// Хендлер мог успеть завершиться в тот же момент.
				select {
				case <-done:
				default:
				}
				finish()
			}
		})
	}
}

func drainPanic(ch <-chan any) (any, bool) {
	select {
	case p := <-ch:
		return p, true
	default:
		return nil, false
	}
}

// timeoutWriter буферизует ответ хендлера и защищён мьютексом от гонки с
// горутиной таймаута. Заголовки снимаются (Clone) в момент WriteHeader,
// поэтому после таймаута мы не читаем карту заголовков, которую может
// менять хендлер.
type timeoutWriter struct {
	mu          sync.Mutex
	header      http.Header
	snapshot    http.Header
	status      int
	wroteHeader bool
	timedOut    bool
	buf         bytes.Buffer
}

func newTimeoutWriter() *timeoutWriter {
	return &timeoutWriter{header: make(http.Header)}
}

func (tw *timeoutWriter) Header() http.Header {
	return tw.header
}

func (tw *timeoutWriter) WriteHeader(status int) {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.timedOut || tw.wroteHeader {
		return
	}
	tw.wroteHeader = true
	tw.status = status
	tw.snapshot = tw.header.Clone()
}

func (tw *timeoutWriter) Write(p []byte) (int, error) {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.timedOut {
		return 0, context.DeadlineExceeded
	}
	if !tw.wroteHeader {
		tw.wroteHeader = true
		tw.status = http.StatusOK
		tw.snapshot = tw.header.Clone()
	}
	return tw.buf.Write(p)
}

// markTimedOut помечает таймаут и возвращает true, если хендлер уже начал
// формировать ответ (вызвал WriteHeader или Write).
func (tw *timeoutWriter) markTimedOut() bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	tw.timedOut = true
	return tw.wroteHeader
}

// commit переносит буферизованный ответ в реальный ResponseWriter.
// Если хендлер ничего не записал, возвращает false и ничего не пишет.
func (tw *timeoutWriter) commit(w http.ResponseWriter) bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if !tw.wroteHeader {
		return false
	}
	dst := w.Header()
	for k, vv := range tw.snapshot {
		dst[k] = append([]string(nil), vv...)
	}
	w.WriteHeader(tw.status)
	if tw.buf.Len() > 0 {
		_, _ = w.Write(tw.buf.Bytes())
	}
	return true
}
