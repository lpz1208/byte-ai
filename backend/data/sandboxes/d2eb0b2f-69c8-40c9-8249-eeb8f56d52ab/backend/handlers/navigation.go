package handlers

import (
	"rain-backend/models"
	"strings"

	"github.com/gin-gonic/gin"
)

// UnderstandNavigationRequest AI 理解请求
type UnderstandNavigationRequest struct {
	Query string `json:"query" binding:"required"`
}

// UnderstandNavigationResponse AI 理解响应
type UnderstandNavigationResponse struct {
	Start      *models.Location `json:"start,omitempty"`
	End        *models.Location `json:"end,omitempty"`
	Intent     string           `json:"intent"`     // navigate, search, info
	Mode       string           `json:"mode"`       // shortest, shadiest, flood, coolest
 Confidence  float64          `json:"confidence"`
	Message    string           `json:"message"`
	Suggestions []string        `json:"suggestions,omitempty"`
}

// CalculateRouteRequest 路径计算请求
type CalculateRouteRequest struct {
	StartID string `json:"startId"`
	EndID   string `json:"endId"`
	Mode    string `json:"mode"` // shortest, shadiest, flood, coolest
}

// UnderstandNavigation 自然语言导航理解
func UnderstandNavigation(c *gin.Context) {
	var req UnderstandNavigationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "请求格式错误"})
		return
	}

	query := strings.TrimSpace(req.Query)
	response := parseNavigationQuery(query)

	c.JSON(200, response)
}

// parseNavigationQuery 解析自然语言查询
func parseNavigationQuery(query string) UnderstandNavigationResponse {
	query = strings.ToLower(query)

	// 提取意图和关键词
	intent := "navigate"
	mode := "shortest"

	// 检测导航模式
	if strings.Contains(query, "遮荫") || strings.Contains(query, "阴凉") {
		mode = "shadiest"
	} else if strings.Contains(query, "积水") || strings.Contains(query, "防涝") {
		mode = "flood"
	} else if strings.Contains(query, "凉爽") || strings.Contains(query, "凉快") {
		mode = "coolest"
	}

	// 检测活动类型
	activityKeywords := map[string][]string{
		"sports":   {"打球", "篮球", "运动", "健身", "跑步"},
		"study":    {"上课", "学习", "图书馆", "自习"},
		"food":     {"吃饭", "餐厅", "食堂", "用餐"},
		"shopping": {"买水", "购物", "超市", "便利店"},
		"dorm":     {"宿舍", "回寝", "睡觉"},
	}

	var detectedActivity string
	for activity, keywords := range activityKeywords {
		for _, kw := range keywords {
			if strings.Contains(query, kw) {
				detectedActivity = activity
				break
			}
		}
	}

	// 搜索相关地点
	locations := models.SearchLocations(query)

	// 尝试识别起点和终点
	var start, end *models.Location

	// 常见起点识别
	if strings.Contains(query, "从") {
		// 提取"从X到Y"模式
		parts := strings.Split(query, "从")
		if len(parts) > 1 {
			subParts := strings.Split(parts[1], "到")
			if len(subParts) == 2 {
				startName := strings.TrimSpace(subParts[0])
				endName := strings.TrimSpace(subParts[1])

				// 查找起点
				startResults := models.SearchLocations(startName)
				if len(startResults) > 0 {
					start = &startResults[0]
				}

				// 查找终点
				endResults := models.SearchLocations(endName)
				if len(endResults) > 0 {
					end = &endResults[0]
				}
			}
		}
	}

	// 如果没有明确起点，使用当前位置（正心楼）
	if start == nil && len(locations) > 0 {
		defaultStart := models.Location{
			ID:   "current",
			Name: "当前位置",
			Lon:  114.612818,
			Lat:  30.463591,
		}
		start = &defaultStart

		// 使用搜索到的第一个地点作为终点
		end = &locations[0]
	}

	// 构建响应
	response := UnderstandNavigationResponse{
		Start:     start,
		End:       end,
		Intent:    intent,
		Mode:      mode,
		Confidence: 0.85,
	}

	// 生成消息
	if start != nil && end != nil {
		response.Message = "已识别：从 " + start.Name + " 到 " + end.Name
	} else if len(locations) > 0 {
		response.Message = "已识别目的地：" + locations[0].Name
		response.Suggestions = []string{"导航到 " + locations[0].Name}
	} else {
		response.Message = "抱歉，没有找到相关地点"
		response.Confidence = 0.2
		response.Suggestions = []string{
			"试试说：我要去篮球场",
			"试试说：从正心楼到食堂",
			"试试说：我想买水",
		}
	}

	return response
}

// CalculateRoute 计算路径
func CalculateRoute(c *gin.Context) {
	var req CalculateRouteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "请求格式错误"})
		return
	}

	// 查找起点和终点对应的最近路网节点
	startNode := models.FindNearestNodeByLocationID(req.StartID)
	endNode := models.FindNearestNodeByLocationID(req.EndID)

	if startNode == nil || endNode == nil {
		c.JSON(404, gin.H{"error": "找不到起点或终点"})
		return
	}

	// 计算最优路径
	route := models.FindOptimalPath(startNode.ID, endNode.ID, req.Mode)

	c.JSON(200, gin.H{
		"success": true,
		"route":   route,
	})
}

// GetLocations 获取所有地点列表
func GetLocations(c *gin.Context) {
	locations := models.GetAllLocations()

	c.JSON(200, gin.H{
		"success":   true,
		"locations": locations,
	})
}

// GetCurrentWeather 获取当前天气
func GetCurrentWeather(c *gin.Context) {
	// 这里可以接入真实天气 API
	// 示例返回固定数据
	c.JSON(200, gin.H{
		"success": true,
		"weather": gin.H{
			"temp":      28,
			"humidity":  75,
			"weather":   "多云",
			"windPower": "3级",
			"windDir":   "东南风",
		},
	})
}

// GetForecast 获取天气预报
func GetForecast(c *gin.Context) {
	// 这里可以接入真实天气 API
	c.JSON(200, gin.H{
		"success": true,
		"forecast": []gin.H{
			{
				"date":     "2025-07-21",
				"weather":  "晴",
				"tempMax":  35,
				"tempMin":  26,
			},
			{
				"date":     "2025-07-22",
				"weather":  "多云",
				"tempMax":  33,
				"tempMin":  25,
			},
		},
	})
}

// AnalyzeFlood 分析积水
func AnalyzeFlood(c *gin.Context) {
	var req struct {
		Rainfall float64 `json:"rainfall"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "请求格式错误"})
		return
	}

	// 简化的积水分析
	dry := 100 - req.Rainfall*0.5
	light := req.Rainfall * 0.3
	mid := req.Rainfall * 0.15
	heavy := req.Rainfall * 0.05

	c.JSON(200, gin.H{
		"success": true,
		"result": gin.H{
			"dry":   dry,
			"light": light,
			"mid":   mid,
			"heavy": heavy,
		},
	})
}
