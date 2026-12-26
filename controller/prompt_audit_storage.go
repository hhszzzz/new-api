package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetPromptAuditStorage(c *gin.Context) {
	stats, err := service.GetPromptAuditStorageStats(c.Request.Context())
	if err != nil {
		logger.LogError(c, "prompt audit storage statistics failed: "+err.Error())
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Prompt audit storage statistics are unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}
