package helpers

import (
	"log"

	"go.uber.org/zap"
)

// Logger returns a structured logger tagged with the component name.
func Logger(key string) *zap.SugaredLogger {
	logger, err := zap.NewProduction(zap.Fields(zap.String("type", key)), zap.AddStacktrace(zap.DPanicLevel))
	if err != nil {
		log.Fatalf("can't initialize zap logger: %v", err)
	}
	return logger.Sugar()
}
