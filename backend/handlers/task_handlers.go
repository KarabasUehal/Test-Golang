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
	"gorm.io/gorm"
)

// GetMyTasks godoc
// @Summary Get user tasks
// @Description Returns paginated list of tasks for current user
// @Tags Tasks
// @Security CookieAuth
// @Produce json
// @Param page query int false "Page number"
// @Param size query int false "Page size"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /tasks [get]
func GetMyTasks() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()

		id, exists := c.Get("id")
		if !exists {
			c.JSON(400, gin.H{"error": "Unauthorized"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(500, gin.H{"error": "Failed to get redis"})
			return
		}

		pageStr := c.DefaultQuery("page", "1")
		page, err := strconv.Atoi(pageStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "invalid page"})
			return
		}

		sizeStr := c.DefaultQuery("size", "100")
		size, err := strconv.Atoi(sizeStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "invalid size"})
			return
		}

		if page < 1 {
			page = 1
		}
		if size < 1 || size > 100 {
			size = 10
		}

		offset := (page - 1) * size

		cacheKey := fmt.Sprintf("tasks:user:%v:page=%d:size=%d", id, page, size)

		var resp gin.H

		if redisClient != nil {
			if cached, err := redisClient.Get(c, cacheKey).Result(); err == nil {
				if json.Unmarshal([]byte(cached), &resp) == nil {
					c.JSON(http.StatusOK, resp)
					return
				}
			}
		}

		var tasks []models.Task
		if err := db.Where("user_id = ?", id).
			Order("id").
			Limit(size).
			Offset(offset).Find(&tasks).Error; err != nil {
			log.Error().Err(err).Msgf("Error finding task by user id: %v", id)
			c.JSON(500, gin.H{"error": "Failed to find task"})
			return
		}

		resp = gin.H{
			"tasks": tasks,
			"page":  page,
			"size":  size,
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

// GetTask godoc
// @Summary Get task
// @Description Returns task by ID
// @Tags Tasks
// @Security CookieAuth
// @Produce json
// @Param id path int true "Task ID"
// @Success 200 {object} models.Task
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 404 {object} map[string]string "Task not found"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /tasks/{id} [get]
func GetTask() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()

		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			log.Error().Err(err).Msgf("Invalid input id: %v", id)
			c.JSON(400, gin.H{"error": "Invalid id"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(500, gin.H{"error": "Failed to get redis"})
			return
		}

		cacheKey := fmt.Sprintf("tasks:%d", id)

		var resp gin.H

		if redisClient != nil {
			if cached, err := redisClient.Get(c, cacheKey).Result(); err == nil {
				if json.Unmarshal([]byte(cached), &resp) == nil {
					c.JSON(http.StatusOK, resp)
					return
				}
			}
		}

		var task models.Task
		userID, _ := c.Get("id")
		if err := db.Where("id = ? AND user_id = ?", id, userID).First(&task).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				log.Error().Err(err).Msgf("Task is not found by id: %v", id)
				c.JSON(404, gin.H{"error": "Task does not exist"})
				return
			}
			log.Error().Err(err).Msgf("Error finding task by id: %v", id)
			c.JSON(500, gin.H{"error": "Failed to find task"})
			return
		}

		resp = gin.H{"task": task}

		respBytes, _ := json.Marshal(resp)

		redisClient.Set(c, cacheKey, respBytes, 30*time.Minute)

		c.JSON(http.StatusOK, gin.H{"task": task})
	}
}

// AddTask godoc
// @Summary Create task
// @Description Creates new task
// @Tags Tasks
// @Security CookieAuth
// @Accept json
// @Produce json
// @Param input body models.TaskInput true "Task data"
// @Success 200 {object} models.Task
// @Failure 400 {object} map[string]string "Invalid input"
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /tasks [post]
func AddTask() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()
		var req models.TaskInput

		if err := c.ShouldBindJSON(&req); err != nil {
			log.Error().Err(err).Msg("Error binding json")
			c.JSON(400, gin.H{"error": "Invalid input"})
			return
		}

		userID, ok := c.Get("id")
		if !ok {
			log.Warn().Msg("Unknown user")
			c.JSON(403, gin.H{"warning": "current user id is not defined"})
			return
		}

		userIDValue, ok := userID.(uint)
		if !ok {
			log.Warn().Msg("Invalid user id type")
			c.JSON(500, gin.H{"error": "invalid user id"})
			return
		}

		task_user_id := userIDValue

		role, _ := c.Get("role")
		if role == "owner" {
			var targetUser models.User
			if err := db.First(&targetUser, req.UserID).Error; err != nil {
				log.Error().Err(err).Msgf("Error finding user with id: %d", req.UserID)
				c.JSON(404, gin.H{"error": "user not found"})
				return
			}
			task_user_id = req.UserID
		}

		task := models.Task{
			Title:       req.Title,
			Description: req.Description,
			Status:      req.Status,
			UserID:      task_user_id,
		}

		if err := db.Create(&task).Error; err != nil {
			log.Error().Err(err).Msg("Error creating task")
			c.JSON(500, gin.H{"error": "Failed to create task"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(500, gin.H{"error": "Failed to get redis"})
			return
		}

		if redisClient != nil {
			utils.InvalidateCache(c, "tasks:*")
		}

		c.JSON(http.StatusCreated, gin.H{"task": task})
	}
}

