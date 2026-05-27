/**
 * path-tour.js - 路径导览功能
 * 让摄像头沿着导航路径移动，提供第一人称/第三人称视角
 * 依赖：Cesium viewer, navigation.js
 */

(function() {
  'use strict';

  // 导览状态
  var tourState = {
    active: false,
    paused: false,
    path: null,           // 当前路径坐标数组
    currentIndex: 0,      // 当前位置索引
    speed: 0.3,           // 移动速度系数（默认更慢）
    viewMode: 'third',    // 视角模式: first(第一人称), third(第三人称), top(俯视)
    timer: null,
    totalPoints: 0,
    progress: 0
  };

  // 视角配置
  var viewConfigs = {
    first: {
      offset: new Cesium.HeadingPitchRange(0, -0.1, 8),    // 正前方，略微俯视
      heightOffset: 2                                      // 行人视线高度
    },
    third: {
      offset: new Cesium.HeadingPitchRange(0, -0.4, 60),   // 后上方，平缓俯视
      heightOffset: 15
    },
    top: {
      offset: new Cesium.HeadingPitchRange(0, -Math.PI / 2.3, 100), // 顶部俯视
      heightOffset: 60
    }
  };

  // 从 edges 提取连续坐标
  function extractPathFromEdges(edges) {
    if (!edges || edges.length === 0) return null;
    if (typeof edgeMap === 'undefined') {
      console.error('edgeMap 未定义，请确保 roadGraph.js 已加载');
      return null;
    }

    var merged = [];
    edges.forEach(function(edge, idx) {
      var edgeData = edgeMap[edge];
      if (!edgeData) {
        console.warn('Edge ' + edge + ' 不存在于 edgeMap 中');
        return;
      }

      for (var k = 0; k < edgeData.coordinates.length; k++) {
        // 跳过重复点（除第一个点外）
        if (idx > 0 && k === 0) {
          var last = merged[merged.length - 1];
          if (Math.abs(edgeData.coordinates[k][0] - last[0]) +
              Math.abs(edgeData.coordinates[k][1] - last[1]) < 1e-6) {
            continue;
          }
        }
        merged.push(edgeData.coordinates[k]);
      }
    });

    return merged;
  }

  // 计算两点间的方位角（用于相机朝向）
  function calculateHeading(from, to) {
    var fromCart = Cesium.Cartographic.fromDegrees(from[0], from[1]);
    var toCart = Cesium.Cartographic.fromDegrees(to[0], to[1]);

    var dx = toCart.longitude - fromCart.longitude;
    var dy = toCart.latitude - fromCart.latitude;

    return Math.atan2(dx, dy);
  }

  // 更新导览进度
  function updateProgress() {
    var progress = tourState.currentIndex / tourState.totalPoints;
    tourState.progress = progress;

    // 更新进度条
    var progressBar = document.getElementById('tourProgressBar');
    if (progressBar) {
      progressBar.style.width = (progress * 100) + '%';
    }

    var progressText = document.getElementById('tourProgressText');
    if (progressText) {
      progressText.textContent = Math.round(progress * 100) + '%';
    }
  }

  // 移动到下一个点
  function moveToNextPoint() {
    if (!tourState.active || tourState.paused) return;

    if (tourState.currentIndex >= tourState.path.length - 1) {
      // 到达终点
      stopTour();
      showToast('已到达目的地');
      return;
    }

    var currentPoint = tourState.path[tourState.currentIndex];
    var nextPoint = tourState.path[Math.min(tourState.currentIndex + 1, tourState.path.length - 1)];

    // 计算相机位置和朝向
    var position = Cesium.Cartesian3.fromDegrees(
      currentPoint[0],
      currentPoint[1],
      (currentPoint[2] || 20) + viewConfigs[tourState.viewMode].heightOffset
    );

    var heading = calculateHeading(currentPoint, nextPoint);
    var config = viewConfigs[tourState.viewMode];

    // 计算两点间距离，动态调整飞行时间
    var distance = Math.sqrt(
      Math.pow(nextPoint[0] - currentPoint[0], 2) +
      Math.pow(nextPoint[1] - currentPoint[1], 2)
    ) * 111000; // 转换为米

    // 基础飞行时间 + 距离因子，更平滑的移动
    var baseDuration = 0.8; // 基础时间（秒）
    var distanceFactor = distance / 100; // 每100米增加时间
    var flyDuration = (baseDuration + distanceFactor) / tourState.speed;

    // 飞行到下一个位置
    viewer.camera.flyTo({
      destination: position,
      orientation: {
        heading: heading + config.offset.heading,
        pitch: config.offset.pitch,
        roll: 0
      },
      duration: Math.min(flyDuration, 3.0), // 限制最大飞行时间
      easingFunction: Cesium.EasingFunction.LINEAR_NONE, // 匀速移动
      complete: function() {
        tourState.currentIndex++;
        updateProgress();

        // 继续移动
        if (tourState.active && !tourState.paused) {
          tourState.timer = setTimeout(moveToNextPoint, 100);
        }
      }
    });
  }

  // 简单的提示消息函数
  function showToast(message) {
    var existing = document.getElementById('tourToast');
    if (existing) existing.remove();

    var toast = document.createElement('div');
    toast.id = 'tourToast';
    toast.textContent = message;
    toast.style.cssText = 'position:fixed;top:80px;left:50%;transform:translateX(-50%);' +
      'padding:10px 16px;background:rgba(15,23,42,0.9);border:1px solid rgba(125,211,252,0.3);' +
      'border-radius:8px;color:#e2e8f0;font-size:13px;z-index:200;box-shadow:0 4px 16px rgba(0,0,0,0.3);' +
      'animation:toastFadeIn 0.3s ease;';
    document.body.appendChild(toast);

    setTimeout(function() {
      toast.style.opacity = '0';
      toast.style.transition = 'opacity 0.3s';
      setTimeout(function() { if (toast.parentNode) toast.remove(); }, 300);
    }, 2500);
  }

  // 开始导览
  function startTour() {
    // 检查依赖
    if (typeof navCandidatePaths === 'undefined') {
      showToast('导航模块未加载');
      return;
    }

    // 获取当前选中的路径
    if (navCandidatePaths.length === 0) {
      showToast('请先计算导航路径');
      return;
    }

    var selectedPath = navCandidatePaths[navSelectedIdx];
    if (!selectedPath || !selectedPath.edges) {
      showToast('无效的路径数据');
      return;
    }

    // 提取路径坐标
    var pathCoords = extractPathFromEdges(selectedPath.edges);
    if (!pathCoords || pathCoords.length < 2) {
      showToast('路径数据不足');
      return;
    }

    // 初始化状态
    tourState.path = pathCoords;
    tourState.totalPoints = pathCoords.length - 1;
    tourState.currentIndex = 0;
    tourState.active = true;
    tourState.paused = false;

    // 显示导览控制面板
    showTourControl();

    // 禁用导航交互
    if (typeof resetNavigation === 'function') {
      resetNavigation();
    }

    showToast('开始全程导览，按空格键暂停');

    // 开始移动
    moveToNextPoint();
  }

  // 暂停/继续
  function togglePause() {
    if (!tourState.active) return;

    tourState.paused = !tourState.paused;

    var pauseBtn = document.getElementById('tourPauseBtn');
    if (pauseBtn) {
      pauseBtn.textContent = tourState.paused ? '继续' : '暂停';
    }

    if (!tourState.paused) {
      moveToNextPoint();
      showToast('继续导览');
    } else {
      if (tourState.timer) {
        clearTimeout(tourState.timer);
      }
      showToast('已暂停');
    }
  }

  // 停止导览
  function stopTour() {
    if (tourState.timer) {
      clearTimeout(tourState.timer);
      tourState.timer = null;
    }

    tourState.active = false;
    tourState.paused = false;
    tourState.path = null;
    tourState.currentIndex = 0;

    hideTourControl();
    showToast('导览已结束');
  }

  // 设置速度
  function setSpeed(speed) {
    tourState.speed = Math.max(0.1, Math.min(2.0, speed)); // 调整速度范围

    var speedDisplay = document.getElementById('tourSpeedDisplay');
    if (speedDisplay) {
      var speedPercent = Math.round(tourState.speed * 100);
      speedDisplay.textContent = speedPercent + '%';
    }
  }

  // 切换视角
  function switchViewMode(mode) {
    if (!['first', 'third', 'top'].includes(mode)) return;

    tourState.viewMode = mode;

    // 更新按钮状态
    document.querySelectorAll('.tour-view-btn').forEach(function(btn) {
      btn.classList.remove('active');
      if (btn.dataset.mode === mode) {
        btn.classList.add('active');
      }
    });

    var viewNames = { first: '第一人称', third: '第三人称', top: '俯视' };
    showToast('切换到' + viewNames[mode]);
  }

  // 显示导览控制面板
  function showTourControl() {
    var existing = document.getElementById('tourControlPanel');
    if (existing) {
      existing.remove();
    }

    var panel = document.createElement('div');
    panel.id = 'tourControlPanel';
    panel.innerHTML = `
      <div class="tour-header">
        <span>路径导览</span>
        <button id="tourCloseBtn" class="tour-close-btn">×</button>
      </div>
      <div class="tour-progress">
        <div class="tour-progress-bar">
          <div id="tourProgressBar" class="tour-progress-fill"></div>
        </div>
        <span id="tourProgressText" class="tour-progress-text">0%</span>
      </div>
      <div class="tour-controls">
        <div class="tour-row">
          <button id="tourPauseBtn" class="tour-btn">暂停</button>
          <button id="tourStopBtn" class="tour-btn tour-btn-stop">停止</button>
        </div>
        <div class="tour-row">
          <span class="tour-label">速度</span>
          <input type="range" id="tourSpeedSlider" class="tour-slider" min="0.1" max="2.0" step="0.1" value="0.3">
          <span id="tourSpeedDisplay" class="tour-value">30%</span>
        </div>
        <div class="tour-row">
          <span class="tour-label">视角</span>
          <button class="tour-view-btn" data-mode="first">第一人称</button>
          <button class="tour-view-btn active" data-mode="third">第三人称</button>
          <button class="tour-view-btn" data-mode="top">俯视</button>
        </div>
      </div>
    `;

    document.body.appendChild(panel);

    // 绑定事件
    document.getElementById('tourCloseBtn').addEventListener('click', stopTour);
    document.getElementById('tourPauseBtn').addEventListener('click', togglePause);
    document.getElementById('tourStopBtn').addEventListener('click', stopTour);

    document.getElementById('tourSpeedSlider').addEventListener('input', function() {
      setSpeed(parseFloat(this.value));
    });

    panel.querySelectorAll('.tour-view-btn').forEach(function(btn) {
      btn.addEventListener('click', function() {
        switchViewMode(this.dataset.mode);
      });
    });
  }

  // 隐藏导览控制面板
  function hideTourControl() {
    var panel = document.getElementById('tourControlPanel');
    if (panel) {
      panel.remove();
    }
  }

  // 键盘快捷键
  document.addEventListener('keydown', function(e) {
    if (!tourState.active) return;

    switch(e.code) {
      case 'Space':
        e.preventDefault();
        togglePause();
        break;
      case 'Escape':
        stopTour();
        break;
      case 'ArrowUp':
        setSpeed(tourState.speed + 0.1);
        showToast('速度: ' + Math.round(tourState.speed * 100) + '%');
        break;
      case 'ArrowDown':
        setSpeed(tourState.speed - 0.1);
        showToast('速度: ' + Math.round(tourState.speed * 100) + '%');
        break;
      case 'Digit1':
        switchViewMode('first');
        break;
      case 'Digit2':
        switchViewMode('third');
        break;
      case 'Digit3':
        switchViewMode('top');
        break;
    }
  });

  // 添加到全局
  window.PathTour = {
    start: startTour,
    pause: togglePause,
    stop: stopTour,
    setSpeed: setSpeed,
    switchView: switchViewMode,
    isActive: function() { return tourState.active; }
  };

  // 添加样式
  var style = document.createElement('style');
  style.textContent = `
    #tourControlPanel {
      position: fixed;
      bottom: 20px;
      left: 50%;
      transform: translateX(-50%);
      width: 320px;
      background: rgba(15, 23, 42, 0.9);
      backdrop-filter: blur(20px);
      border: 1px solid rgba(125, 211, 252, 0.3);
      border-radius: 16px;
      padding: 16px;
      z-index: 100;
      box-shadow: 0 10px 40px rgba(0, 0, 0, 0.5);
    }

    .tour-header {
      display: flex;
      justify-content: space-between;
      align-items: center;
      margin-bottom: 12px;
      color: #7dd3fc;
      font-size: 14px;
      font-weight: 600;
    }

    .tour-close-btn {
      background: none;
      border: none;
      color: #94a3b8;
      font-size: 20px;
      cursor: pointer;
      padding: 0;
      width: 24px;
      height: 24px;
      display: flex;
      align-items: center;
      justify-content: center;
    }

    .tour-close-btn:hover {
      color: #fff;
    }

    .tour-progress {
      margin-bottom: 12px;
    }

    .tour-progress-bar {
      height: 6px;
      background: rgba(255, 255, 255, 0.1);
      border-radius: 3px;
      overflow: hidden;
      margin-bottom: 4px;
    }

    .tour-progress-fill {
      height: 100%;
      background: linear-gradient(90deg, #7dd3fc, #a78bfa);
      width: 0%;
      transition: width 0.3s;
    }

    .tour-progress-text {
      font-size: 11px;
      color: #94a3b8;
      text-align: right;
      display: block;
    }

    .tour-row {
      display: flex;
      align-items: center;
      gap: 8px;
      margin-bottom: 8px;
    }

    .tour-row:last-child {
      margin-bottom: 0;
    }

    .tour-label {
      font-size: 11px;
      color: #94a3b8;
      min-width: 40px;
    }

    .tour-btn {
      flex: 1;
      padding: 10px 14px;
      background: rgba(125, 211, 252, 0.12);
      border: 1px solid rgba(125, 211, 252, 0.25);
      border-radius: 10px;
      color: #7dd3fc;
      font-size: 12px;
      font-weight: 500;
      cursor: pointer;
      transition: all 0.2s;
    }

    .tour-btn:hover {
      background: rgba(125, 211, 252, 0.22);
      border-color: rgba(125, 211, 252, 0.4);
      transform: translateY(-1px);
    }

    .tour-btn-stop {
      border-color: rgba(248, 113, 113, 0.4);
      color: #f87171;
      background: rgba(248, 113, 113, 0.1);
    }

    .tour-btn-stop:hover {
      background: rgba(248, 113, 113, 0.18);
      border-color: rgba(248, 113, 113, 0.6);
    }

    .tour-slider {
      flex: 1;
      height: 5px;
      -webkit-appearance: none;
      appearance: none;
      background: rgba(255, 255, 255, 0.08);
      border-radius: 3px;
      outline: none;
      margin: 0 10px;
    }

    .tour-slider::-webkit-slider-thumb {
      -webkit-appearance: none;
      appearance: none;
      width: 16px;
      height: 16px;
      background: linear-gradient(135deg, #7dd3fc, #a78bfa);
      border-radius: 50%;
      cursor: pointer;
      box-shadow: 0 2px 6px rgba(125, 211, 252, 0.3);
      transition: transform 0.15s;
    }

    .tour-slider::-webkit-slider-thumb:hover {
      transform: scale(1.1);
    }

    .tour-slider::-moz-range-thumb {
      width: 16px;
      height: 16px;
      background: linear-gradient(135deg, #7dd3fc, #a78bfa);
      border-radius: 50%;
      cursor: pointer;
      border: none;
      box-shadow: 0 2px 6px rgba(125, 211, 252, 0.3);
    }

    .tour-value {
      font-size: 12px;
      color: #7dd3fc;
      min-width: 45px;
      text-align: right;
      font-weight: 500;
    }

    .tour-view-btn {
      flex: 1;
      padding: 6px 8px;
      background: rgba(255, 255, 255, 0.05);
      border: 1px solid rgba(255, 255, 255, 0.1);
      border-radius: 6px;
      color: #94a3b8;
      font-size: 11px;
      cursor: pointer;
      transition: all 0.2s;
    }

    .tour-view-btn:hover {
      background: rgba(255, 255, 255, 0.1);
    }

    .tour-view-btn.active {
      background: rgba(125, 211, 252, 0.2);
      border-color: rgba(125, 211, 252, 0.5);
      color: #7dd3fc;
    }

    @keyframes toastFadeIn {
      from {
        opacity: 0;
        transform: translateX(-50%) translateY(-10px);
      }
      to {
        opacity: 1;
        transform: translateX(-50%) translateY(0);
      }
    }
  `;
  document.head.appendChild(style);

})();
