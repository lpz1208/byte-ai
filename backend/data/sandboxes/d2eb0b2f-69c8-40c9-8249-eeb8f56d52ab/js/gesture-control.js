/**
 * gesture-control.js - MediaPipe 手势控制模块
 * 控制：手掌位置控制视角、手掌大小控制缩放、捏合点击、握拳暂停
 * 依赖：Cesium viewer 全局变量
 */

(function() {
  'use strict';

  // ========== 全局状态 ==========
  const STATE = {
    enabled: false,
    loading: false,
    hands: null,
    stream: null,
    frameRequest: null,
    videoEl: null,
    canvasEl: null,
    cursorEl: null,
    toastEl: null,
    helpEl: null,
    pinchProgressEl: null,
    smX: 0.5,
    smY: 0.5,
    handSize: 0.2,
    isPinching: false,
    pinchStart: 0,
    didClick: false,
    isMovingForward: false,
    isMovingBackward: false,
    cesiumDefaultEnabled: true,
    toastTimer: null
  };

  // 配置参数
  const CONFIG = {
    // 手掌大小阈值（手腕到中指距离）
    handSizeThreshold: {
      forward: 0.28,      // 变大超过此值持续前进
      backward: 0.14,     // 变小低于此值持续后退
    },
    // 视角死区（从中心 0.5 计算）
    viewDeadZone: 0.15,
    // 旋转速度
    rotateSpeed: 0.015,
    // 缩放速度（每秒移动当前高度的比例）
    zoomSpeed: 0.08,
    // 捏合点击保持时间
    pinchHoldTime: 200,
    // 平滑系数
    smoothFactor: 0.85
  };

  // ========== 手势识别辅助函数 ==========

  function isClickReady(lm) {
    // 食指伸出，其他三指弯曲
    const indexExtended = lm[8].y < lm[5].y - 0.02;
    const middleCurled = lm[12].y > lm[9].y - 0.02;
    const ringCurled = lm[16].y > lm[13].y - 0.02;
    const pinkyCurled = lm[20].y > lm[17].y - 0.02;
    return indexExtended && middleCurled && ringCurled && pinkyCurled;
  }

  function isFist(lm) {
    // 四指全部弯曲
    const indexCurled = lm[8].y > lm[5].y - 0.02;
    const middleCurled = lm[12].y > lm[9].y - 0.02;
    const ringCurled = lm[16].y > lm[13].y - 0.02;
    const pinkyCurled = lm[20].y > lm[17].y - 0.02;
    return indexCurled && middleCurled && ringCurled && pinkyCurled;
  }

  // ========== UI 函数 ==========

  function showToast(msg, duration) {
    duration = duration || 2200;
    STATE.toastEl.textContent = msg;
    STATE.toastEl.classList.add('show');
    clearTimeout(STATE.toastTimer);
    STATE.toastTimer = setTimeout(function() {
      STATE.toastEl.classList.remove('show');
    }, duration);
  }

  // ========== MediaPipe 加载 ==========

  function loadScript(src) {
    return new Promise(function(resolve, reject) {
      const script = document.createElement('script');
      script.src = src;
      script.crossOrigin = 'anonymous';
      script.onload = resolve;
      script.onerror = function() {
        reject(new Error('脚本加载失败：' + src));
      };
      document.head.appendChild(script);
    });
  }

  function loadMediaPipe() {
    if (window.Hands) return Promise.resolve();
    showToast('正在加载手势识别引擎...', 4000);
    return Promise.all([
      loadScript('https://cdn.jsdelivr.net/npm/@mediapipe/hands/hands.js'),
      loadScript('https://cdn.jsdelivr.net/npm/@mediapipe/drawing_utils/drawing_utils.js')
    ]);
  }

  // ========== 摄像头控制 ==========

  async function startVideoStream() {
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      throw new Error('当前浏览器不支持调用摄像头');
    }

    if (STATE.stream) {
      STATE.stream.getTracks().forEach(function(track) { track.stop(); });
      STATE.stream = null;
    }

    const stream = await navigator.mediaDevices.getUserMedia({
      video: { width: { ideal: 640 }, height: { ideal: 480 } },
      audio: false
    });
    STATE.stream = stream;
    STATE.videoEl.srcObject = stream;
    await STATE.videoEl.play();
  }

  function stopVideoStream() {
    if (STATE.frameRequest) {
      cancelAnimationFrame(STATE.frameRequest);
      STATE.frameRequest = null;
    }
    if (STATE.stream) {
      STATE.stream.getTracks().forEach(function(track) { track.stop(); });
      STATE.stream = null;
    }
    if (STATE.videoEl && STATE.videoEl.srcObject) {
      STATE.videoEl.srcObject = null;
    }
  }

  // ========== 手势处理循环 ==========

  function startFrameLoop(hands) {
    let lastTime = Date.now();

    function tick() {
      if (!STATE.enabled) return;

      const now = Date.now();
      const dt = (now - lastTime) / 1000;
      lastTime = now;

      if (STATE.videoEl.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) {
        hands.send({ image: STATE.videoEl });
      }

      // 持续缩放控制（仅在非捏合和非暂停状态）
      if (!STATE.isPinching) {
        const camHeight = viewer.camera.positionCartographic.height || 5000000;
        const zoomAmount = camHeight * CONFIG.zoomSpeed * dt;

        if (STATE.isMovingForward) {
          viewer.camera.zoomIn(zoomAmount);
        } else if (STATE.isMovingBackward) {
          viewer.camera.zoomOut(zoomAmount);
        }
      }

      STATE.frameRequest = requestAnimationFrame(tick);
    }
    STATE.frameRequest = requestAnimationFrame(tick);
  }

  function onHandFrame(results) {
    if (!STATE.enabled) return;

    const ctx = STATE.canvasEl.getContext('2d');
    const w = STATE.canvasEl.width;
    const h = STATE.canvasEl.height;
    ctx.clearRect(0, 0, w, h);
    ctx.drawImage(STATE.videoEl, 0, 0, w, h);

    if (!results.multiHandLandmarks || !results.multiHandLandmarks.length) {
      STATE.cursorEl.classList.remove('visible');
      STATE.pinchProgressEl.classList.remove('visible');
      STATE.isMovingForward = false;
      STATE.isMovingBackward = false;
      return;
    }

    const lm = results.multiHandLandmarks[0];
    const indexTip = lm[8];
    const thumbTip = lm[4];
    const wrist = lm[0];
    const middleTip = lm[12];

    // 绘制手部骨架
    if (window.drawConnectors && window.HAND_CONNECTIONS) {
      window.drawConnectors(ctx, lm, window.HAND_CONNECTIONS, { color: '#7dd3fc', lineWidth: 2 });
      window.drawLandmarks(ctx, lm, { color: '#fff', lineWidth: 1, radius: 2 });
    }

    // 平滑处理
    STATE.smX = STATE.smX * CONFIG.smoothFactor + indexTip.x * (1 - CONFIG.smoothFactor);
    STATE.smY = STATE.smY * CONFIG.smoothFactor + indexTip.y * (1 - CONFIG.smoothFactor);

    // 计算手掌大小（手腕到中指距离）
    const currentHandSize = Math.hypot(wrist.x - middleTip.x, wrist.y - middleTip.y);
    STATE.handSize = STATE.handSize * CONFIG.smoothFactor + currentHandSize * (1 - CONFIG.smoothFactor);

    // 更新光标位置
    const screenX = (1 - STATE.smX) * window.innerWidth;
    const screenY = STATE.smY * window.innerHeight;
    STATE.cursorEl.style.left = screenX + 'px';
    STATE.cursorEl.style.top = screenY + 'px';
    STATE.cursorEl.classList.add('visible');

    // 手势状态检测
    const fist = isFist(lm);
    const clickReady = !fist && isClickReady(lm);
    const pinchDist = Math.hypot(thumbTip.x - indexTip.x, thumbTip.y - indexTip.y);
    const isPinching = !fist && pinchDist < 0.06;

    STATE.cursorEl.classList.toggle('pointing', clickReady);
    STATE.cursorEl.classList.toggle('paused', fist);
    STATE.cursorEl.classList.toggle('moving-forward', STATE.isMovingForward);
    STATE.cursorEl.classList.toggle('moving-backward', STATE.isMovingBackward);

    // 握拳暂停
    if (fist) {
      STATE.isPinching = false;
      STATE.didClick = false;
      STATE.isMovingForward = false;
      STATE.isMovingBackward = false;
      STATE.pinchProgressEl.classList.remove('visible');
      return;
    }

    // 捏合点击
    if (clickReady) {
      if (isPinching) {
        if (!STATE.isPinching) {
          STATE.pinchStart = Date.now();
          STATE.isPinching = true;
          STATE.didClick = false;
        }
        const progress = Math.min((Date.now() - STATE.pinchStart) / CONFIG.pinchHoldTime, 1);
        STATE.pinchProgressEl.style.left = screenX + 'px';
        STATE.pinchProgressEl.style.top = screenY + 'px';
        STATE.pinchProgressEl.style.setProperty('--p', progress);
        STATE.pinchProgressEl.classList.add('visible');

        if (progress >= 1 && !STATE.didClick) {
          STATE.didClick = true;
          triggerClick(screenX, screenY);
        }
      } else {
        STATE.isPinching = false;
        STATE.didClick = false;
        STATE.pinchProgressEl.classList.remove('visible');
      }
      return;
    }

    STATE.isPinching = false;
    STATE.didClick = false;
    STATE.pinchProgressEl.classList.remove('visible');

    // 手掌大小控制缩放（前进/后退）
    if (STATE.handSize > CONFIG.handSizeThreshold.forward) {
      STATE.isMovingForward = true;
      STATE.isMovingBackward = false;
    } else if (STATE.handSize < CONFIG.handSizeThreshold.backward) {
      STATE.isMovingForward = false;
      STATE.isMovingBackward = true;
    } else {
      STATE.isMovingForward = false;
      STATE.isMovingBackward = false;
    }

    // 手掌位置控制视角
    const dx = STATE.smX - 0.5;
    const dy = STATE.smY - 0.5;

    // 上下视角
    if (dy < -CONFIG.viewDeadZone) {
      viewer.camera.rotateUp(CONFIG.rotateSpeed);
    } else if (dy > CONFIG.viewDeadZone) {
      viewer.camera.rotateUp(-CONFIG.rotateSpeed);
    }

    // 左右旋转
    if (dx < -CONFIG.viewDeadZone) {
      viewer.camera.rotateRight(-CONFIG.rotateSpeed);
    } else if (dx > CONFIG.viewDeadZone) {
      viewer.camera.rotateRight(CONFIG.rotateSpeed);
    }
  }

  // ========== 点击触发 ==========

  function triggerClick(x, y) {
    // 先尝试点击 DOM 元素
    const element = document.elementFromPoint(x, y);
    if (element && element !== STATE.cursorEl && element !== STATE.canvasEl &&
        element.tagName !== 'CANVAS') {
      // 触发点击事件
      element.click();
      showToast('已点击: ' + (element.textContent || element.tagName).substring(0, 15));
      return;
    }

    // 然后尝试点击 Cesium 场景
    const canvas = viewer.scene.canvas;
    const rect = canvas.getBoundingClientRect();
    const x2 = x - rect.left;
    const y2 = y - rect.top;

    const picked = viewer.scene.pick(new Cesium.Cartesian2(x2, y2));
    if (picked && picked.id instanceof Cesium.Entity) {
      viewer.flyTo(picked.id, { duration: 1.5 });
      showToast('已飞往选中位置');
      return;
    }
    showToast('点击位置: ' + Math.round(x) + ', ' + Math.round(y), 1400);
  }

  // ========== 启用/禁用手势 ==========

  async function enableGesture() {
    if (STATE.enabled || STATE.loading) return;
    STATE.loading = true;

    try {
      await loadMediaPipe();

      const hands = new window.Hands({
        locateFile: function(file) { return 'https://cdn.jsdelivr.net/npm/@mediapipe/hands/' + file; }
      });
      hands.setOptions({
        maxNumHands: 1,
        modelComplexity: 0,
        minDetectionConfidence: 0.6,
        minTrackingConfidence: 0.5
      });
      hands.onResults(onHandFrame);
      STATE.hands = hands;

      await startVideoStream();

      // 禁用 Cesium 默认输入
      const ctrl = viewer.scene.screenSpaceCameraController;
      STATE.cesiumDefaultEnabled = ctrl.enableInputs;
      ctrl.enableInputs = false;

      document.body.classList.add('gesture-active');
      STATE.enabled = true;
      STATE.loading = false;
      startFrameLoop(hands);

      // 更新按钮状态
      const gestureBtn = document.getElementById('btnGesture');
      if (gestureBtn) gestureBtn.classList.add('active-gesture');

      showToast('手势已启用，按 G 退出');
      setTimeout(function() { STATE.helpEl && STATE.helpEl.classList.add('faded'); }, 5000);
    } catch (error) {
      STATE.loading = false;
      console.error(error);
      showToast(error.message || '启用失败，请检查摄像头权限', 4200);
    }
  }

  function disableGesture() {
    if (!STATE.enabled) return;
    STATE.enabled = false;

    stopVideoStream();

    // 恢复 Cesium 默认输入
    viewer.scene.screenSpaceCameraController.enableInputs = STATE.cesiumDefaultEnabled;

    document.body.classList.remove('gesture-active');
    STATE.helpEl && STATE.helpEl.classList.remove('faded');
    STATE.cursorEl && STATE.cursorEl.classList.remove('visible', 'pointing', 'paused', 'moving-forward', 'moving-backward');
    STATE.pinchProgressEl && STATE.pinchProgressEl.classList.remove('visible');
    STATE.isPinching = false;
    STATE.didClick = false;
    STATE.isMovingForward = false;
    STATE.isMovingBackward = false;

    // 更新按钮状态
    const gestureBtn = document.getElementById('btnGesture');
    if (gestureBtn) gestureBtn.classList.remove('active-gesture');

    showToast('手势模式已关闭');
  }

  function toggleGesture() {
    STATE.enabled ? disableGesture() : enableGesture();
  }

  // ========== 初始化 ==========

  function init() {
    // 创建手势 UI
    const tpl = '<video id="gesture-video" autoplay playsinline muted></video>' +
                '<canvas id="gesture-preview" width="320" height="240"></canvas>' +
                '<div id="gesture-cursor"></div>' +
                '<div id="gesture-pinch-progress"></div>' +
                '<div id="gesture-toast"></div>' +
                '<div id="gesture-recording">REC</div>' +
                '<div id="gesture-help">' +
                  '<div id="gesture-help-title">GESTURE MODE</div>' +
                  '<div>手掌移动：控制视角方向</div>' +
                  '<div>手掌变大：前进（靠近）</div>' +
                  '<div>手掌变小：后退（远离）</div>' +
                  '<div>握拳：暂停</div>' +
                  '<div>捏合手指：点击按钮/场景</div>' +
                  '<div>按 G 退出</div>' +
                '</div>';
    const wrap = document.createElement('div');
    wrap.id = 'gesture-ui-root';
    wrap.innerHTML = tpl;
    document.body.appendChild(wrap);

    STATE.videoEl = document.getElementById('gesture-video');
    STATE.canvasEl = document.getElementById('gesture-preview');
    STATE.cursorEl = document.getElementById('gesture-cursor');
    STATE.toastEl = document.getElementById('gesture-toast');
    STATE.helpEl = document.getElementById('gesture-help');
    STATE.pinchProgressEl = document.getElementById('gesture-pinch-progress');

    // 键盘快捷键
    document.addEventListener('keydown', function(event) {
      const tag = document.activeElement && document.activeElement.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA') return;

      if (event.key === 'g' || event.key === 'G') {
        event.preventDefault();
        toggleGesture();
      } else if (event.key === 'Escape' && STATE.enabled) {
        disableGesture();
      }
    });

    // URL 参数自动启动
    if (new URLSearchParams(location.search).get('gesture') === '1') {
      setTimeout(function() { enableGesture(); }, 1500);
    }
  }

  // 导出到全局
  window.GestureControl = {
    init: init,
    enable: enableGesture,
    disable: disableGesture,
    toggle: toggleGesture,
    isEnabled: function() { return STATE.enabled; }
  };

})();
