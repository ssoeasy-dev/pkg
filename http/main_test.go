package http

import (
	"os"
	"testing"

	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// TestMain переводит error-логгер кита в тихий тестовый режим (io.Discard),
// чтобы тесты не засоряли вывод. Тесты, проверяющие логи, подменяют логгер
// через captureLogs.
func TestMain(m *testing.M) {
	SetErrorLogger(logger.NewLogger(logger.Test, "http"))
	os.Exit(m.Run())
}
