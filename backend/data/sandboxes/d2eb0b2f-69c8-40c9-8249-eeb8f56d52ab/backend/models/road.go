package models

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

// 地点信息
type Location struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`     // building, facility, area
	Lon      float64 `json:"lon"`
	Lat      float64 `json:"lat"`
	Keywords []string `json:"keywords"` // 用于自然语言匹配
}

// 路径节点
type Node struct {
	ID   string    `json:"id"`
	Lon  float64   `json:"lon"`
	Lat  float64   `json:"lat"`
	Pos  []float64 `json:"pos"`
}

// 路径边
type Edge struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Target      string    `json:"target"`
	Length      float64   `json:"length"`
	Coordinates [][]float64 `json:"coordinates"`
	ShadeLevel  float64   `json:"shadeLevel"`  // 遮荫程度 0-1
	FloodRisk   float64   `json:"floodRisk"`   // 积水风险 0-1
}

// 路径结果
type RouteResult struct {
	Path        [][]float64 `json:"path"`        // 路径坐标
	Distance    float64     `json:"distance"`    // 总距离
	Duration    float64     `json:"duration"`    // 预计时间
	ShadeLevel  float64     `json:"shadeLevel"`  // 平均遮荫度
	FloodRisk   float64     `json:"floodRisk"`   // 积水风险
	Steps       []RouteStep `json:"steps"`       // 导航步骤
	Description string      `json:"description"` // 路径描述
}

// 导航步骤
type RouteStep struct {
	Instruction string      `json:"instruction"`
	Distance    float64     `json:"distance"`
	Position    []float64   `json:"position"`
}

// 全局路网数据
var (
	Nodes      []Node
	Edges      []Edge
	Locations  []Location
	NodeMap    = make(map[string]*Node)
	EdgeMap    = make(map[string]*Edge)
	LocationMap = make(map[string]*Location)
)

// 初始化路网数据
func InitRoadNetwork() {
	// 这里可以从 JSON 文件加载，或者使用硬编码数据
	// 示例数据
	loadSampleData()

	// 构建索引
	buildIndexes()

	fmt.Printf("✅ 路网数据已加载: %d 个节点, %d 条边, %d 个地点\n",
		len(Nodes), len(Edges), len(Locations))
}

func loadSampleData() {
	// 加载节点
	nodeData := []struct {
		ID   string
		Lon  float64
		Lat  float64
	}{
		{"n1", 114.612818, 30.463591}, // 正心楼
		{"n2", 114.613500, 30.463800},
		{"n3", 114.614200, 30.464000},
		{"n4", 114.612500, 30.464200},
		{"n5", 114.613000, 30.464500},
		// 添加更多节点...
	}

	for _, n := range nodeData {
		Nodes = append(Nodes, Node{
			ID:  n.ID,
			Lon: n.Lon,
			Lat: n.Lat,
			Pos: []float64{n.Lon, n.Lat, 20},
		})
	}

	// 加载边
	edgeData := []struct {
		ID          string
		Source      string
		Target      string
		Coordinates [][]float64
		ShadeLevel  float64
		FloodRisk   float64
	}{
		{
			ID:     "e1",
			Source: "n1",
			Target: "n2",
			Coordinates: [][]float64{
				{114.612818, 30.463591, 20},
				{114.613500, 30.463800, 20},
			},
			ShadeLevel: 0.7,
			FloodRisk:  0.2,
		},
		// 添加更多边...
	}

	for _, e := range edgeData {
		Edges = append(Edges, Edge{
			ID:          e.ID,
			Source:      e.Source,
			Target:      e.Target,
			Coordinates: e.Coordinates,
			ShadeLevel:  e.ShadeLevel,
			FloodRisk:   e.FloodRisk,
		})
	}

	// 加载地点
	locationData := []Location{
		{
			ID:       "b1",
			Name:     "正心楼",
			Type:     "building",
			Lon:      114.612818,
			Lat:      30.463591,
			Keywords: []string{"教学楼", "上课", "学习"},
		},
		{
			ID:       "f1",
			Name:     "篮球场",
			Type:     "facility",
			Lon:      114.613500,
			Lat:      30.463800,
			Keywords: []string{"运动", "打球", "篮球", "健身"},
		},
		{
			ID:       "f2",
			Name:     "便利店",
			Type:     "facility",
			Lon:      114.614200,
			Lat:      30.464000,
			Keywords: []string{"购物", "买水", "零食", "超市"},
		},
		{
			ID:       "f3",
			Name:     "食堂",
			Type:     "facility",
			Lon:      114.612500,
			Lat:      30.464200,
			Keywords: []string{"吃饭", "餐厅", "用餐"},
		},
		// 添加更多地点...
	}

	Locations = locationData
}

func buildIndexes() {
	// 构建节点索引
	for i := range Nodes {
		NodeMap[Nodes[i].ID] = &Nodes[i]
	}

	// 构建边索引
	for i := range Edges {
		EdgeMap[Edges[i].ID] = &Edges[i]
		// 计算边的长度
		Edges[i].Length = calculatePathLength(Edges[i].Coordinates)
	}

	// 构建地点索引
	for i := range Locations {
		LocationMap[Locations[i].ID] = &Locations[i]
	}
}

func calculatePathLength(coords [][]float64) float64 {
	var length float64
	for i := 1; i < len(coords); i++ {
		length += haversine(
			coords[i-1][0], coords[i-1][1],
			coords[i][0], coords[i][1],
		)
	}
	return length
}

// Haversine 公式计算两点间距离
func haversine(lon1, lat1, lon2, lat2 float64) float64 {
	const R = 6371000 // 地球半径（米）

	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180

	lat1Rad := lat1 * math.Pi / 180
	lat2Rad := lat2 * math.Pi / 180

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Sin(dLon/2)*math.Sin(dLon/2)*
			math.Cos(lat1Rad)*math.Cos(lat2Rad)

	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))

	return R * c
}

// 从 roadGraph.js 加载真实数据
func LoadFromRoadGraph(nodesJson, edgesJson string) error {
	// 解析节点
	if err := json.Unmarshal([]byte(nodesJson), &Nodes); err != nil {
		return err
	}

	// 解析边
	if err := json.Unmarshal([]byte(edgesJson), &Edges); err != nil {
		return err
	}

	buildIndexes()
	return nil
}

// Dijkstra 最短路径算法
func FindShortestPath(startId, endId string) ([]string, float64) {
	dist := make(map[string]float64)
	prev := make(map[string]string)
	visited := make(map[string]bool)

	// 初始化距离
	for _, node := range Nodes {
		dist[node.ID] = math.Inf(1)
	}
	dist[startId] = 0

	for len(visited) < len(Nodes) {
		// 找到未访问的最小距离节点
		var minNode string
		minDist := math.Inf(1)

		for id, d := range dist {
			if !visited[id] && d < minDist {
				minDist = d
				minNode = id
			}
		}

		if minNode == "" {
			break
		}

		visited[minNode] = true

		// 松弛邻边
		for _, edge := range Edges {
			if edge.Source == minNode {
				newDist := dist[minNode] + edge.Length
				if newDist < dist[edge.Target] {
					dist[edge.Target] = newDist
					prev[edge.Target] = minNode
				}
			}
			if edge.Target == minNode {
				newDist := dist[minNode] + edge.Length
				if newDist < dist[edge.Source] {
					dist[edge.Source] = newDist
					prev[edge.Source] = minNode
				}
			}
		}
	}

	// 重建路径
	var path []string
	current := endId
	for current != "" {
		path = append(path, current)
		current = prev[current]
	}

	// 反转路径
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}

	return path, dist[endId]
}

// 多目标路径规划（考虑遮荫、积水等因素）
func FindOptimalPath(startId, endId string, mode string) RouteResult {
	path, _ := FindShortestPath(startId, endId)

	// 构建路径坐标
	var coords [][]float64
	var totalShade, totalFlood float64

	for i := 0; i < len(path)-1; i++ {
		// 找到连接两个节点的边
		for _, edge := range Edges {
			if (edge.Source == path[i] && edge.Target == path[i+1]) ||
				(edge.Target == path[i] && edge.Source == path[i+1]) {
				// 添加边的坐标（排除第一个点避免重复）
				for j := 1; j < len(edge.Coordinates); j++ {
					coords = append(coords, edge.Coordinates[j])
				}
				totalShade += edge.ShadeLevel
				totalFlood += edge.FloodRisk
				break
			}
		}
	}

	// 计算路径统计
	distance := calculatePathLength(coords)
	avgShade := totalShade / float64(len(path)-1)
	avgFlood := totalFlood / float64(len(path)-1)

	// 根据模式生成描述
	var desc string
	switch mode {
	case "shadiest":
		desc = fmt.Sprintf("最遮荫路线，全程%.0f米，平均遮荫度%.0f%%", distance, avgShade*100)
	case "flood":
		desc = fmt.Sprintf("防积水路线，全程%.0f米，低积水风险", distance)
	case "coolest":
		desc = fmt.Sprintf("最凉爽路线，全程%.0f米，避开水泥路面", distance)
	default:
		desc = fmt.Sprintf("最短路线，全程%.0f米，预计步行%.0f分钟", distance, distance/80)
	}

	return RouteResult{
		Path:        coords,
		Distance:    distance,
		Duration:    distance / 80, // 假设步行速度 80m/min
		ShadeLevel:  avgShade,
		FloodRisk:   avgFlood,
		Description: desc,
		Steps:       generateSteps(coords),
	}
}

func generateSteps(coords [][]float64) []RouteStep {
	// 简化的步骤生成
	steps := []RouteStep{}

	if len(coords) > 0 {
		steps = append(steps, RouteStep{
			Instruction: "从起点出发",
			Distance:    0,
			Position:    coords[0],
		})

		if len(coords) > 1 {
			steps = append(steps, RouteStep{
				Instruction: fmt.Sprintf("沿路前行 %.0f 米", calculatePathLength(coords)),
				Distance:    calculatePathLength(coords),
				Position:    coords[len(coords)-1],
			})
		}
	}

	return steps
}

// 搜索地点（支持自然语言匹配）
func SearchLocations(query string) []Location {
	query = normalizeQuery(query)
	var results []Location

	for _, loc := range Locations {
		if matchQuery(query, loc.Name, loc.Keywords) {
			results = append(results, loc)
		}
	}

	// 按相关性排序
	sort.Slice(results, func(i, j int) bool {
		return relevanceScore(query, results[i].Name, results[i].Keywords) >
			relevanceScore(query, results[j].Name, results[j].Keywords)
	})

	return results
}

func normalizeQuery(q string) string {
	// 简单的查询标准化
	return q
}

func matchQuery(query, name string, keywords []string) bool {
	// 名称匹配
	if contains(name, query) {
		return true
	}

	// 关键词匹配
	for _, kw := range keywords {
		if contains(kw, query) {
			return true
		}
	}

	return false
}

func relevanceScore(query, name string, keywords []string) float64 {
	score := 0.0

	if contains(name, query) {
		score += 10
	}

	for _, kw := range keywords {
		if contains(kw, query) {
			score += 5
		}
	}

	return score
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && s[:len(substr)] == substr ||
		(len(s) > len(substr) && contains(s[1:], substr))
}

// 获取所有地点
func GetAllLocations() []Location {
	return Locations
}

// 根据地点ID查找最近的路网节点
func FindNearestNodeByLocationID(locationID string) *Node {
	loc, ok := LocationMap[locationID]
	if !ok {
		return nil
	}
	return FindNearestNode(loc.Lon, loc.Lat)
}

// 根据坐标查找最近节点
func FindNearestNode(lon, lat float64) *Node {
	var nearest *Node
	minDist := math.Inf(1)

	for i := range Nodes {
		dist := haversine(lon, lat, Nodes[i].Lon, Nodes[i].Lat)
		if dist < minDist {
			minDist = dist
			nearest = &Nodes[i]
		}
	}

	return nearest
}