// UpdateTask godoc
// @Summary Update task
// @Description Updates existing task
// @Tags Tasks
// @Security CookieAuth
// @Accept json
// @Produce json
// @Param id path int true "Task ID"
// @Param input body models.TaskEditInput true "Task update data"
// @Success 200 {object} models.Task
// @Failure 400 {object} map[string]string "Invalid input"
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 404 {object} map[string]string "Task not found"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /tasks/{id} [put]
func UpdateTask() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()
		var req models.TaskEditInput

		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			log.Error().Err(err).Msg("Invalid input id")
			c.JSON(400, gin.H{"error": "Invalid id"})
			return
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			log.Error().Err(err).Msg("Error binding json")
			c.JSON(400, gin.H{"error": "Invalid input"})
			return
		}

		var task models.Task
		tx := db.Begin()
		if err := tx.First(&task, id).Error; err != nil {
			tx.Rollback()
			if errors.Is(err, gorm.ErrRecordNotFound) {
				log.Error().Err(err).Msgf("Task is not found by id: %v", id)
				c.JSON(404, gin.H{"error": "Task does not exist"})
				return
			}
			log.Error().Err(err).Msgf("Error finding task by id: %v", id)
			c.JSON(500, gin.H{"error": "Failed to find task"})
			return
		}

		userIDRaw, _ := c.Get("id")
		userID := userIDRaw.(uint)

		role, _ := c.Get("role")

		if role != "owner" && task.UserID != userID {
			c.JSON(403, gin.H{"error": "forbidden"})
			return
		}

		if err := db.Model(&task).Updates(models.Task{
			Title:       req.Title,
			Description: req.Description,
			Status:      req.Status,
		}).Error; err != nil {
			log.Error().Err(err).Msg("Error updating task")
			c.JSON(500, gin.H{"error": "Failed to update task"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(500, gin.H{"error": "Failed to get redis"})
			return
		}

		if redisClient != nil {
			utils.InvalidateCache(c, "tasks:*", fmt.Sprintf("tasks:user:%d", task.UserID))
		}

		c.JSON(http.StatusOK, gin.H{"task": task})
	}
}

// DeleteTask godoc
// @Summary Delete task
// @Description Deletes task by ID
// @Tags Tasks
// @Security CookieAuth
// @Produce json
// @Param id path int true "Task ID"
// @Success 204 "No Content"
// @Failure 401 {object} map[string]string "Unauthorized"
// @Failure 404 {object} map[string]string "Task not found"
// @Failure 500 {object} map[string]string "Internal server error"
// @Router /tasks/{id} [delete]
func DeleteTask() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := database.GetGormDB()

		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			log.Error().Err(err).Msgf("Invalid input id: %v", id)
			c.JSON(400, gin.H{"error": "Invalid id"})
			return
		}

		var task models.Task
		tx := db.Begin()
		if err := tx.First(&task, id).Error; err != nil {
			tx.Rollback()
			if errors.Is(err, gorm.ErrRecordNotFound) {
				log.Error().Err(err).Msgf("Task is not found by id: %v", id)
				c.JSON(404, gin.H{"error": "Task does not exist"})
				return
			}
			log.Error().Err(err).Msgf("Error finding task by id: %v", id)
			c.JSON(500, gin.H{"error": "Failed to find task"})
			return
		}

		userIDRaw, _ := c.Get("id")
		userID := userIDRaw.(uint)

		role, _ := c.Get("role")

		if role != "owner" && task.UserID != userID {
			c.JSON(403, gin.H{"error": "forbidden"})
			return
		}

		if err := tx.Delete(&task).Error; err != nil {
			tx.Rollback()
			log.Error().Err(err).Msg("Error deleting task")
			c.JSON(500, gin.H{"error": "Failed to delete task"})
			return
		}

		if err := tx.Commit().Error; err != nil {
			log.Error().Err(err).Msg("Commit failed for delete user data")
			c.JSON(500, gin.H{"error": "Transaction failed"})
			return
		}

		redisClient, err := database.GetRedis()
		if err != nil {
			log.Error().Err(err).Msg("Error getting redis")
			c.JSON(500, gin.H{"error": "Failed to get redis"})
			return
		}

		if redisClient != nil {
			utils.InvalidateCache(c, "tasks:*", fmt.Sprintf("tasks:user:%d", id))
		}

		c.Status(204)
	}
}
