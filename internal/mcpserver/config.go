package mcpserver

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config holds switch connection settings and the write gate.
type Config struct {
	Host                string
	Port                int
	Username            string
	Password            string
	EnablePassword      string
	Timeout             time.Duration
	InsecureSkipHostKey bool
	KnownHostsFile      string
	AllowWrite          bool
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	value, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

// ConfigFromEnv reads TPLINK_SWITCH_* settings.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		Host:                envOr("TPLINK_SWITCH_HOST", "192.168.30.2"),
		Port:                22,
		Username:            strings.TrimSpace(os.Getenv("TPLINK_SWITCH_USERNAME")),
		Password:            os.Getenv("TPLINK_SWITCH_PASSWORD"),
		EnablePassword:      os.Getenv("TPLINK_SWITCH_ENABLE_PASSWORD"),
		Timeout:             30 * time.Second,
		InsecureSkipHostKey: envBool("TPLINK_SWITCH_INSECURE_SKIP_HOST_KEY", true),
		KnownHostsFile:      strings.TrimSpace(os.Getenv("TPLINK_SWITCH_KNOWN_HOSTS")),
		AllowWrite:          envBool("TPLINK_SWITCH_ALLOW_WRITE", false),
	}
	if raw := strings.TrimSpace(os.Getenv("TPLINK_SWITCH_PORT")); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return cfg, errors.New("TPLINK_SWITCH_PORT must be between 1 and 65535")
		}
		cfg.Port = port
	}
	if raw := strings.TrimSpace(os.Getenv("TPLINK_SWITCH_TIMEOUT")); raw != "" {
		timeout, err := time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			return cfg, errors.New("TPLINK_SWITCH_TIMEOUT must be a positive duration such as 30s")
		}
		cfg.Timeout = timeout
	}
	if envFile := strings.TrimSpace(os.Getenv("TPLINK_SWITCH_ENV_FILE")); envFile != "" && (cfg.Username == "" || cfg.Password == "") {
		values, err := godotenv.Read(envFile)
		if err != nil {
			return cfg, errors.New("unable to read or parse TPLINK_SWITCH_ENV_FILE")
		}
		if cfg.Username == "" {
			cfg.Username = strings.TrimSpace(values["USERNAME"])
		}
		if cfg.Password == "" {
			cfg.Password = values["PASSWORD"]
		}
		if cfg.EnablePassword == "" {
			cfg.EnablePassword = values["ENABLE_PASSWORD"]
		}
	}
	if cfg.Username == "" || cfg.Password == "" {
		return cfg, errors.New("switch credentials are required: set TPLINK_SWITCH_USERNAME/TPLINK_SWITCH_PASSWORD or TPLINK_SWITCH_ENV_FILE")
	}
	return cfg, nil
}
