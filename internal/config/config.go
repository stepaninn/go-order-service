package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
	"golang.org/x/crypto/bcrypt"
)

type Config struct {
	HTTPAddr        string `env:"HTTP_ADDR" envDefault:":8080"`
	GRPCAddr        string `env:"GRPC_ADDR" envDefault:":9090"`
	DB              DBConfig
	Auth            AuthConfig
	Worker          WorkerConfig
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
}

type DBConfig struct {
	DatabaseURL    string        `env:"DATABASE_URL,required,notEmpty"`
	DBMaxConns     int           `env:"DB_MAX_CONNS" envDefault:"10"`
	DBMaxIdleConns int           `env:"DB_MAX_IDLE_CONNS" envDefault:"5"`
	DBConnLifetime time.Duration `env:"DB_MAX_CONN_LIFETIME" envDefault:"30m"`
	DBQueryTimeout time.Duration `env:"DB_QUERY_TIMEOUT" envDefault:"3s"`
	DBPingTimeout  time.Duration `env:"DB_PING_TIMEOUT" envDefault:"5s"`
}

type AuthConfig struct {
	JWTSecret    string        `env:"JWT_SECRET,required,notEmpty"`
	JWTTTL       time.Duration `env:"JWT_TTL" envDefault:"15m"`
	Login        string        `env:"AUTH_LOGIN,required,notEmpty"`
	PasswordHash string        `env:"AUTH_PASSWORD_HASH,required,notEmpty"`
}

type WorkerConfig struct {
	WorkerCount     int           `env:"WORKER_COUNT" envDefault:"4"`
	WorkerQueueSize int           `env:"WORKER_QUEUE_SIZE" envDefault:"32"`
	WorkerTaskDelay time.Duration `env:"WORKER_TASK_DELAY" envDefault:"200ms"`
}

func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load .env: %w", err)
	}

	var cfg Config

	if err := env.Parse(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	return &cfg, nil
}

func (c Config) Validate() error {
	switch {
	case c.DB.DBMaxConns <= 0:
		return errors.New("DB_MAX_CONNS must be positive")

	case c.DB.DBMaxIdleConns < 0 || c.DB.DBMaxIdleConns > c.DB.DBMaxConns:
		return errors.New("invalid DB_MAX_IDLE_CONNS")

	case c.DB.DBConnLifetime <= 0:
		return errors.New("DB_MAX_CONN_LIFETIME must be positive")

	case c.DB.DBQueryTimeout <= 0:
		return errors.New("DB_QUERY_TIMEOUT must be positive")

	case c.DB.DBPingTimeout <= 0:
		return errors.New("DB_PING_TIMEOUT must be positive")

	case len(c.Auth.JWTSecret) < 32:
		return errors.New("JWT_SECRET must contain at least 32 bytes")
	case c.Auth.JWTTTL <= 0:
		return errors.New("JWT_TTL must be positive")
	case strings.TrimSpace(c.Auth.Login) == "":
		return errors.New("AUTH_LOGIN must be not empty")

	case c.Worker.WorkerCount <= 0:
		return errors.New("WORKER_COUNT must be positive")

	case c.Worker.WorkerQueueSize < 0:
		return errors.New("WORKER_QUEUE_SIZE must be non negative")

	case c.Worker.WorkerTaskDelay < 0:
		return errors.New("WORKER_TASK_DELAY must be non negative")

	case c.ShutdownTimeout <= 0:
		return errors.New("SHUTDOWN_TIMEOUT must be positive")
	}

	if _, err := bcrypt.Cost([]byte(c.Auth.PasswordHash)); err != nil {
		return errors.New("AUTH_PASSWORD_HASH must be a valid bcrypt hash")
	}

	return nil
}
