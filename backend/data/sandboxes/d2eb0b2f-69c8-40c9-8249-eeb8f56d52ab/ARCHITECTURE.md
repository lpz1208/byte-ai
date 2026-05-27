# 未来城校园 3D 智慧导航系统 — 项目架构

## 目录结构

```
课程设计/
├── index.html                 # 入口 HTML（纯结构 + script 引用，零逻辑）
├── main_white.html            # 原始单文件备份（5493 行，勿删）
├── css/style.css              # 全部样式（冰川蓝雾紫主题）
├── js/
│   ├── config.js              # API 密钥、常量、AI 提示词
│   ├── coordinate.js          # ENU 坐标系、几何工具函数
│   ├── cesium-init.js         # Cesium Viewer 初始化、3D Tiles 加载
│   ├── shadow.js              # 阴影分析、热力图
│   ├── weather.js             # 天气 API + ECharts 预报图
│   ├── wind.js                # 风场模拟、箭头动画
│   ├── flood.js               # 积水分析
│   ├── navigation.js          # 导航、积水路径、AI 聊天（智谱 GLM）、选定路线飞行
│   ├── nsga.js                # NSGA-II 多目标路径优化
│   ├── canvas-gauges.js       # Canvas + D3 可视化组件（IIFE）
│   ├── ui-controllers.js      # 全部 DOM 事件绑定
│   └── app.js                 # 启动入口
├── road/roadGraph.js          # 路网数据（graphNodes/graphEdges/edgeMap/nodeMap + dijkstra）
├── 3D_Tiles/                  # Cesium 3D Tiles 模型
└── footprint/                 # GeoJSON：建筑轮廓、湖泊、树林
    ├── Future_City_Buildings.geojson
    ├── Future_City_lake.geojson
    └── Future_City_tree.geojson
```

## 加载顺序

```
CDN: Cesium 1.105 → ECharts 5.5 → D3 7
数据: road/roadGraph.js
模块: config → coordinate → cesium-init → shadow → weather → wind → flood → navigation → nsga → canvas-gauges → ui-controllers → app
```

> 顺序不可调换。cesium-init 创建 `viewer` 全局对象，后续模块均依赖它。

## 核心全局状态

| 变量 | 定义于 | 用途 |
|------|--------|------|
| `viewer` | cesium-init | Cesium 三维场景 |
| `tileset` / `tilesetLoaded` | cesium-init | 3D Tiles 模型 |
| `cachedTileBoxes` | shadow | OBB 包围盒数组（阴影计算用） |
| `buildingFootprints` | shadow | 建筑足迹 [{parts, h, name}] |
| `lakePolygons` / `treePolygons` | shadow | 湖泊、树林多边形 |
| `edgeEntities` / `nodeEntities` | app | Cesium Entity 映射（路网可视化） |
| `currentShadowRatios` | shadow | {edgeId: 0~1} 各路段阴影占比 |
| `currentWindSpeeds` | wind | {edgeId: m/s} 各路段风速 |
| `currentFloodDepths` | flood | {edgeId: m} 各路段积水深度 |
| `navState` | navigation | {start, end, active, markers, startBldEntities, endBldEntities} |
| `navCandidatePaths` | navigation → nsga | 当前候选路径 [{entities, edges, stats, modeColor, isBest}] |
| `navSelectedIdx` | navigation | 当前选中路径索引 |
| `graphNodes` / `graphEdges` / `edgeMap` / `nodeMap` | roadGraph.js | 路网拓扑（外部数据文件） |

## 模块职责速查

### config.js
API 密钥（智谱/高德）、校园经纬度（114.613, 30.459）、阴影/热力图/风场参数、建筑功能描述表、AI system prompt、蒲福风级表、风向角度映射。

### coordinate.js
**所有几何计算的基础。** 本地 ENU 坐标系（经纬度 ↔ 本地笛卡尔）、Haversine 距离、折线插值、凸包（Andrew 单调链）、点在多边形内判断（凸/通用）、点到多边形距离、法线方向、缓动函数。

### cesium-init.js
创建 Viewer（无控件、阴影开启）、加载 3D Tiles（`3D_Tiles/tileset.json`）、设置夏至正午时间、`flyToRoadNetwork()`/`hideLoading()` 辅助函数、3 秒超时保底。

