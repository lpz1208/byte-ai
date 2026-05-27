/**
 * rain.js - 高级粒子雨滴系统
 * 特性：风向模拟、雾效、动态拖尾、可调强度
 * 与积水分析功能集成
 */

(function() {
  'use strict';

  // 雨滴系统状态
  var rainState = {
    active: false,
    intensity: 0.5,
    raindrops: null,
    dropData: [],
    updateInterval: null,
    wind: { x: 0.3, z: 0.1 }  // 风向
  };

  // 雨滴配置
  var RAIN_CONFIG = {
    particleCounts: {
      light: 2000,     // 小雨
      medium: 5000,    // 中雨
      heavy: 10000,    // 大雨
      storm: 20000     // 暴雨
    },
    dropHeight: 150,     // 雨滴起始高度
    dropSpeed: 3,        // 下落速度
    areaSize: 500,       // 降雨区域大小（米）
    fogDensity: {
      light: 0.0001,
      medium: 0.0003,
      heavy: 0.0006,
      storm: 0.001
    }
  };

  // 创建雨滴系统
  function createRainSystem() {
    if (rainState.raindrops) return;

    var scene = viewer.scene;
    rainState.raindrops = new Cesium.PointPrimitiveCollection();

    // 启用雾效
    scene.fog = new Cesium.Fog();
    scene.fog.density = 0.0001;
    scene.fog.enabled = true;

    scene.primitives.add(rainState.raindrops);

    console.log('✅ 高级雨滴系统已创建');
  }

  // 生成雨滴
  function generateRaindrops(count) {
    var drops = [];
    var camera = viewer.camera;
    var pos = camera.positionCartographic;
    var area = RAIN_CONFIG.areaSize;

    for (var i = 0; i < count; i++) {
      // 在相机周围大范围生成雨滴
      var lon = Cesium.Math.toDegrees(pos.longitude) + (Math.random() - 0.5) * 0.01;
      var lat = Cesium.Math.toDegrees(pos.latitude) + (Math.random() - 0.5) * 0.01;
      var height = pos.height + RAIN_CONFIG.dropHeight + Math.random() * 80;

      // 根据强度调整雨滴大小和透明度
      var size, alpha;
      if (rainState.intensity < 0.3) {
        size = 1.5; alpha = 0.4;
      } else if (rainState.intensity < 0.6) {
        size = 2; alpha = 0.5;
      } else if (rainState.intensity < 0.8) {
        size = 2.5; alpha = 0.6;
      } else {
        size = 3; alpha = 0.7;
      }

      var point = new Cesium.PointPrimitive({
        position: Cesium.Cartesian3.fromDegrees(lon, lat, height),
        pixelSize: size,
        color: Cesium.Color.CYAN.withAlpha(alpha),
        outlineColor: Cesium.Color.WHITE.withAlpha(0.2),
        outlineWidth: 0
      });

      var data = {
        velocity: RAIN_CONFIG.dropSpeed + Math.random() * 2,
        initialHeight: height,
        windOffset: Math.random() * 0.5
      };

      drops.push({ point: point, data: data });
    }

    return drops;
  }

  // 更新雨滴位置
  function updateRaindrops() {
    if (!rainState.active || !rainState.raindrops) return;

    var ellipsoid = viewer.scene.globe.ellipsoid;
    var cartographic = new Cesium.Cartographic();
    var wind = rainState.wind;

    // 更新每个雨滴
    for (var i = 0; i < rainState.raindrops.length; i++) {
      var drop = rainState.raindrops.get(i);
      var data = rainState.dropData[i];
      if (!drop || !data) continue;

      var pos = drop.position;

      // 获取当前位置
      ellipsoid.cartesianToCartographic(pos, cartographic);

      // 计算风向偏移
      var windX = wind.x * (1 + data.windOffset);
      var windZ = wind.z * (1 + data.windOffset);

      // 转换风向到经纬度偏移
      var lonOffset = windX * 0.00001;
      var latOffset = windZ * 0.00001;

      // 更新位置（下落 + 风向）
      cartographic.height -= data.velocity;
      cartographic.longitude += lonOffset;
      cartographic.latitude += latOffset;

      // 如果接近地面，重置到顶部
      if (cartographic.height < 1) {
        var camera = viewer.camera;
        var camPos = camera.positionCartographic;
        var newLon = Cesium.Math.toDegrees(camPos.longitude) + (Math.random() - 0.5) * 0.01;
        var newLat = Cesium.Math.toDegrees(camPos.latitude) + (Math.random() - 0.5) * 0.01;
        var newHeight = camPos.height + RAIN_CONFIG.dropHeight + Math.random() * 80;

        drop.position = Cesium.Cartesian3.fromDegrees(newLon, newLat, newHeight);
      } else {
        drop.position = Cesium.Cartesian3.fromRadians(
          cartographic.longitude,
          cartographic.latitude,
          cartographic.height
        );
      }
    }
  }

  // 更新雾效密度
  function updateFog() {
    if (!viewer.scene.fog) return;

    var density;
    if (rainState.intensity < 0.3) density = RAIN_CONFIG.fogDensity.light;
    else if (rainState.intensity < 0.6) density = RAIN_CONFIG.fogDensity.medium;
    else if (rainState.intensity < 0.8) density = RAIN_CONFIG.fogDensity.heavy;
    else density = RAIN_CONFIG.fogDensity.storm;

    viewer.scene.fog.density = density;
  }

  // 开始下雨
  function startRain(intensity) {
    if (rainState.active) {
      updateRainIntensity(intensity);
      return;
    }

    createRainSystem();

    rainState.active = true;
    rainState.intensity = intensity || 0.5;

    // 根据强度选择粒子数量
    var particleCount;
    if (rainState.intensity < 0.3) particleCount = RAIN_CONFIG.particleCounts.light;
    else if (rainState.intensity < 0.6) particleCount = RAIN_CONFIG.particleCounts.medium;
    else if (rainState.intensity < 0.8) particleCount = RAIN_CONFIG.particleCounts.heavy;
    else particleCount = RAIN_CONFIG.particleCounts.storm;

    // 生成雨滴
    var drops = generateRaindrops(particleCount);
    rainState.dropData = [];
    for (var i = 0; i < drops.length; i++) {
      rainState.raindrops.add(drops[i].point);
      rainState.dropData.push(drops[i].data);
    }

    // 更新雾效
    updateFog();

    // 开始更新循环
    function update() {
      if (rainState.active) {
        updateRaindrops();
        rainState.updateInterval = requestAnimationFrame(update);
      }
    }
    update();

    // 更新天气状态显示
    updateWeatherUI(true);
    document.body.classList.add('raining');

    console.log('%c🌧️ 开始下雨 - 雨量: ' + (intensity * 100).toFixed(0) + '%', 'color: #7dd3fc; font-weight: bold');
  }

  // 停止下雨
  function stopRain() {
    if (!rainState.active) return;

    rainState.active = false;

    if (rainState.updateInterval) {
      cancelAnimationFrame(rainState.updateInterval);
      rainState.updateInterval = null;
    }

    // 清除雨滴
    if (rainState.raindrops) {
      rainState.raindrops.removeAll();
    }
    rainState.dropData = [];

    // 移除雾效
    if (viewer.scene.fog) {
      viewer.scene.fog.enabled = false;
    }

    updateWeatherUI(false);
    document.body.classList.remove('raining');

    console.log('%c☀️ 雨已停止', 'color: #f87171; font-weight: bold');
  }

  // 更新雨量强度
  function updateRainIntensity(intensity) {
    intensity = Math.max(0, Math.min(1, intensity));
    if (intensity !== rainState.intensity) {
      rainState.intensity = intensity;

      // 重新生成雨滴
      if (rainState.raindrops) {
        rainState.raindrops.removeAll();
        rainState.dropData = [];

        var particleCount;
        if (intensity < 0.3) particleCount = RAIN_CONFIG.particleCounts.light;
        else if (intensity < 0.6) particleCount = RAIN_CONFIG.particleCounts.medium;
        else if (intensity < 0.8) particleCount = RAIN_CONFIG.particleCounts.heavy;
        else particleCount = RAIN_CONFIG.particleCounts.storm;

        var drops = generateRaindrops(particleCount);
        for (var i = 0; i < drops.length; i++) {
          rainState.raindrops.add(drops[i].point);
          rainState.dropData.push(drops[i].data);
        }
      }

      // 更新雾效
      updateFog();

      console.log('%c🌧️ 雨量调整为: ' + (intensity * 100).toFixed(0) + '%', 'color: #7dd3fc');
    }
  }

  // 设置风向
  function setWind(x, z) {
    rainState.wind = { x: x, z: z };
    console.log('%c💨 风向设置为: X=' + x + ', Z=' + z, 'color: #94a3b8');
  }

  // 更新天气 UI
  function updateWeatherUI(isRaining) {
    var wIcon = document.getElementById('wIcon');
    var wWeather = document.getElementById('wWeather');

    if (isRaining) {
      if (wIcon) {
        wIcon.innerHTML = '🌧️';
        wIcon.style.animation = 'rainPulse 1s ease-in-out infinite';
      }
      if (wWeather) wWeather.textContent = '雨天';
    } else {
      if (wIcon) {
        wIcon.innerHTML = '&#9728;&#65039;';
        wIcon.style.animation = '';
      }
    }
  }

  // 添加雨天动画样式
  var style = document.createElement('style');
  style.textContent = `
    @keyframes rainPulse {
      0%, 100% { opacity: 1; }
      50% { opacity: 0.6; }
    }

    /* 雨天整体效果 */
    body.raining #cesiumContainer::after {
      content: '';
      position: absolute;
      top: 0;
      left: 0;
      right: 0;
      bottom: 0;
      background: radial-gradient(ellipse at center, rgba(80, 100, 120, 0.2) 0%, rgba(60, 80, 100, 0.4) 100%);
      pointer-events: none;
    }

    /* 雨天天空和地面变暗 */
    body.raining .cesium-widget {
      filter: brightness(0.8) saturate(0.85) contrast(1.05);
    }

    /* 雨天地面反光增强 */
    body.raining .cesium-widget canvas {
      filter: brightness(0.85) saturate(0.9);
    }
  `;
  document.head.appendChild(style);

  // 暴露全局函数
  window.RainSystem = {
    start: function(intensity) {
      startRain(intensity);
    },
    stop: function() {
      stopRain();
    },
    setIntensity: function(intensity) {
      if (rainState.active) {
        updateRainIntensity(intensity);
      } else {
        startRain(intensity);
      }
    },
    setWind: function(x, z) {
      setWind(x, z);
    },
    isActive: function() {
      return rainState.active;
    },
    // 预设雨量
    light: function() { startRain(0.25); },
    medium: function() { startRain(0.5); },
    heavy: function() { startRain(0.75); },
    storm: function() { startRain(1.0); }
  };

  console.log('%c🌧️ 高级雨滴系统已就绪', 'color: #7dd3fc; font-weight: bold');
  console.log('%c命令:', 'color: #94a3b8');
  console.log('  RainSystem.light()   - 小雨');
  console.log('  RainSystem.medium()  - 中雨');
  console.log('  RainSystem.heavy()   - 大雨');
  console.log('  RainSystem.storm()   - 暴雨');
  console.log('  RainSystem.setWind(x, z) - 设置风向');
  console.log('  RainSystem.stop()    - 停止');
  console.log('');

  // 积水分析按钮集成
  var floodBtn = document.getElementById('btnFlood');
  if (floodBtn) {
    floodBtn.addEventListener('click', function() {
      // 开始下雨
      var intensity = 0.7; // 中大雨
      startRain(intensity);

      // 设置斜风
      setWind(0.4, 0.15);

      // 显示提示
      showRainToast('🌧️ 已开启降雨模拟，雨量: ' + (intensity * 100).toFixed(0) + '%，风向: 东南');
    });
  }

  // 显示雨天提示
  function showRainToast(message) {
    var existing = document.getElementById('rainToast');
    if (existing) existing.remove();

    var toast = document.createElement('div');
    toast.id = 'rainToast';
    toast.textContent = message;
    toast.style.cssText = 'position:fixed;bottom:200px;left:16px;z-index:200;padding:12px 16px;' +
      'background:rgba(15,23,42,0.9);border:1px solid rgba(125,211,252,0.3);border-radius:12px;' +
      'color:#e2e8f0;font-size:13px;box-shadow:0 10px 40px rgba(0,0,0,0.4);' +
      'animation:toastFadeIn 0.3s ease;';
    document.body.appendChild(toast);

    setTimeout(function() {
      toast.style.opacity = '0';
      setTimeout(function() { if (toast.parentNode) toast.remove(); }, 300);
    }, 4000);
  }

  // 键盘快捷键
  document.addEventListener('keydown', function(e) {
    var tag = document.activeElement && document.activeElement.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA') return;

    if (e.key === 'r' || e.key === 'R') {
      if (rainState.active) {
        stopRain();
      } else {
        RainSystem.medium();
      }
      e.preventDefault();
    } else if (e.key === 'Escape' && rainState.active) {
      stopRain();
    }
  });

})();
