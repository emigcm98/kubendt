package main

import (
	"os"
	"strings"
	"time"

	"kubendt/handlers"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

const defaultOrigin = "http://localhost:3000"

// allowedOrigins reads CORS_ALLOWED_ORIGINS, a comma-separated list, the
// development frontend when it names none.
func allowedOrigins(value string) []string {
	var origins []string
	for _, part := range strings.Split(value, ",") {
		if origin := strings.TrimSpace(part); origin != "" {
			origins = append(origins, origin)
		}
	}
	if len(origins) == 0 {
		return []string{defaultOrigin}
	}
	return origins
}

// useCORS refuses a request whose Origin is neither the backend's own host
// nor in the list, sockets included, and hands the list to the sockets'
// own check.
func useCORS(router *gin.Engine) {
	origins := allowedOrigins(os.Getenv("CORS_ALLOWED_ORIGINS"))
	handlers.SetSocketOrigins(origins)
	router.Use(cors.New(cors.Config{
		AllowOrigins:     origins,
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization", handlers.EditHeader},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))
}
