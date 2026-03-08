package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"test/database"
	"test/models"
	"test/utils"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// GetAllUsers godoc
// @Summary Get all users
// @Description Returns paginated list of users
// @Tags Users
// @Security CookieAuth
// @Produce json
// @Param page query int false "Page number"
// @Param size query int false "Page size"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /users [get]
func GetAllUsers() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()

		pageStr := c.DefaultQuery("page", "1")
		page, err := strconv.Atoi(pageStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid page"})
			return
		}

		sizeStr := c.DefaultQuery("size", "100")
		size, err := strconv.Atoi(sizeStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid size"})
			return
		}

		if page < 1 {
			page = 1
		}
		if size < 1 || size > 100 {
			size = 10
		}

		offset := (page - 1) * size

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get redis"})
			return
		}

		cacheKey := fmt.Sprintf("users:page=%d:size=%d", page, size)

		var resp gin.H

		if redisClient != nil {
			if cached, err := redisClient.Get(c, cacheKey).Result(); err == nil {
				if json.Unmarshal([]byte(cached), &resp) == nil {
					c.JSON(http.StatusOK, resp)
					return
				}
			}
		}

		query := db.Model(&models.User{})

		var totalCount int64
		if err := query.Count(&totalCount).Error; err != nil {
			log.Error().Err(err).Msg("Failed to count users")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to count users"})
			return
		}

		var users []models.User
		if err := query.Order("id").
			Limit(size).
			Offset(offset).
			Find(&users).Error; err != nil {

			log.Error().Err(err).Msg("Error finding users")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load users"})
			return
		}

		totalPages := (int(totalCount) + size - 1) / size

		resp = gin.H{
			"users":        users,
			"total_count":  totalCount,
			"total_pages":  totalPages,
			"current_page": page,
			"page_size":    size,
		}

		jsonResp, err := json.Marshal(resp)
		if err == nil {
			redisClient.Set(c, cacheKey, jsonResp, time.Hour)
		} else {
			log.Error().Err(err).Msg("Failed to serialize response for cache")
		}

		c.JSON(http.StatusOK, resp)
	}
}

// GetCurrentUser godoc
// @Summary Get current user
// @Description Returns authenticated user info
// @Tags Users
// @Security CookieAuth
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 401 {object} map[string]string "Unauthorized"
// @Router /me [get]
func GetCurrentUser(c *gin.Context) {
	claims, exists := c.Get("claims")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	userClaims := claims.(*models.Claims)

	c.JSON(http.StatusOK, gin.H{
		"name":  userClaims.Name,
		"role":  userClaims.Role,
		"email": userClaims.Email,
	})
}

// UpdateUserData godoc
// @Summary Update user
// @Description Updates user data
// @Tags Users
// @Security CookieAuth
// @Accept json
// @Produce json
// @Param input body models.UserUpdate true "User update data"
// @Success 200 {object} models.User
// @Failure 400 {object} map[string]string "Invalid input"
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 404 {object} map[string]string "User not found"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /me [put]
func UpdateUserData() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()

		id, exists := c.Get("id")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}

		var user models.User
		tx := db.Begin()
		if err := tx.First(&user, id).Error; err != nil {
			tx.Rollback()
			if errors.Is(err, gorm.ErrRecordNotFound) {
				log.Error().Err(err).Msgf("User not found by id: %v", id)
				c.JSON(404, gin.H{"error": "User is not exist"})
				return
			}
			log.Error().Err(err).Msgf("Error finding user by id: %v", id)
			c.JSON(500, gin.H{"error": "Failed to find user"})
			return
		}

		var req models.UserUpdate
		if err := c.ShouldBindJSON(&req); err != nil {
			log.Error().Err(err).Msg("Error binding json")
			c.JSON(400, gin.H{"error": "Invalid input"})
			return
		}

		hash, _ := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		user_password := string(hash)

		if err := tx.Model(&user).Updates(models.User{
			Name:     req.Name,
			Email:    req.Email,
			Password: user_password,
		}).Error; err != nil {
			tx.Rollback()
			log.Error().Err(err).Msgf("Error saving user with id: %v", id)
			c.JSON(500, gin.H{"error": "Failed to save user"})
			return
		}

		if err := tx.Commit().Error; err != nil {
			log.Error().Err(err).Msg("Commit failed for update user data")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Transaction failed"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get redis"})
			return
		}

		if redisClient != nil {
			utils.InvalidateCache(
				c,
				fmt.Sprintf("user:%d", id),
				"users:*",
			)
		}

		c.JSON(200, gin.H{"user": user})
	}
}

// DeleteUser godoc
// @Summary Delete user
// @Description Deletes user by ID
// @Tags Users
// @Security CookieAuth
// @Produce json
// @Param id path int true "User ID"
// @Success 204 "No Content"
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 404 {object} map[string]string "User not found"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /users/{id} [delete]
func DeleteUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()

		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			log.Error().Err(err).Msg("Failed to get id")
			c.JSON(http.StatusNotFound, gin.H{"error": "Invalid user id"})
			return
		}

		var user models.User
		tx := db.Begin()
		defer func() {
			if r := recover(); r != nil {
				tx.Rollback()
			}
		}()

		if err := tx.First(&user, id).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
			return
		}

		if err := tx.Delete(&user, id).Error; err != nil {
			tx.Rollback()
			log.Error().Err(err).Msgf("Error to delete user by id: %d", id)
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to delete user"})
			return
		}

		if err := tx.Commit().Error; err != nil {
			log.Error().Err(err).Msg("Commit failed for delete user")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Transaction failed"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get redis"})
			return
		}

		if redisClient != nil {
			utils.InvalidateCache(
				c,
				fmt.Sprintf("user:%d", id),
				"users:*",
			)
		}

		c.Status(http.StatusNoContent)
	}
}
