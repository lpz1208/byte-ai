/**
 * ui-controllers.js - UI 事件绑定与面板切换
 * 包含：时间滑块、阴影分析按钮、包围盒按钮、导航按钮、
 *       积水按钮、风场按钮、预报选择、AI 聊天、Tab 切换
 * 依赖：config.js, coordinate.js, cesium-init.js, shadow.js,
 *       weather.js, wind.js, flood.js, navigation.js, nsga.js
 */

// ========== 时间滑块 ==========
document.getElementById('timeSlider').addEventListener('input', function () {
  var hours = parseFloat(this.value);
  var h = Math.floor(hours);
  var m = Math.round((hours - h) * 60);
  document.getElementById('timeDisplay').textContent =
    String(h).padStart(2, '0') + ':' + String(m).padStart(2, '0');

  var date = new Date(2025, 6, 21, h, m, 0);
  viewer.clock.currentTime = Cesium.JulianDate.fromDate(date);

  if (heatmapVisible) {
    var snapped = Math.round(hours / PRELOAD_STEP) * PRELOAD_STEP;
    if (preloadedData[snapped]) {
      switchToPreloadedTime(snapped);
    }
  }
});

// ========== 阴影分析按钮 ==========
document.getElementById('btnAnalyze').addEventListener('click', function () {
  if (!tilesetLoaded) { alert('3D 模型尚未加载完成，请等待'); return; }
  if (isAnalyzing) return;
  isAnalyzing = true;
  this.disabled = true;
  resetNavigation();
  document.getElementById('analyzeStatus').textContent = '正在准备分析...';

  var hours = parseFloat(document.getElementById('timeSlider').value);
  var h = Math.floor(hours);
  var m = Math.round((hours - h) * 60);
  var date = new Date(2025, 6, 21, h, m, 0);
  viewer.clock.currentTime = Cesium.JulianDate.fromDate(date);

  setTimeout(function () {
    runShadowAnalysis(function (ratios) {
      currentShadowRatios = ratios;
      isAnalyzing = false;
      document.getElementById('btnAnalyze').disabled = false;
      document.getElementById('analyzeStatus').textContent = '分析完成，点击路网节点开始导航';
      document.getElementById('btnHeatmap').disabled = false;
    });
  }, 500);
});

// ========== 热力图按钮 ==========
document.getElementById('btnHeatmap').addEventListener('click', function () {
  if (!currentShadowRatios) { alert('请先执行阴影分析'); return; }
  toggleHeatmap();
});

// ========== 导航按钮 ==========
document.getElementById('btnStartNav').addEventListener('click', function () {
  var panel = document.getElementById('navPanel');
  var isActive = panel.classList.contains('active-nav');
  if (!isActive) {
    panel.classList.add('active-nav');
    navState.active = true;
    setupNavClickHandler();
    var btn = this;
    if (!footprintsLoaded) {
      btn.textContent = '加载建筑数据...';
      loadBuildingFootprints(function () {
        buildBuildingNameMap();
        populateNavBuildingSelects();
        btn.textContent = '关闭导航';
      });
    } else {
      populateNavBuildingSelects();
      btn.textContent = '关闭导航';
    }
  } else {
    resetNavigation();
    panel.classList.remove('active-nav');
    this.textContent = '启动导航';
  }
});

// ========== 建筑下拉框选择同步 ==========
document.getElementById('navStartSel').addEventListener('change', function () {
  if (this.value) setNavStart(this.value);
});
document.getElementById('navEndSel').addEventListener('change', function () {
  if (this.value) setNavEnd(this.value);
});

// ========== 计算路线按钮 ==========
document.getElementById('btnCalcRoute').addEventListener('click', function () {
  calcRoute();
});

// ========== 重置导航 ==========
document.getElementById('btnResetNav').addEventListener('click', function () {
  resetNavigation();
});

// ========== 恢复初始状态 ==========
document.getElementById('btnResetAll').addEventListener('click', function () {
  resetAllVisualization();
});

// ========== 路网显隐 ==========
document.getElementById('btnToggleRoad').addEventListener('click', function () {
  var keys, i;
  if (this.dataset.hidden === '1') {
    keys = Object.keys(edgeEntities);
    for (i = 0; i < keys.length; i++) edgeEntities[keys[i]].show = true;
    keys = Object.keys(nodeEntities);
    for (i = 0; i < keys.length; i++) nodeEntities[keys[i]].show = true;
    this.dataset.hidden = '0';
    this.style.filter = '';
    this.style.opacity = '';
  } else {
    keys = Object.keys(edgeEntities);
    for (i = 0; i < keys.length; i++) edgeEntities[keys[i]].show = false;
    keys = Object.keys(nodeEntities);
    for (i = 0; i < keys.length; i++) nodeEntities[keys[i]].show = false;
    this.dataset.hidden = '1';
    this.style.filter = 'grayscale(0.5)';
    this.style.opacity = '0.5';
  }
});

