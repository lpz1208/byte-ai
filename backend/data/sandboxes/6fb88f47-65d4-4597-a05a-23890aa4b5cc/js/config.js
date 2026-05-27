/**
 * config.js - 全局配置与常量
 * 包含：API 密钥、分析参数、校园坐标、建筑功能描述、
 *       AI 系统提示词、蒲福风级表、风向角度映射、路径配色
 */

// ========== API 密钥 ==========
var ZHIPU_API_KEY = '2d8e511293aa45d38cb6595ab23392ab.AW2D2lC3HXzbAwMt';
var AMAP_KEY = '3463dbb49471ee21ed97ac1730f4cb39';

// ========== Cesium 基础路径 ==========
window.CESIUM_BASE_URL = 'https://cesium.com/downloads/cesiumjs/releases/1.105/Build/Cesium/';

// ========== 校园坐标 ==========
var CAMPUS_LON = 114.613;
var CAMPUS_LAT = 30.459;
var LOCAL_ORIGIN = { lon: CAMPUS_LON, lat: CAMPUS_LAT };

// ========== 阴影分析参数 ==========
var SHADOW_BOX_LEVEL = 6;       // Level 6 ≈ 327 个包围盒
var BUFFER_WIDTH = 3;           // 道路单侧缓冲宽度（米）
var SAMPLE_SPACING = 5;         // 纵向采样间距（米）
var TRANSVERSE_COUNT = 5;       // 横向采样数

// ========== 热力图参数 ==========
var HEATMAP_GRID_SIZE = 12;
var HEATMAP_ALPHA = 0.55;
var HEATMAP_BLUR_PASSES = 4;
var HEATMAP_BASE_HEIGHT = 8;
var HEATMAP_MAX_HEIGHT = 90;
var PRELOAD_STEP = 1;

// ========== 风场参数 ==========
var WIND_GRID_SIZE = 10;
var ARROW_COUNT = 2500;
var ARROW_SPEED_FACTOR = 0.5;
var ARROW_MAX_AGE = 100;

// ========== 3D Tiles 文件列表 ==========
var TILESET_FILES = [
  '3D_Tiles/tileset.json',
  '3D_Tiles/Data/BlockAB/tileset.json',
  '3D_Tiles/Data/BlockAY/tileset.json',
  '3D_Tiles/Data/BlockXB/tileset.json',
  '3D_Tiles/Data/BlockXY/tileset.json'
];

var TILESET_BLOCK_NAMES = ['Root', 'BlockAB', 'BlockAY', 'BlockXB', 'BlockXY'];

// ========== 建筑功能描述表（AI 导航用） ==========
var BUILDING_DESCRIPTIONS = {
  '博士后公寓': '住宿',
  '材料与化学学院': '教学楼/实验室',
  '大气实验室': '实验室',
  '大学生活动中心': '学生活动/休闲',
  '地理与信息工程学院': '教学楼',
  '地址过程与矿产资源实验室': '实验室',
  '公教二': '教学楼/自习',
  '公教一': '教学楼/自习',
  '环境学院': '教学楼',
  '计算机学院': '教学楼',
  '教工食堂': '食堂/可买水吃饭',
  '经济管理学院': '教学楼',
  '冷冻机房': '后勤设施',
  '能源中心': '后勤设施',
  '生物地质与环境地质国家重点实验室': '实验室',
  '体育场': '户外运动场',
  '体育馆': '室内运动/体育馆',
  '图书馆': '学习/自习/阅读',
  '校医院': '医疗/看病/买药',
  '学二食堂': '食堂/可买水吃饭',
  '学二组团': '学生宿舍',
  '学三组团': '学生宿舍',
  '学四组团': '学生宿舍',
  '学一组团': '学生宿舍',
  '正心楼': '教学楼/行政办公'
};

