package web

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/user/anime-tip/internal/scheduler"
)

func (h *Handler) TriggerCheck(c *gin.Context) {
	// 同步执行：检查结果直接反映在响应里，失败时前端可展示具体原因。
	// 撞上正在执行的检查（定时轮叠加或连点）返回 409 冲突——
	// 这是并发保护，不是检查失败，页面不应误导用户。
	if err := h.scheduler.CheckUpdates(); err != nil {
		if errors.Is(err, scheduler.ErrCheckInProgress) {
			c.JSON(http.StatusConflict, gin.H{"error": "检查正在进行中，请稍候再试"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "检查完成"})
}