### shadow.js（最大的模块）
- **包围盒系统**：从 tileset.json 递归解析 OBB，缓存至 `cachedTileBoxes`
- **建筑/地表加载**：GeoJSON → 本地 ENU 多边形（`buildingFootprints`/`lakePolygons`/`treePolygons`），含幂等防重加载保护
- **包围盒可视化**：按 Block 分色绘制线框 + 标签
- **太阳方向**：手动天文公式计算 ENU 方向向量
- **阴影计算**：OBB 投影→凸包→缓冲区采样→逐点判断
- **热力图**：网格化暴露度 + 高斯平滑 + 3D 曲面生长动画
- **预加载**：按时刻预计算热力图数据，滑块拖动时瞬间切换
- **路网着色**：`updateAllEdgeColors()`/`resetEdgeColors()`

### weather.js
高德天气 API（`fetchWeather`/`fetchForecast`）、预报下拉框填充（`populateForecastSelect`）、ECharts 温度趋势图（`initForecastChart`/`updateForecastChart`）、天气→图标映射（`weatherToIcon`）。

### wind.js
- **基准风**：从实况/预报获取风速风向（`getBaseWind`）
- **建筑绕流**：距离衰减 + 尾流减速 + 狭管加速 + 迎面减速 + 树冠衰减 + 湖泊热力环流
- **风场网格**：`computeWindField()` → grid/dirGrid 双线性插值
- **道路采样**：`sampleRoadWind()` 写入 `currentWindSpeeds`
- **箭头动画**：`ARROW_COUNT` 个 Billboard 粒子 + 道路指示线，`viewer.scene.preRender` 驱动

### flood.js
- **高度采样**：`sampleRoadHeights()` 用 Cesium sampleHeight，失败回退 `estimateHeightsFromBuildings()`（正弦地形 + 建筑填高 - 湖泊洼地）
- **积水计算**：`computeFlooding(rainfallMm)` — 全局水面 + 局部汇水 + 非线性增长
- **阈值校准**：50mm 降雨时四分位数作为固定阈值 `floodThresholds`
- **可视化**：`updateFloodColors()` 四级色（干/轻/中/重）

### navigation.js
- **建筑名映射**：`buildingNameMap` + `resolveBuildingName()`（模糊匹配）、`buildBuildingNameMap()`（从 `buildingFootprints` 构建）
- **下拉框填充**：`populateNavBuildingSelects()` — 延迟调用（等待 `buildingFootprints` 加载完毕），每栋建筑生成最多 3 个最近节点选项
- **起终点设置**：地图点击 → 最近节点 / 建筑下拉框选择
- **建筑高亮**：`highlightBuildingForNode(nodeId, cssColor, stateKey)` — 统一使用白色透明 `#ffffff`
  - `findNearestBuilding(nodeId)` — 遍历 `buildingFootprints` 找到离节点最近的建筑
  - `drawFootprintHighlight(bld, cssColor)` — 足迹外扩 1.5m 缓冲区 → `localToLonLat` → Cesium Polygon
    - 高度为建筑最大高度的 70%（`getBuildingMaxHeight(bld) * 0.7`）
    - 主体：`cesiumColor.withAlpha(0.12)` + 白色轮廓线
    - 顶部发光边缘：`PolylineGlowMaterialProperty`，位于建筑顶面 + 1m
  - `getBuildingMaxHeight(bld)` — 匹配 OBB 包围盒，取角点最大高度；无 OBB 时回退 `bld.h || 30`
  - `findOBBsForBuilding(bld)` / `drawOBBHighlight(obbs, cssColor)` — OBB 匹配回退（建筑中心距离 < `maxR + 8`），绘制 6 面 + 12 边（当前未使用，保留）
- **起终点标记**（`setNavStart`/`setNavEnd`）：
  - 高度 20m（贴地效果）
  - 白色圆点（`pixelSize: 12`，白色半透明描边 `outlineWidth: 3`）
  - 磨砂玻璃标签：`backgroundColor: new Cesium.Color(1, 1, 1, 0.12)`，`backgroundPadding: new Cesium.Cartesian2(10, 6)`
  - 标签文字："起" / "终"
- **路径计算**：`calcRoute()` → `setEdgeCosts()` → `findTop2Paths()`（边删除法）
  - 支持四种模式：最短路径、最少暴晒、最凉爽、最少积水
  - **最少积水模式**：基于 `_floodDepth` 代价函数，积水越深惩罚越高（200× 深度 + 阈值跳跃惩罚）
  - 冰蓝/雾紫/积水蓝配色：`shortest: '#38bdf8'`、`shadiest: '#c4b5fd'`、`coolest: '#a78bfa'`、`flood: '#64B4FF'`
  - 备选路径用 `rgba(125,211,252,0.25)` 淡化显示
