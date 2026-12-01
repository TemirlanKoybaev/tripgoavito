package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr              string
	GRPCAddr              string
	LogLevel              string
	ServiceName           string
	ServiceVersion        string
	ShutdownTimeout       time.Duration
	HTTPReadTimeout       time.Duration
	HTTPReadHeaderTimeout time.Duration
	HTTPWriteTimeout      time.Duration
	HTTPIdleTimeout       time.Duration

	DatabaseURL             string
	DatabaseMaxConns        int32
	DatabaseMinConns        int32
	DatabaseMaxConnLifetime time.Duration
	DatabaseConnectTimeout  time.Duration
	DatabaseQueryTimeout    time.Duration

	PositionCheckInterval time.Duration
	PositionStaleAfter    time.Duration
	PositionWorkers       int
	PositionQueueSize     int
	PositionScanBatchSize int
	PushHTTPURL           *url.URL
	PushGRPCAddr          string
	PushRequestTimeout    time.Duration
	BrokerBrokers         []string
	TripEventsTopic       string
	TripCommandsTopic     string
	TripCommandsDLQTopic  string
	ConsumerGroup         string
}

func Load() (*Config, error) {
	cfg := &Config{
		HTTPAddr:       getEnv("HTTP_ADDR", ":8080"),
		GRPCAddr:       getEnv("GRPC_ADDR", ":9091"),
		LogLevel:       getEnv("LOG_LEVEL", "info"),
		ServiceName:    getEnv("OTEL_SERVICE_NAME", "trip-service"),
		ServiceVersion: getEnv("SERVICE_VERSION", "dev"),
		DatabaseURL:    getEnv("DATABASE_URL", ""),
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	durations := []struct {
		key string
		def string
		dst *time.Duration
	}{
		{"SHUTDOWN_TIMEOUT", "10s", &cfg.ShutdownTimeout},
		{"HTTP_READ_TIMEOUT", "5s", &cfg.HTTPReadTimeout},
		{"HTTP_READ_HEADER_TIMEOUT", "2s", &cfg.HTTPReadHeaderTimeout},
		{"HTTP_WRITE_TIMEOUT", "10s", &cfg.HTTPWriteTimeout},
		{"HTTP_IDLE_TIMEOUT", "60s", &cfg.HTTPIdleTimeout},
		{"DATABASE_MAX_CONN_LIFETIME", "30m", &cfg.DatabaseMaxConnLifetime},
		{"DATABASE_CONNECT_TIMEOUT", "5s", &cfg.DatabaseConnectTimeout},
		{"DATABASE_QUERY_TIMEOUT", "3s", &cfg.DatabaseQueryTimeout},
		{"POSITION_CHECK_INTERVAL", "30s", &cfg.PositionCheckInterval},
		{"POSITION_STALE_AFTER", "60s", &cfg.PositionStaleAfter},
		{"PUSH_REQUEST_TIMEOUT", "1s", &cfg.PushRequestTimeout},
	}
	for _, d := range durations {
		v, err := parseDuration(d.key, d.def)
		if err != nil {
			return nil, err
		}
		*d.dst = v
	}

	var err error
	cfg.DatabaseMaxConns, err = parseInt32(getEnv("DATABASE_MAX_CONNS", "10"), "DATABASE_MAX_CONNS")
	if err != nil {
		return nil, err
	}
	cfg.DatabaseMinConns, err = parseInt32(getEnv("DATABASE_MIN_CONNS", "2"), "DATABASE_MIN_CONNS")
	if err != nil {
		return nil, err
	}

	if cfg.DatabaseMaxConns < 1 {
		return nil, fmt.Errorf("DATABASE_MAX_CONNS must be >= 1")
	}
	if cfg.DatabaseMinConns < 0 {
		return nil, fmt.Errorf("DATABASE_MIN_CONNS must be >= 0")
	}
	if cfg.DatabaseMinConns > cfg.DatabaseMaxConns {
		return nil, fmt.Errorf("DATABASE_MIN_CONNS (%d) must not exceed DATABASE_MAX_CONNS (%d)",
			cfg.DatabaseMinConns, cfg.DatabaseMaxConns)
	}

	counts := []struct {
		key string
		def string
		dst *int
	}{
		{"POSITION_WORKERS", "4", &cfg.PositionWorkers},
		{"POSITION_QUEUE_SIZE", "100", &cfg.PositionQueueSize},
		{"POSITION_SCAN_BATCH_SIZE", "100", &cfg.PositionScanBatchSize},
	}
	for _, c := range counts {
		n, err := strconv.Atoi(getEnv(c.key, c.def))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.key, err)
		}
		if n <= 0 {
			return nil, fmt.Errorf("%s must be > 0", c.key)
		}
		*c.dst = n
	}

	for broker := range strings.SplitSeq(os.Getenv("BROKER_BROKERS"), ",") {
		if broker = strings.TrimSpace(broker); broker != "" {
			cfg.BrokerBrokers = append(cfg.BrokerBrokers, broker)
		}
	}
	cfg.TripEventsTopic = getEnv("TRIP_EVENTS_TOPIC", "trip.events.v1")
	cfg.TripCommandsTopic = getEnv("TRIP_COMMANDS_TOPIC", "trip.commands.v1")
	cfg.TripCommandsDLQTopic = getEnv("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq")
	cfg.ConsumerGroup = getEnv("CONSUMER_GROUP", "trip-service")

	cfg.PushGRPCAddr = os.Getenv("PUSH_GRPC_ADDR")
	raw := os.Getenv("PUSH_HTTP_URL")
	if raw == "" && cfg.PushGRPCAddr != "" {
		return cfg, nil
	}
	if raw == "" {
		return nil, fmt.Errorf("PUSH_HTTP_URL is required")
	}
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, fmt.Errorf("PUSH_HTTP_URL must be an absolute HTTP or HTTPS URL")
	}
	cfg.PushHTTPURL = endpoint

	return cfg, nil
}

func parseDuration(key, def string) (time.Duration, error) {
	v, err := time.ParseDuration(getEnv(key, def))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	if v <= 0 {
		return 0, fmt.Errorf("%s must be > 0", key)
	}
	return v, nil
}

func parseInt32(s, key string) (int32, error) {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return int32(n), nil
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}