// ========== AI 系统提示词 ==========
var AI_SYSTEM_PROMPT = '你是未来城校园智能导航助手。用户会用自然语言描述需求，你需要分析并返回起终点、候选目的地和路径权重。\n\n' +
  '校园建筑列表（名称: 功能）:\n' +
  Object.keys(BUILDING_DESCRIPTIONS).map(function (n) { return '- ' + n + ': ' + BUILDING_DESCRIPTIONS[n]; }).join('\n') + '\n\n' +
  '任务:\n' +
  '1. 起点识别（非常重要，必须尽力推断）:\n' +
  '   - 直接提及: "从体育场出来"→start="体育场"\n' +
  '   - 活动推断: "刚上完课"→在教学楼，start_candidates列出教学楼类建筑（公教一、公教二、各学院楼等）\n' +
  '   - 活动推断: "刚打完球/跑完步"→在运动场所，start_candidates=["体育场","体育馆"]\n' +
  '   - 活动推断: "刚吃完饭"→在食堂，start_candidates=["学二食堂","教工食堂"]\n' +
  '   - 位置推断: "在宿舍"→start_candidates=["学一组团","学二组团","学三组团","学四组团"]\n' +
  '   - 如果能确定唯一起点，放在start字段；如果有多种可能，start设null，全部放在start_candidates\n' +
  '2. 终点推荐: 根据用户需求，选出1~4个最合适的目的地建筑，按推荐程度排序。每个目的地给出一段推荐理由。\n' +
  '3. 权重分配:\n' +
  '   - w1 最短路径权重: 用户赶时间/很累/想尽快到达时增大(0.3~0.7)\n' +
  '   - w2 最少暴晒权重: 天气热/怕晒/刚运动完时增大(0.2~0.5)\n' +
  '   - w3 最凉爽权重: 运动后出汗/怕热时增大(0.2~0.5)\n' +
  '   权重归一化: w1+w2+w3=1.0\n\n' +
  '严格返回JSON，不要任何其他文字:\n' +
  '{"start":"确定的起点建筑名或null","start_candidates":["可能起点1","可能起点2"],"destinations":[{"name":"建筑名","reason":"推荐理由（1~2句话）"}],"weights":[w1,w2,w3],"summary":"整体推荐总结（2~3句话，包含权重分配的逻辑说明）"}';

// ========== 蒲福风级表（等级 → 风速 m/s 中位值） ==========
var BEAUFORT_MPS = [0.1, 0.9, 2.5, 4.4, 6.7, 9.4, 12.3, 15.5, 18.9];

// ========== 风向文字 → 吹来方向角度（北=0 顺时针） ==========
var DIR_DEG = { '北': 0, '东北': 45, '东': 90, '东南': 135, '南': 180, '西南': 225, '西': 270, '西北': 315 };

// ========== 包围盒可视化配色（CSS 字符串，运行时转 Cesium.Color） ==========
var BLOCK_LINE_COLORS = {
  Root:    'rgba(255,255,255,0.85)',
  BlockAB: 'rgba(255,107,107,0.75)',
  BlockAY: 'rgba(78,205,196,0.75)',
  BlockXB: 'rgba(107,203,119,0.75)',
  BlockXY: 'rgba(255,230,109,0.75)'
};
var BLOCK_FACE_COLORS = {
  Root:    'rgba(255,255,255,0.08)',
  BlockAB: 'rgba(255,107,107,0.06)',
  BlockAY: 'rgba(78,205,196,0.06)',
  BlockXB: 'rgba(107,203,119,0.06)',
  BlockXY: 'rgba(255,230,109,0.06)'
};

// ========== Pareto 路径配色 ==========
var PARETO_COLORS = ['#00BFFF', '#4CAF50', '#9C27B0', '#FF9800', '#E91E63', '#00BCD4', '#CDDC39', '#FF5722',
  '#795548', '#607D8B', '#FFEB3B', '#8BC34A', '#03A9F4', '#F44336', '#673AB7', '#009688'];