- **路径绘制**：`drawPath(edges, color, width)` — 合并多边形面 + 拐角箭头
  - 将所有 edge 坐标合并为一条连续折线（去重重叠节点）
  - 在本地 ENU 坐标系中计算左/右偏移，使用圆弧插值（`ROUND_SEGS=4`）在拐角处生成平滑过渡
  - 生成单个 Cesium Polygon 实体（高度 H=20m），半透明填充 + 轮廓线
  - 在 edge 交汇点绘制三角形箭头 Polygon（高度 H+0.5m），箭头方向由入/出方向向量的角平分线确定
- **AI 聊天**：`handleAiChat()` 调用智谱 GLM-4-flash → 解析 JSON → 起点推断 + 目的地推荐 → `computeAiPath()`
  - 权重条（距离/暴晒/凉爽）三色渐变可视化
  - 多目的地推荐卡片 + 地图标记（A/B/C/D）
  - 自动/手动起点推断：`start_candidates` 候选按钮 → 用户选择
- **选定路线飞行**：`flyToRouteStart()` — 点击结果面板圆形按钮触发
  - 计算路径起点处第一段 edge 的延伸方向
  - 相机飞到起点后方 ~25m、高 35m 处（1.8s 动画）
  - 到达后自动调整 heading 面朝路径延伸方向（-12° 俯角，1.2s 过渡）
  - `appendConfirmButton(container)` — 在路径列表下方追加半透明磨砂圆形按钮（42px，导航箭头图标）
- **全局重置**：`resetAllVisualization()` — 由顶部导航栏右侧"恢复初始"按钮（`btnResetAll`）触发
  - 重置导航状态（路径、标记、建筑高亮）+ 导航面板回退为灰色未激活态
  - 清除阴影分析 + 热力图 + `resetEdgeColors()`（恢复白色路网）
  - 清除积水/风场模拟数据
  - 恢复所有按钮文本和 UI 状态
- **结果面板**：`#rightPanel` 定位于二维小地图上方（`bottom: 292px; right: 12px; width: 260px`），冰蓝/雾紫卡片样式

### nsga.js
- **加权代价**：`setEdgeCostsWeighted(w1,w2,w3)` 长度+暴晒+闷热+积水
- **候选生成**：25 组权重组合 + 边删除扩展
- **非支配排序**：`nonDominatedSort()` + 拥挤距离
- **Pareto UI**：最多 8 个解，归一化评分，单选切换高亮
- **路径切换**：`switchPathDisplayNSGA(selectedIdx)` / `switchPathDisplay(selectedIdx)` — 区分路径面（有 outline）和箭头（无 outline），分别设置选中/未选中透明度
- **选定按钮**：结果列表下方追加 `appendConfirmButton`（调用 `flyToRouteStart()`）

### canvas-gauges.js
4 个独立 IIFE，Canvas + D3 混合渲染：
1. **积水仪表盘**：Canvas 半圆弧 + 指针 + 竖向条形图（`_redrawFloodCharts`）
2. **风场图**：Canvas 纵向渐变图例（18px 宽圆角条）+ D3 环形统计图（`_redrawWindCharts`）
   - 图例栏 52px 宽：左侧竖排文字标注（强风/较强/适中/静风）+ 右侧渐变条
   - D3 环形图使用 `d3.pie()` + `d3.arc()` 绘制，自适应容器尺寸
   - 点击分析时显示旋转弧形加载动画（`_showWindLoading`），完成后自动替换为统计数据
3. **小地图**：Canvas 256×256 路网总览，边色随阴影/积水变化，相机位置指示点
   - **导航路径同步**：读取 `navCandidatePaths[navSelectedIdx]` 绘制当前选中路径（浅蓝色粗线 4px）
   - 未选中的候选路径用半透明蓝色（3px）显示
   - 起点标记：白色圆点 + 冰蓝描边；终点标记：白色圆点 + 雾紫描边
4. **太阳弧仪表盘**：Canvas 6-18h 弧线 + 太阳轨迹 + 当前位置标记

### ui-controllers.js
**所有 `addEventListener` 集中于此。** 时间滑块、阴影分析/热力图按钮、导航启动（延迟加载建筑数据）、起终点/计算/重置、AI 聊天（延迟加载建筑数据）、积水/风场按钮（含圆环加载动画触发）、预报选择联动、Tab 切换、`switchAnalysis()` 面板切换、`btnResetAll` 全局重置、`btnToggleRoad` 路网显隐切换、圆形导航模式按钮切换。

### app.js
启动入口：`addRoadNetwork()`（创建白色路网 Entity + 白色节点 Entity）→ 延迟 1.5s 初始化天气 + ECharts → 30 分钟定时刷新天气。

## 三大分析流程

