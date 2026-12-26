package config

import (
	"errors"
	"fmt"
	"github.com/joho/godotenv"
	"github.com/sthits123/tomato/internal/constants"
	"os"
	"strconv"
)

type Config struct {
	DatabaseURL          string
	JWTSecret            string
	PaymentWebhookSecret string
	RedisURL             string
	Port                 string
	AssignmentRadiusKM   float64
	EnableEvalActors     bool
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}

	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		return Config{}, fmt.Errorf("JWT_SECRET is required")
	}
	webhookSecret := os.Getenv("PAYMENT_WEBHOOK_SECRET")
	if webhookSecret == "" {
		return Config{}, fmt.Errorf("PAYMENT_WEBHOOK_SECRET is required")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = constants.DefaultServerPort
	}

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = constants.DefaultRedisURL
	}

	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return Config{}, fmt.Errorf("PORT must be an integer between 1 and 65535")
	}

	assignmentRadius := constants.DefaultAssignKM
	if value := os.Getenv("ASSIGNMENT_RADIUS_KM"); value != "" {
		assignmentRadius, err = strconv.ParseFloat(value, 64)
		if err != nil || assignmentRadius <= 0 {
			return Config{}, fmt.Errorf("ASSIGNMENT_RADIUS_KM must be greater than zero")
		}
	}

	enableEvalActors := false
	if value := os.Getenv("ENABLE_EVAL_ACTORS"); value != "" {
		enableEvalActors, err = strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("ENABLE_EVAL_ACTORS must be true or false")
		}
	}

	return Config{
		DatabaseURL:          databaseURL,
		JWTSecret:            jwtSecret,
		PaymentWebhookSecret: webhookSecret,
		RedisURL:             redisURL,
		Port:                 port,
		AssignmentRadiusKM:   assignmentRadius,
		EnableEvalActors:     enableEvalActors,
	}, nil
}
