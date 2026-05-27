/**
 * app.js - 应用启动与初始化入口
 * 包含：路网加载、天气初始化、ECharts 延迟初始化、
 *       窗口 resize 处理、全局启动序列
 * 依赖：所有其他模块（最后加载）
 */

// ========== 路网加载 ==========
function addRoadNetwork() {
  if (typeof graphEdges === 'undefined' || typeof graphNodes === 'undefined') {
    console.warn('roadGraph.js 数据未加载');
    return;
  }

  document.getElementById('nodeCount').textContent = graphNodes.length;
  document.getElementById('edgeCount').textContent = graphEdges.length;

  graphEdges.forEach(function (edge) {
    var positions = edge.coordinates.map(function (coord) {
      return Cesium.Cartesian3.fromDegrees(coord[0], coord[1], 20);
    });
    var entity = viewer.entities.add({
      polyline: {
        positions: positions,
        width: 3.5,
        material: new Cesium.ColorMaterialProperty(Cesium.Color.WHITE.withAlpha(0.75)),
        clampToGround: false
      }
    });
    edgeEntities[edge.id] = entity;
  });

  graphNodes.forEach(function (node) {
    var entity = viewer.entities.add({
      id: 'node_' + node.id,
      position: Cesium.Cartesian3.fromDegrees(node.lon, node.lat, 20),
      point: {
        pixelSize: 7,
        color: Cesium.Color.WHITE,
        outlineColor: Cesium.Color.fromCssColorString('#7dd3fc').withAlpha(0.5),
        outlineWidth: 1,
        disableDepthTestDistance: Number.POSITIVE_INFINITY
      }
    });
    nodeEntities[node.id] = entity;
  });
}

// ========== 启动 ==========
addRoadNetwork();

// 初始化手势控制
if (window.GestureControl) {
  GestureControl.init();

  // 手势按钮事件
  document.getElementById('btnGesture').addEventListener('click', function() {
    if (window.GestureControl) {
      GestureControl.toggle();
    }
  });
}

// 延迟初始化天气和 ECharts
setTimeout(function() {
  initForecastChart();
  fetchWeather();
  fetchForecast();

  // 天气自动刷新
  setInterval(fetchWeather, 30 * 60 * 1000);
}, 1500);

// 窗口 resize 时重绘 ECharts
window.addEventListener('resize', function() {
  if (forecastChartInstance) forecastChartInstance.resize();
});
