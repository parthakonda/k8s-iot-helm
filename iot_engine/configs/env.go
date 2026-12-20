package configs

import "os"

// Env holds the process-level settings. Device addresses are not here any
// more: they live in Device manifests (userspec/devices).
type Env struct {
	AppHostIP   string
	AppHostPort string
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// Configuration reads the settings from the environment.
func Configuration() Env {
	return Env{
		AppHostIP:   getenv("AppHost", "0.0.0.0"),
		AppHostPort: getenv("AppPort", "8790"),
	}
}