// ========== AI 聊天按钮（现在是圆形模式按钮） ==========
document.getElementById('btnAiChat').addEventListener('click', function () {
  if (!navState.active) {
    navState.active = true;
    setupNavClickHandler();
    var panel = document.getElementById('navPanel');
    panel.classList.add('active-nav');
    document.getElementById('btnStartNav').textContent = '关闭导航';
  }
  if (!footprintsLoaded) {
    this.disabled = true;
    this.innerHTML = '<span>加载...</span>';
    var self = this;
    loadBuildingFootprints(function () {
      buildBuildingNameMap();
      populateNavBuildingSelects();
      self.disabled = false;
      self.innerHTML = '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2a10 10 0 0110 10c0 5.52-4.48 10-10 10S2 17.52 2 12 6.48 2 12 2z"/><path d="M8 14s1.5 2 4 2 4-2 4-2"/><circle cx="9" cy="9" r="1" fill="currentColor"/><circle cx="15" cy="9" r="1" fill="currentColor"/></svg><span>AI</span>';
      handleAiChat();
    });
    return;
  }
  handleAiChat();
});

// ========== AI 聊天回车发送 ==========
document.getElementById('aiChatInput').addEventListener('keydown', function (e) {
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault();
    document.getElementById('btnAiChat').click();
  }
});

// ========== 圆形模式按钮 ==========
document.querySelectorAll('.mode-circle-btn[data-mode]').forEach(function (btn) {
  btn.addEventListener('click', function () {
    var mode = this.dataset.mode;
    // AI 模式走自己的逻辑
    if (mode === 'ai') return;
    // 预留按钮
    if (this.disabled) return;
    // 激活导航面板
    if (!navState.active) {
      navState.active = true;
      setupNavClickHandler();
      document.getElementById('navPanel').classList.add('active-nav');
      document.getElementById('btnStartNav').textContent = '关闭导航';
    }
    // 切换 active 样式
    document.querySelectorAll('.mode-circle-btn').forEach(function (b) {
      if (b.dataset.mode !== 'ai' && !b.disabled) b.classList.remove('active');
    });
    this.classList.add('active');
  });
});

// ========== 积水按钮 ==========
document.getElementById('btnFlood').addEventListener('click', async function () {
  if (!tilesetLoaded) { alert('请等待 3D 模型加载完成'); return; }
  this.disabled = true;
  this.textContent = '采样中...';

  if (!nodeHeights) { await sampleRoadHeights(); }

  var rainfall = parseInt(document.getElementById('rainfallSlider').value);
  var result = computeFlooding(rainfall);

  if (result) {
    floodVisible = true;
    updateFloodColors(currentFloodDepths);

    var t = floodThresholds || [0.0002, 0.017, 0.047];
    var heavy = graphEdges.filter(function(e){ return e._floodDepth >= t[2]; }).length;
    var mid = graphEdges.filter(function(e){ return e._floodDepth >= t[1] && e._floodDepth < t[2]; }).length;
    var light = graphEdges.filter(function(e){ return e._floodDepth >= t[0] && e._floodDepth < t[1]; }).length;

    document.getElementById('floodStatus').textContent =
      '轻微' + light + '段 中度' + mid + '段 严重' + heavy + '段';
    this.textContent = '更新分析';
    if (window._redrawFloodCharts) window._redrawFloodCharts();
  }

  this.disabled = false;
});

// ========== 积水滑块实时更新 ==========
document.getElementById('rainfallSlider').addEventListener('input', function () {
  if (floodVisible && nodeHeights) {
    var rainfall = parseInt(this.value);
    var result = computeFlooding(rainfall);
    if (result) updateFloodColors(currentFloodDepths);
    var t = floodThresholds || [0.0002, 0.017, 0.047];
    var heavy = graphEdges.filter(function(e){ return e._floodDepth >= t[2]; }).length;
    var mid = graphEdges.filter(function(e){ return e._floodDepth >= t[1] && e._floodDepth < t[2]; }).length;
    var light = graphEdges.filter(function(e){ return e._floodDepth >= t[0] && e._floodDepth < t[1]; }).length;
    document.getElementById('floodStatus').textContent =
      '降雨' + rainfall + 'mm: 轻微' + light + '段 中度' + mid + '段 严重' + heavy + '段';
    if (window._redrawFloodCharts) window._redrawFloodCharts();
  }
});

