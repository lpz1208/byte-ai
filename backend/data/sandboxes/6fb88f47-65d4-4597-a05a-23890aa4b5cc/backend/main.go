package main

import (
	"log"
	"rain-backend/handlers"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func main() {
	// 创建 Gin 路由
	r := gin.Default()

	// 配置 CORS
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"GET", "POST", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	}))

	// API 路由
	api := r.Group("/api")
	{
		// AI 自然语言理解
		api.POST("/navigation/understand", handlers.UnderstandNavigation)

		// 健康检查
		api.GET("/health", func(c *gin.Context) {
			c.JSON(200, gin.H{"status": "ok"})
		})
	}

	// 静态文件服务（开发用）
	r.Static("/static", "./static")

	log.Println("🚀 AI 服务启动在 :8080")
	log.Println("📝 仅提供自然语言理解功能")
	r.Run(":8080")
}
