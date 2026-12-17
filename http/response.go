package http

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/http"
	"sync"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// ErrorResponse — единый JSON-конверт ошибки: {"errors":["..."]}.
type ErrorResponse struct {
	Errors []string `json:"errors"`
}

// DataResponse — единый JSON-конверт успешного ответа: {"data": ...}.
type DataResponse struct {
	Data any `json:"data"`
}

// errorLogger — логгер, в который пишется техническая цепочка ошибок,
// паники и прочие детали, не предназначенные клиенту. По умолчанию —
// production-логгер logger/v2 с именем сервиса "http". Доступ безопасен
// при конкурентных запросах.
var (
	loggerMu    sync.RWMutex
	errorLogger logger.Logger = logger.NewLogger(logger.Production, "http")
)

// SetErrorLogger заменяет логгер, используемый HTTP-китом для технических
// подробностей (errors.Technical в WriteError, panic+stack в Recover,
// таймауты, ошибки сериализации и т.п.). nil сбрасывает логгер на дефолтный.
// Функция конкурентно-безопасна; обычно вызывается один раз при старте.
func SetErrorLogger(l logger.Logger) {
	if l == nil {
		l = logger.NewLogger(logger.Production, "http")
	}
	loggerMu.Lock()
	errorLogger = l
	loggerMu.Unlock()
}

// ErrorLogger возвращает текущий логгер HTTP-кита.
func ErrorLogger() logger.Logger {
	loggerMu.RLock()
	l := errorLogger
	loggerMu.RUnlock()
	return l
}

func logError(ctx context.Context, msg string, fields map[string]any) {
	ErrorLogger().Error(ctx, msg, fields)
}

func requestContext(r *http.Request) context.Context {
	if r == nil {
		return context.Background()
	}
	return r.Context()
}

// WriteError пишет единый JSON-конверт ошибки {"errors":[errors.Public(err)]}
// и статус по StatusFromError(err). В тело попадает только публичный текст;
// техническая цепочка (errors.Technical) пишется в логгер кита.
//
// Если err == nil, отвечает 500 с ErrInternal и логирует факт ошибки
// (вызов WriteError без ошибки — баг вызывающего кода, но паники не будет).
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		writeError(w, r, http.StatusInternalServerError, pkgerrors.ErrInternal, true)
		return
	}
	writeError(w, r, StatusFromError(err), err, false)
}

// WriteErrorWithStatus — то же, что WriteError, но с явным HTTP-статусом.
// Нужен для случаев, когда статус не выводится из Kind (например, 413
// Request Entity Too Large в BodyLimit или 504 в Timeout).
// Если status некорректен (вне 100..599) или равен 200, статус вычисляется
// через StatusFromError (а для 200 подставляется 500).
func WriteErrorWithStatus(w http.ResponseWriter, r *http.Request, status int, err error) {
	if err == nil {
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		writeError(w, r, status, pkgerrors.ErrInternal, true)
		return
	}
	if status < 100 || status > 599 || status == http.StatusOK {
		status = StatusFromError(err)
		if status == http.StatusOK {
			status = http.StatusInternalServerError
		}
	}
	writeError(w, r, status, err, false)
}

// publicMessage возвращает безопасный текст для клиента.
//
// Для структурированных *errors.Error (New/NewCause/Wrap/...) это
// errors.Public(err) == err.Error(), т.е. только публичная цепочка.
// Для «голых» sentinel-ошибок (errors.ErrPermissionDenied,
// errors.ErrDeadlineExceeded, errors.ErrInvalidArgument и т.п.), которые в
// errors/v2 являются plain-ошибками, errors.Public вернул бы generic
// "internal error"; для них отдаём канонический текст sentinel — он не
// содержит деталей и безопасен. Любая другая plain-ошибка (включая
// fmt.Errorf с секретами) отдаёт "internal error", а её текст уходит
// только в лог через errors.Technical.
func publicMessage(err error) string {
	if err == nil {
		return pkgerrors.ErrInternal.Error()
	}
	var structured *pkgerrors.Error
	if stderrors.As(err, &structured) {
		return pkgerrors.Public(err)
	}
	kind := pkgerrors.Kind(err)
	if kind != nil && kind != pkgerrors.ErrUnknown && kind != pkgerrors.ErrInternal {
		return kind.Error()
	}
	return pkgerrors.Public(err)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, err error, nilErr bool) {
	public := publicMessage(err)

	fields := map[string]any{
		"status":    status,
		"kind":      pkgerrors.Kind(err).Error(),
		"technical": pkgerrors.Technical(err),
	}
	if nilErr {
		fields["nil_error"] = true
	}
	if r != nil {
		fields["method"] = r.Method
		if r.URL != nil {
			fields["path"] = r.URL.Path
		}
	}
	logError(requestContext(r), "http error response", fields)

	body, marshalErr := json.Marshal(ErrorResponse{Errors: []string{public}})
	if marshalErr != nil {
		// Невозможно для []string, но не паникуем.
		body = []byte(`{"errors":["internal error"]}`)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// WriteJSON пишет успешный ответ в едином конверте {"data": v}
// с указанным статусом и Content-Type: application/json.
//
// При ошибке сериализации не паникует: логирует ошибку и отвечает
// 500 с JSON-конвертом {"errors":["internal error"]}.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	if status == 0 {
		status = http.StatusOK
	}

	body, err := json.Marshal(DataResponse{Data: v})
	if err != nil {
		logError(context.Background(), "http json response encode failed", map[string]any{
			"status": status,
			"error":  err.Error(),
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errors":["internal error"]}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
