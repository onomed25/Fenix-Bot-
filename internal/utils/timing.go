package utils

import (
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// TimeFuncWithResult wraps a function call and logs its execution time, returning a result
func TimeFuncWithResult[T any](log *zap.Logger, funcName string, fn func() (T, error)) (T, error) {
	if log == nil || !log.Core().Enabled(zapcore.DebugLevel) {
		return fn()
	}
	start := time.Now()
	defer func() {
		duration := time.Since(start).Milliseconds()
		log.Debug(funcName+" executed", zap.Int64("duration_ms", duration))
	}()
	return fn()
}
