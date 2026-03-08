package database

import (
	"fmt"
	"os"
	"test/models"

	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
)

// Функция для вставки начальных данных, создание аккаунта администратора
func SeedUsers() error {
	var count int64

	if err := GORMDB.Model(&models.User{}).Count(&count).Error; err != nil {
		log.Error().Err(err).Str("component", "postgres").Msg("Failed to count users")
		return fmt.Errorf("failed to count users: %w", err)
	}

	if count == 0 {
		log.Info().Msg("No users found, inserting default owners")

		pass := os.Getenv("PASSWORD")

		if pass == "" {
			log.Error().Msg("Password env is not set")
			return fmt.Errorf("password is not set in env")
		}

		// Хэширование пароля
		hash, err := bcrypt.GenerateFromPassword([]byte(pass), 14)
		if err != nil {
			log.Error().Err(err).Msg("Error hashing password")
			return fmt.Errorf("Failed to hash password on start insertion")
		}

		users := []models.User{
			{
				Name:     "Ivan",
				Password: string(hash),
				Email:    "example@mail.com",
				Role:     "admin",
			},
		}

		if err := GORMDB.Create(&users).Error; err != nil {
			log.Error().Err(err).Str("component", "postgres").Msg("Error inserting default users")
			return fmt.Errorf("failed to insert default users: %w", err)
		}

		log.Info().Msg("✅ Default users successfully inserted")
	}

	return nil
}