```
阴影分析：btnAnalyze → runShadowAnalysis() → computeShadowPolygons() → 缓冲区采样 → updateAllEdgeColors() → toggleHeatmap()
风场模拟：btnWind → _showWindLoading()（圆环加载动画） → computeWindField() → sampleRoadWind() → startArrowAnimation() → animateArrows()（每帧）
积水分析：btnFlood → sampleRoadHeights() → computeFlooding() → updateFloodColors()
```

## 导航流程

```
普通导航：btnStartNav → 延迟加载 buildingFootprints → populateNavBuildingSelects()
         → 点击地图/选择下拉框 → setNavStart/End → highlightBuildingForNode(#ffffff)
         → 圆形模式按钮选择（最短/遮荫/凉爽/防涝）→ calcRoute() → setEdgeCosts() → findTop2Paths() → drawPath()
         → 结果面板 + appendConfirmButton() → flyToRouteStart()（选定路线飞行）
AI 导航： btnAiChat（圆形按钮） → 延迟加载 buildingFootprints → 智谱 API → 解析目的地 + 权重
         → 起点推断（自动/候选按钮） → computeAiPath() → setEdgeCostsWeighted() → dijkstra → drawPath()（#a78bfa）
         → 结果面板 + appendConfirmButton()
NSGA-II：calcRoute() mode=nsga → generateCandidatePaths() → nonDominatedSort() → calcRouteNSGA() → 多路径 UI
         → appendConfirmButton() → flyToRouteStart()
全局重置：btnResetAll（顶部导航栏右侧刷新图标） → resetAllVisualization()
         → 重置导航 + 阴影 + 积水 + 风场 + UI状态 + 仪表盘重绘
```

## UI 布局体系

### 顶部导航栏
- 左侧：Logo + 标题
- 中间：环境分析 / 林荫导航 / 系统信息 Tab 切换
- 右侧：蓝紫渐变圆形图标按钮（恢复初始、路网显隐、天气、图层、用户、设置），鼠标悬停显示深色磨砂质感 tooltip（`data-tooltip` + `::after` 伪元素）

### 底部分析栏
三栏并排：
- **左栏（环境分析）**：日照/积水/风场三个面板切换
  - 日照面板：执行按钮 → 热力图按钮 → 遮荫图例 → 太阳弧仪表盘 → 时间滑块
  - 积水面板：半圆仪表盘 + 降雨滑块 | 竖向条形统计
  - 风场面板：渐变图例（竖排文字标注）+ D3 圆环统计图 + 模拟按钮
- **中栏（林荫导航）**：
  - 启动导航按钮（`glow-btn primary` 样式）
  - 导航面板：未激活时灰化显示（`opacity:0.35 + grayscale`），激活后完全可交互
  - 起点/终点选择框横排一行（各占一半）
  - AI 对话框
  - 圆形模式按钮一行：最短、遮荫、凉爽、防涝 | 竖线分隔 | AI 智能导航
  - 计算路线 + 重置按钮
- **右栏**：二维路网小地图

### 右侧结果面板
路径卡片 + 飞到起点圆形按钮

## 配色体系

### CSS 变量
| 变量 | 色值 | 用途 |
|------|------|------|
| `--ice-500` | `#0ea5e9` | 主强调色 |
| `--purple-500` | `#8b5cf6` | 辅助强调色 |
| `--glass-white` | `rgba(255,255,255,0.06)` | 玻璃背景 |
| `--glass-border` | `rgba(125,211,252,0.18)` | 玻璃边框 |

### 导航路径色
| 用途 | 色值 |
|------|------|
| 建筑高亮（起终点） | `#ffffff` |
| 最短路径 | `#38bdf8` |
| 最少暴晒 | `#c4b5fd` |
| 最凉爽 | `#a78bfa` |
| 最少积水 | `#64B4FF` |
| 备选路径淡化 | `rgba(125,211,252,0.25)` |
| 路径面填充 | `color.withAlpha(0.35)` |
| 路径面轮廓 | `color.withAlpha(0.7)` |

### 路网与节点
- 路网边：`Cesium.Color.WHITE.withAlpha(0.75)`（白色半透明）
- 路网节点：`Cesium.Color.WHITE` + 冰川蓝轮廓 `#7dd3fc`
- 重置恢复色与初始色一致

## 关键外部依赖

- **Cesium 1.105**：三维引擎（Viewer、Entity、3DTileset、OBB、PolylineCollection）
- **ECharts 5.5**：天气预报趋势图
- **D3 7**：风场环形统计图（`d3.pie()` + `d3.arc()`）
- **高德天气 API**：实时天气 + 4 日预报（`AMAP_KEY`）
- **智谱 GLM-4-flash**：AI 导航推荐（`ZHIPU_API_KEY`）
