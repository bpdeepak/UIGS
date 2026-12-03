package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// HandleHealth reports liveness only, so Render's health check doesn't restart
// the service when a dependency is briefly down.
// GET /health
func HandleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "healthy", "service": "ingestion-service", "version": "2.0.0",
		"timestamp": time.Now().UTC(),
	})
}

// Check is one named dependency check.
type Check struct {
	Name string
	Fn   func(ctx context.Context) error
}

// HandleReadiness reports whether every dependency is reachable.
// GET /ready
func HandleReadiness(checks ...Check) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		status := http.StatusOK
		result := gin.H{}
		for _, ch := range checks {
			if err := ch.Fn(ctx); err != nil {
				status = http.StatusServiceUnavailable
				result[ch.Name] = "not_ready"
				continue
			}
			result[ch.Name] = "ready"
		}
		result["ready"] = status == http.StatusOK
		c.JSON(status, result)
	}
}
