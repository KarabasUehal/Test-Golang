package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"test/database"
	_ "test/docs"
	"test/handlers"
	"test/middleware"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// @securityDefinitions.apikey CookieAuth
// @in cookie
// @name auth_token
// @title Task Manager API
// @version 1.0
// @description Simple task manager API
// @host localhost:8080
// @BasePath /
func main() {

	log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr}) // Настройка глобального логгера на стандартный поток ошибок

	if err := database.InitDB(); err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize PostgreSQL")
	}

	if err := database.InitRedis(); err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize Redis")
	}

	redisClient, err := database.GetRedis() // Получение клиента Redis
	if err != nil {
		log.Fatal().Err(err).Msg("Redis not initialized")
	}

	router := gin.Default()

	rest_port := os.Getenv("REST_PORT")

	httpServer := &http.Server{
		Addr:         ":" + rest_port,
		Handler:      router,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	router.Use(cors.New(cors.Config{
		AllowOrigins: []string{
			"http://localhost",
			"http://localhost:3000",
			"http://localhost:8080",
			"http://127.0.0.1:3000",
		},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))
	router.Use(gin.Logger())
	router.Use(middleware.Recovery())

	router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"status": "ok",
			"time":   time.Now(),
		})
	})

	auth := router.Group("/auth")
	{
		auth.POST("/login", handlers.Login)
		auth.POST("/register", handlers.Register)
		auth.POST("/logout", handlers.Logout)
	}

	// Защищённые роуты с JWT
	api := router.Group("/")
	api.Use(middleware.AuthMiddleware())

	api.GET("/users", middleware.AdminOnly(), handlers.GetAllUsers())
	api.GET("/me", handlers.GetCurrentUser)
	api.PUT("/me", handlers.UpdateUserData())
	api.DELETE("/users/:id", middleware.AdminOnly(), handlers.DeleteUser())

	api.GET("/tasks/:id", handlers.GetTask())
	api.GET("/tasks", handlers.GetMyTasks())
	api.POST("/tasks", handlers.AddTask())
	api.PUT("/tasks/:id", handlers.UpdateTask())
	api.DELETE("/tasks/:id", handlers.DeleteTask())

	log.Info().Msgf("REST server running on :%s", rest_port)

	go func() { // Запуск HTTP-сервера в горутине
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("Failed to serve REST")
		}
	}()

	// Graceful shutdown
	sigChan := make(chan os.Signal, 1) // Создание канала для получения сигналов двух видов сигналов - от os и от Docker
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan
	log.Info().Msg("Received shutdown signal. Initiating graceful shutdown...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // Graceful shutdown HTTP-сервера
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("Failed to shutdown HTTP server gracefully")
	} else {
		log.Info().Msg("HTTP server stopped")
	}

	if err := redisClient.Close(); err != nil { // Закрытие соединения с Redis
		log.Error().Err(err).Msg("Failed to close Redis connection")
	} else {
		log.Info().Msg("Redis connection closed")
	}

	if err := database.ClosePostgreSQL(); err != nil { // Закрытие соединения с базой данных
		log.Error().Err(err).Msg("Failed to close database connection")
	} else {
		log.Info().Msg("Database connection closed")
	}

	log.Info().Msg("Server shutdown complete")
}
