package models

import "github.com/golang-jwt/jwt/v4"

type Claims struct {
	Name string `json:"name"`
	jwt.RegisteredClaims
	Role   string `json:"role"`
	Email  string `json:"email"`
	UserID uint   `json:"id"`
}

type Register struct {
	Name     string `json:"name" binding:"required,min=3,max=50"`
	Password string `json:"password" binding:"required,min=6"`
	Email    string `json:"email" binding:"required"`
}

type Login struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required,min=6"`
}
