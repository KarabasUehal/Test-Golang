package handlers

import (
	"context"
	"regexp"
	"test/database"
	"test/middleware"
	"test/models"

	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
)

var (
	latinRegex    = regexp.MustCompile(`^[a-zA-Z0-9]+$`) // Для валидации
	cyrillicRegex = regexp.MustCompile(`^[а-яА-ЯёЁіІїЇєЄґҐ\s-]+$`)
)

// Register godoc
// @Summary Register new user
// @Description Creates a new user account and returns auth cookie
// @Tags Auth
// @Accept json
// @Produce json
// @Param input body models.Register true "User registration data"
// @Success 200 {object} map[string]string "Registered successfully"
// @Failure 400 {object} map[string]string "Invalid input"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /auth/register [post]
func Register(c *gin.Context) {
	var user models.User
	var input models.Register
	db := database.GetGormDB()
	if err := c.ShouldBindJSON(&input); err != nil {
		log.Error().Err(err).Msg("Failed to bind json")
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	user.Name = strings.TrimSpace(input.Name)
	user.Password = strings.TrimSpace(input.Password)
	user.Email = strings.TrimSpace(input.Email)

	if strings.ContainsAny(user.Name, "<>\"';&") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid input of name"})
		return
	}

	if len(user.Name) < 6 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Name is too short"})
		return
	}

	if len(user.Password) < 6 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password too short"})
		return
	}

	if !latinRegex.MatchString(user.Password) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be latin only"})
		return
	}

	if !strings.Contains(user.Email, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid email"})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(user.Password), 14) // Хешируем пароль
	if err != nil {
		log.Error().Err(err).Msg("Failed to hash password")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error of hashing password"})
		return
	}

	user.Password = string(hashedPassword) // Устанавливаем для пароля пользователя хешированное значение
	user.Role = "client"                   // По умолчанию регистрируется аккаунт только на правах клиента

	tx := db.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err := tx.Create(&user).Error; err != nil {
		tx.Rollback()
		log.Error().Err(err).Msg("Failed to create user")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error while creating user"})
		return
	}

	if err := tx.Commit().Error; err != nil {
		log.Error().Err(err).Msg("Commit failed for registeration")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Transaction failed"})
		return
	}

	log.Info().Str("user_name", user.Name).Msg("Create user")

	expirationTime := time.Now().Add(24 * time.Hour)
	claims := &models.Claims{
		Name: user.Name,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expirationTime), // Валидация токена на 24 часа
		},
		Role:   user.Role,
		Email:  user.Email,
		UserID: user.ID,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(middleware.JwtKey)
	if err != nil {
		log.Error().Err(err).Msg("Failed to sign token")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sign token"})
	}

	secure := false // Так как dev среда
	sameSite := http.SameSiteLaxMode

	http.SetCookie(c.Writer, &http.Cookie{
		Name:     "auth_token",
		Value:    tokenString,
		Path:     "/",
		Domain:   "",
		MaxAge:   3600 * 24,
		Secure:   secure,
		HttpOnly: true,
		SameSite: sameSite,
	})

	c.JSON(http.StatusOK, gin.H{"message": "Registered successfully"})

}

// Login godoc
// @Summary Login user
// @Description Authenticates user and sets JWT cookie
// @Tags Auth
// @Accept json
// @Produce json
// @Param input body models.Login true "User login credentials"
// @Success 200 {object} map[string]string "Logged in"
// @Failure 400 {object} map[string]string "Invalid input"
// @Failure 401 {object} map[string]string "Invalid credentials"
// @Failure 429 {object} map[string]string "Too many login attempts"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /auth/login [post]
func Login(c *gin.Context) {
	var user models.User
	var input models.Login

	db := database.GetGormDB()
	redisClient, err := database.GetRedis()
	if err != nil {
		log.Error().Err(err).Msg("Error getting redis")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get redis"})
		return
	}
	ctx := context.Background()

	if err := c.ShouldBindJSON(&input); err != nil {
		log.Error().Err(err).Msg("Failed to bind json")
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	attemptsKey := "login_attempts:" + input.Email
	attempts, err := redisClient.Get(ctx, attemptsKey).Int()
	if err != nil && err != redis.Nil {
		log.Error().Err(err).Msg("Redis error")
	}

	if attempts >= 5 {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many attempts"})
		return
	}

	redisClient.Incr(ctx, attemptsKey)
	redisClient.Expire(ctx, attemptsKey, time.Hour)

	input.Email = strings.TrimSpace(input.Email) // Удаляем пробелы
	if strings.ContainsAny(input.Email, "<>\"';&") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid login input"})
		return
	}

	if err := db.Where("email = ?", input.Email).First(&user).Error; err != nil {
		log.Error().Err(err).Msg("Error to find user")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(input.Password)); err != nil {
		log.Error().Err(err).Msg("Invalid credentials")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}

	expirationTime := time.Now().Add(24 * time.Hour)
	claims := &models.Claims{
		Email: input.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expirationTime),
		},
		Role:   user.Role,
		Name:   user.Name,
		UserID: user.ID,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(middleware.JwtKey)
	if err != nil {
		log.Error().Err(err).Msg("Invalid token")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Wrong token"})
		c.Abort()
		return
	}

	redisClient.Del(ctx, attemptsKey)

	secure := false
	sameSite := http.SameSiteLaxMode

	http.SetCookie(c.Writer, &http.Cookie{
		Name:     "auth_token",
		Value:    tokenString,
		Path:     "/",
		Domain:   "",
		MaxAge:   3600 * 24,
		Secure:   secure,
		HttpOnly: true,
		SameSite: sameSite,
	})

	c.JSON(http.StatusOK, gin.H{"message": "Logged in"})
}

// Logout godoc
// @Summary Logout user
// @Description Removes authentication cookie
// @Tags Auth
// @Produce json
// @Success 200 {object} map[string]string "Logged out"
// @Router /auth/logout [post]
func Logout(c *gin.Context) {
	secure := false
	sameSite := http.SameSiteLaxMode

	http.SetCookie(c.Writer, &http.Cookie{
		Name:     "auth_token",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	})

	c.JSON(http.StatusOK, gin.H{"message": "Logged out"})
}

/* Для определния среды : разработка или прод. Оставил на всякий
func cookieConfig() (bool, http.SameSite) {
	if os.Getenv("ENV") == "tunnel" || os.Getenv("ENV") == "prod" {
		return true, http.SameSiteNoneMode
	}
	return false, http.SameSiteLaxMode
}
*/
