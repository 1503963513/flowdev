package auth

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	defaultDBMaxOpenConns = 40
	maxConfiguredDBConns  = 1000
)

type databasePoolConfig struct {
	MaxOpen int
	MaxIdle int
}

// loadDatabasePoolConfig bounds the per-process connection pool. PostgreSQL's
// stock max_connections is 100 and reserves connections for maintenance, so an
// unbounded pool can fail login and task bursts even when the CPU has capacity.
func loadDatabasePoolConfig() (databasePoolConfig, error) {
	cfg := databasePoolConfig{MaxOpen: defaultDBMaxOpenConns}
	rawOpen := strings.TrimSpace(os.Getenv("DB_MAX_OPEN_CONNS"))
	if rawOpen != "" {
		value, err := strconv.Atoi(rawOpen)
		if err != nil || value < 1 || value > maxConfiguredDBConns {
			return cfg, fmt.Errorf("DB_MAX_OPEN_CONNS must be an integer between 1 and %d", maxConfiguredDBConns)
		}
		cfg.MaxOpen = value
	}
	cfg.MaxIdle = cfg.MaxOpen
	rawIdle := strings.TrimSpace(os.Getenv("DB_MAX_IDLE_CONNS"))
	if rawIdle != "" {
		value, err := strconv.Atoi(rawIdle)
		if err != nil || value < 0 || value > cfg.MaxOpen {
			return cfg, errors.New("DB_MAX_IDLE_CONNS must be an integer between 0 and DB_MAX_OPEN_CONNS")
		}
		cfg.MaxIdle = value
	}
	return cfg, nil
}
