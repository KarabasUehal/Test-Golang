package handlers_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"test/database"
	"test/handlers"
	"test/middleware"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
)

func TestMain(m *testing.M) {

	err := godotenv.Load(".env.test")
	if err != nil {
		fmt.Printf("Warning: failed to load .env.test: %v\n", err)
	}

	gin.SetMode(gin.TestMode)

	// Запуск всех тестов
	code := m.Run()

	database.ClosePostgreSQL()
	database.CloseRedis()

	os.Exit(code)
}

func setupTestRouter() *gin.Engine {
	if err := database.InitDB(); err != nil {
		panic("failed to init test DB: " + err.Error())
	}
	if err := database.InitRedis(); err != nil {
		panic("failed to init test Redis: " + err.Error())
	}

	r := gin.Default()

	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"http://localhost", "http://localhost:3000", "http://127.0.0.1:3000"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))

	r.Use(gin.Logger())
	r.Use(middleware.Recovery())

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "ok",
			"time":   time.Now(),
		})
	})

	auth := r.Group("/auth")
	{
		auth.POST("/login", handlers.Login)
		auth.POST("/register", handlers.Register)
		auth.POST("/logout", handlers.Logout)
	}

	api := r.Group("/")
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

	return r
}

func cleanupDB() {
	database.ClosePostgreSQL()
	database.CloseRedis()
}

func registerAndLogin(t *testing.T, router *gin.Engine) (string, int) {
	registerBody := []byte(`{
		"email":    "testuser@example.com",
		"password": "StrongPass123!",
		"name":     "Test User"
	}`)

	req, _ := http.NewRequest("POST", "/auth/register", bytes.NewBuffer(registerBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("register failed: %d %s", w.Code, w.Body.String())
	}

	loginBody := []byte(`{
		"email":    "testuser@example.com",
		"password": "StrongPass123!"
	}`)

	req, _ = http.NewRequest("POST", "/auth/login", bytes.NewBuffer(loginBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", w.Code, w.Body.String())
	}

	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("cannot unmarshal login response: %v", err)
	}

	if resp.Token == "" {
		t.Fatal("token not returned after login")
	}

	return resp.Token, w.Code
}

func TestHealthCheck(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	req, _ := http.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &body)

	assert.Equal(t, "ok", body["status"])
	assert.NotEmpty(t, body["time"])
}

func TestRegisterSuccess(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	body := []byte(`{
		"email":    "newuser@example.com",
		"password": "StrongPass123!",
		"name":     "New User"
	}`)

	req, _ := http.NewRequest("POST", "/auth/register", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)

	assert.Contains(t, resp, "id")
	assert.Equal(t, "newuser@example.com", resp["email"])
}

func TestLoginSuccess(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	registerBody := []byte(`{
		"email":    "loginuser@example.com",
		"password": "StrongPass123!",
		"name":     "Login User"
	}`)
	req, _ := http.NewRequest("POST", "/auth/register", bytes.NewBuffer(registerBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusCreated, w.Code)

	loginBody := []byte(`{
		"email":    "loginuser@example.com",
		"password": "StrongPass123!"
	}`)
	req, _ = http.NewRequest("POST", "/auth/login", bytes.NewBuffer(loginBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Token string `json:"token"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)

	assert.NotEmpty(t, resp.Token)
}

func TestCreateTaskSuccess(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	token, _ := registerAndLogin(t, router)

	headers := map[string]string{"Authorization": "Bearer " + token}

	body := []byte(`{
		"title":       "Buy groceries",
		"description": "Milk, bread, eggs",
		"status":      "pending"
	}`)

	req, _ := http.NewRequest("POST", "/tasks", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", headers["Authorization"])

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var task map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &task)

	assert.NotZero(t, task["id"])
	assert.Equal(t, "Buy groceries", task["title"])
	assert.Equal(t, "pending", task["status"])
}

func TestGetMyTasksSuccess(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	token, _ := registerAndLogin(t, router)
	headers := map[string]string{"Authorization": "Bearer " + token}

	for _, title := range []string{"Task A", "Task B"} {
		body := []byte(`{"title":"` + title + `","status":"pending"}`)
		req, _ := http.NewRequest("POST", "/tasks", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", headers["Authorization"])
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusCreated, w.Code)
	}

	req, _ := http.NewRequest("GET", "/tasks", nil)
	req.Header.Set("Authorization", headers["Authorization"])
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var tasks []map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &tasks)

	assert.Len(t, tasks, 2)
	assert.Equal(t, "Task A", tasks[0]["title"])
	assert.Equal(t, "Task B", tasks[1]["title"])
}

func TestFilterTasksByStatus(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	token, _ := registerAndLogin(t, router)
	headers := map[string]string{"Authorization": "Bearer " + token}

	tasksData := []struct {
		title  string
		status string
	}{
		{"Task Pending 1", "pending"},
		{"Task Completed", "completed"},
		{"Task Pending 2", "pending"},
	}

	for _, td := range tasksData {
		body := []byte(`{"title":"` + td.title + `","status":"` + td.status + `"}`)
		req, _ := http.NewRequest("POST", "/tasks", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", headers["Authorization"])
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusCreated, w.Code)
	}

	req, _ := http.NewRequest("GET", "/tasks?status=completed", nil)
	req.Header.Set("Authorization", headers["Authorization"])
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var tasks []map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &tasks)

	assert.Len(t, tasks, 1)
	assert.Equal(t, "completed", tasks[0]["status"])
	assert.Equal(t, "Task Completed", tasks[0]["title"])
}

func TestUnauthorizedOnProtectedRoutes(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	routes := []string{
		"GET /tasks",
		"POST /tasks",
		"GET /me",
		"PUT /me",
		"GET /users",
	}

	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			methodPath := bytes.Split([]byte(route), []byte(" "))
			method := string(methodPath[0])
			path := string(methodPath[1])

			req, _ := http.NewRequest(method, path, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, http.StatusUnauthorized, w.Code, "route should be protected: "+route)
		})
	}
}

func TestGetCurrentUserAfterLogin(t *testing.T) {
	router := setupTestRouter()
	defer cleanupDB()

	token, _ := registerAndLogin(t, router)
	headers := map[string]string{"Authorization": "Bearer " + token}

	req, _ := http.NewRequest("GET", "/me", nil)
	req.Header.Set("Authorization", headers["Authorization"])
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var user map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &user)

	assert.Equal(t, "testuser@example.com", user["email"])
	assert.Equal(t, "Test User", user["name"])
}
