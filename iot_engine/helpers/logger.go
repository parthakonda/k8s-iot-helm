package helpers

import (
	"log"
	"go.uber.org/zap"
)

func Logger(key string) *zap.SugaredLogger {
	logger, err := zap.NewProduction(zap.Fields(zap.String("type", key)))
	if err != nil {
	  log.Fatalf("can't initialize zap logger: %v", err)
	}
	defer logger.Sync()
	return logger.Sugar()
}
