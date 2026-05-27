/**
 * cesium-init.js - Cesium Viewer 初始化与 3D Tiles 加载
 * 创建 Cesium 三维场景、加载 3D Tiles 模型、设置光照与阴影
 * 依赖：config.js, coordinate.js
 * 版本: v2 - 使用新的 Cesium3DTileset.fromUrl API
 */

console.log('%c✅ cesium-init.js v2 已加载 - 使用新的 3D Tiles API', 'color: #4ade80; font-weight: bold');

// ========== 全局状态 ==========
var viewer, tileset;
var tilesetLoaded = false;
var cachedTileBoxes = null;
var tilesetTransformECEF = null;

// ========== 初始化 Cesium Viewer ==========
viewer = new Cesium.Viewer('cesiumContainer', {
  animation: false,
  timeline: false,
  fullscreenButton: false,
  homeButton: false,
  sceneModePicker: false,
  selectionIndicator: false,
  infoBox: false,
  navigationHelpButton: false,
  baseLayerPicker: false,
  geocoder: false,
  skyBox: false,
  imageryProvider: false,
  terrainProvider: new Cesium.EllipsoidTerrainProvider(),
  shadows: true
});

viewer.cesiumWidget.creditContainer.style.display = 'none';
viewer.scene.globe.enableLighting = true;
viewer.scene.globe.baseColor = new Cesium.Color(0.06, 0.09, 0.16, 1.0);
viewer.scene.backgroundColor = new Cesium.Color(0.04, 0.06, 0.11, 1.0);
viewer.scene.shadowMap.enabled = true;
viewer.scene.shadowMap.softShadows = true;
viewer.scene.shadowMap.normalShading = true;

// 设置初始时间（夏至日正午，北京时间 UTC+8）
var initialDate = new Date(2025, 6, 21, 12, 0, 0);
viewer.clock.currentTime = Cesium.JulianDate.fromDate(initialDate);
viewer.clock.shouldAnimate = false;

// ========== 加载 3D Tiles ==========
try {
  // 使用新的 API (Cesium 1.104+)
  console.log('正在加载 3D Tiles...');

  Cesium.Cesium3DTileset.fromUrl('3D_Tiles/tileset.json', {
    shadows: Cesium.ShadowMode.ENABLED
  }).then(function(loadedTileset) {
    console.log('✅ 3D Tiles 加载成功');

    tileset = viewer.scene.primitives.add(loadedTileset);
    tilesetLoaded = true;

    document.getElementById('tileStatus').textContent = '已加载';
    document.getElementById('tileStatus').style.color = '#4ade80';

    loadedTileset.style = new Cesium.Cesium3DTileStyle({
      color: 'color("white")',
      show: true
    });

    hideLoading();

    // 延迟设置相机到正心楼，朝向北面
    setTimeout(function() {
      viewer.camera.setView({
        destination: Cesium.Cartesian3.fromDegrees(114.612818, 30.463591, 57),
        orientation: {
          heading: Cesium.Math.toRadians(171.4),  // 朝向正北
          pitch: Cesium.Math.toRadians(-9.04),     // 俯视角度
          roll: 0.0
        }
      });
    }, 1000);
  }).catch(function (error) {
    console.error('❌ 3D Tiles 加载失败:', error);
    document.getElementById('tileStatus').textContent = '加载失败';
    document.getElementById('tileStatus').style.color = '#ff6b6b';
    flyToRoadNetwork();
    hideLoading();
  });
} catch (e) {
  console.warn('⚠️ 3D Tiles 加载异常:', e);
  document.getElementById('tileStatus').textContent = '不可用';
  flyToRoadNetwork();
  hideLoading();
}

// ========== 辅助函数 ==========

function flyToRoadNetwork() {
  // 以正心楼为中心，朝向北面
  viewer.camera.setView({
    destination: Cesium.Cartesian3.fromDegrees(114.612818, 30.463591, 57),
    orientation: {
      heading: Cesium.Math.toRadians(171.4),  // 朝向正北
      pitch: Cesium.Math.toRadians(-9.04),     // 俯视角度
      roll: 0.0
    }
  });
}

function hideLoading() {
  setTimeout(function () {
    document.getElementById('loading').classList.add('hidden');
  }, 500);
}