// ========== 风场按钮 ==========
document.getElementById('btnWind').addEventListener('click', function () {
  if (windVisible) {
    clearWindField();
    windVisible = false;
    this.textContent = '模拟风场';
  } else {
    if (!tilesetLoaded) { alert('请等待 3D 模型加载完成'); return; }
    this.textContent = '加载中...';
    this.disabled = true;
    if (window._showWindLoading) window._showWindLoading();
    var btnWind = this;

    function doWindSim() {
      var wd = computeWindField();
      currentWindSpeeds = sampleRoadWind(wd);

      graphEdges.forEach(function (edge) {
        edge._windSpeed = currentWindSpeeds[edge.id];
        edge._windDensity = currentWindSpeeds[edge.id] / wd.speed;
      });

      var calmCount = 0, modCount = 0, gustCount = 0;
      graphEdges.forEach(function (edge) {
        var ws = currentWindSpeeds[edge.id];
        var ratio = ws / wd.speed;
        if (ratio < 0.5) calmCount++;
        else if (ratio > 1.3) gustCount++;
        else modCount++;
      });

      startArrowAnimation(wd);
      windVisible = true;
      btnWind.textContent = '停止风场';
      btnWind.disabled = false;
      document.getElementById('windStatus').textContent =
        '静风' + calmCount + '段 适中' + modCount + '段 强风' + gustCount + '段';
      if (window._redrawWindCharts) window._redrawWindCharts();
    }

    if (footprintsLoaded && buildingFootprints && buildingFootprints.length > 0) {
      if (surfaceFeaturesLoaded) { doWindSim(); }
      else { loadSurfaceFeatures(function () { doWindSim(); }); }
    } else {
      loadBuildingFootprints(function () {
        if (!buildingFootprints || buildingFootprints.length === 0) {
          btnWind.textContent = '模拟风场';
          btnWind.disabled = false;
          document.getElementById('windStatus').textContent = '建筑足迹数据加载失败';
          return;
        }
        loadSurfaceFeatures(function () { doWindSim(); });
      });
    }
  }
});

// ========== 预报列表点击联动 ==========
document.getElementById('forecastList').addEventListener('click', function (e) {
  var half = e.target.closest('.forecast-half');
  if (!half) return;
  var row = half.closest('.forecast-row');
  if (!row) return;

  document.querySelectorAll('.forecast-half').forEach(function (h) { h.classList.remove('active'); });
  document.querySelectorAll('.forecast-row').forEach(function (r) { r.classList.remove('selected'); });
  half.classList.add('active');
  row.classList.add('selected');

  var date = row.dataset.date;
  var period = half.dataset.period;
  if (typeof forecastData === 'undefined' || !forecastData) return;
  var cast = null;
  for (var i = 0; i < forecastData.casts.length; i++) {
    if (forecastData.casts[i].date === date) { cast = forecastData.casts[i]; break; }
  }
  if (!cast) return;

  var isDay = period === 'day';
  var weather = isDay ? cast.dayweather : cast.nightweather;
  var wind = isDay ? cast.daywind : cast.nightwind;
  var power = isDay ? cast.daypower : cast.nightpower;
  var temp = isDay ? cast.daytemp : cast.nighttemp;
  var level = parseInt(power) || 3;
  var speed = BEAUFORT_MPS[Math.min(level, 8)];

  var info = document.getElementById('forecastInfo');
  info.textContent = wind + '风' + power + '级 → ' + speed.toFixed(1) + 'm/s, ' + weather + ' ' + temp + '℃';
  info.style.color = '#0284c7';

  if (typeof forecastOverrideWind === 'function') {
    forecastOverrideWind(wind, speed);
  }
});

// ========== Tab 切换 ==========
function activateTab(tab) {
  var tabs = document.querySelectorAll('.nav-tab');
  tabs.forEach(function(t) { t.classList.remove('active'); });
  event.target.classList.add('active');
}

// ========== 分析面板切换 ==========
function switchAnalysis(panel, btn) {
  document.querySelectorAll('.analysis-toggle').forEach(function(b) { b.classList.remove('active'); });
  btn.classList.add('active');
  document.querySelectorAll('.analysis-panel').forEach(function(p) { p.classList.remove('active'); });
  var target = document.getElementById(panel + 'Panel');
  if (target) target.classList.add('active');
  if (panel === 'flood' && window._redrawFloodCharts) {
    setTimeout(function () { window._redrawFloodCharts(); }, 50);
  }
  if (panel === 'wind' && window._redrawWindCharts) {
    setTimeout(function () { window._redrawWindCharts(); }, 50);
  }
}
