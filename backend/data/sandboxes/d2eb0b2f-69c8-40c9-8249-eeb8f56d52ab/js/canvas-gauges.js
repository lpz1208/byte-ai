/**
 * canvas-gauges.js - Canvas 可视化组件模块
 * 包含：太阳弧仪表盘、积水仪表盘 + 竖向条形图、
 *       风场纵向渐变图例 + 环形统计图、二维路网小地图
 * 依赖：config.js, coordinate.js, cesium-init.js, shadow.js, wind.js, flood.js
 */

// ========== 积水仪表盘 + 条形统计 ==========
(function () {
  var gaugeEl = document.getElementById('floodGaugeCanvas');
  if (!gaugeEl) return;
  var ctx = gaugeEl.getContext('2d');
  var dpr = window.devicePixelRatio || 1;

  function sizeCanvas() {
    var wrap = gaugeEl.parentElement;
    if (!wrap) return;
    var w = wrap.clientWidth;
    var h = wrap.clientHeight;
    if (w < 10 || h < 10) return;
    gaugeEl.width = w * dpr;
    gaugeEl.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    return { w: w, h: h };
  }

  function drawGauge() {
    var dim = sizeCanvas();
    if (!dim) return;
    var w = dim.w, h = dim.h;
    ctx.clearRect(0, 0, w, h);
    var r = Math.max(4, Math.min(w - 6, h / 2 - 2));
    var cx = w - 3;
    var cy = h / 2;
    var val = parseInt(document.getElementById('rainfallSlider').value);
    var ratio = Math.max(0, Math.min(1, (val - 10) / 190));

    ctx.beginPath();
    ctx.arc(cx, cy, r, -Math.PI / 2, Math.PI / 2, true);
    ctx.strokeStyle = 'rgba(100,180,255,0.08)';
    ctx.lineWidth = 18;
    ctx.lineCap = 'round';
    ctx.stroke();

    if (ratio > 0.01) {
      var endAngle = -Math.PI / 2 - ratio * Math.PI;
      var grad = ctx.createLinearGradient(cx, cy - r, cx, cy + r);
      grad.addColorStop(0, '#FFD700');
      grad.addColorStop(0.4, '#64B4FF');
      grad.addColorStop(0.7, '#3282FF');
      grad.addColorStop(1, '#1565C0');
      ctx.beginPath();
      ctx.arc(cx, cy, r, -Math.PI / 2, endAngle, true);
      ctx.strokeStyle = grad;
      ctx.lineWidth = 18;
      ctx.lineCap = 'round';
      ctx.stroke();
    }

    var pAngle = -Math.PI / 2 - ratio * Math.PI;
    var pTip = { x: cx + r * Math.cos(pAngle), y: cy + r * Math.sin(pAngle) };
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.lineTo(pTip.x, pTip.y);
    ctx.strokeStyle = 'rgba(56,189,248,0.65)';
    ctx.lineWidth = 1.5;
    ctx.stroke();
    ctx.beginPath();
    ctx.arc(cx, cy, 3, 0, Math.PI * 2);
    ctx.fillStyle = 'rgba(125,211,252,0.6)';
    ctx.fill();
    ctx.beginPath();
    ctx.arc(pTip.x, pTip.y, 10, 0, Math.PI * 2);
    ctx.fillStyle = 'rgba(56,189,248,0.12)';
    ctx.fill();
    ctx.beginPath();
    ctx.arc(pTip.x, pTip.y, 5.5, 0, Math.PI * 2);
    ctx.fillStyle = 'rgba(56,189,248,0.28)';
    ctx.fill();
    ctx.beginPath();
    ctx.arc(pTip.x, pTip.y, 3, 0, Math.PI * 2);
    ctx.fillStyle = 'rgba(125,211,252,0.85)';
    ctx.fill();

    var textX = cx - r * 0.55;
    ctx.fillStyle = 'rgba(248,250,252,0.9)';
    ctx.font = 'bold 12px Courier New';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(val, textX, cy - 6);
    ctx.font = '7px Microsoft YaHei';
    ctx.fillStyle = 'rgba(148,163,184,0.6)';
    ctx.fillText('mm', textX, cy + 5);
  }

  function updateBars() {
    var ids = ['Dry', 'Light', 'Mid', 'Heavy'];
    var total = (typeof graphEdges !== 'undefined') ? graphEdges.length : 1;
    if (!floodVisible || !currentFloodDepths) {
      ids.forEach(function (k) {
        document.getElementById('fb' + k).style.height = '0%';
        document.getElementById('fv' + k).textContent = '-';
      });
      return;
    }
    var t = floodThresholds || [0.0002, 0.017, 0.047];
    var counts = [0, 0, 0, 0];
    graphEdges.forEach(function (e) {
      var d = currentFloodDepths[e.id] || 0;
      if (d < t[0]) counts[0]++;
      else if (d < t[1]) counts[1]++;
      else if (d < t[2]) counts[2]++;
      else counts[3]++;
    });
    ids.forEach(function (k, i) {
      var pct = total > 0 ? (counts[i] / total * 100) : 0;
      document.getElementById('fb' + k).style.height = pct.toFixed(1) + '%';
      document.getElementById('fv' + k).textContent = counts[i];
    });
  }

  function redraw() {
    drawGauge();
    updateBars();
  }

  document.getElementById('rainfallSlider').addEventListener('input', function () {
    document.getElementById('rainfallDisplay').textContent = this.value;
    drawGauge();
  });

  window._redrawFloodCharts = redraw;
  setTimeout(function () { drawGauge(); }, 300);
  window.addEventListener('resize', function () { drawGauge(); });
})();

// ========== 风场：纵向渐变 + D3 环形统计图 ==========
(function () {
  var gradEl = document.getElementById('windGradCanvas');
  var donutDiv = document.getElementById('windDonutDiv');
  if (!gradEl || !donutDiv) return;

  function resize() {
    var dpr = window.devicePixelRatio || 1;
    var gw = 18;
    var gh = gradEl.parentElement ? gradEl.parentElement.clientHeight : 100;
    if (gh > 10) { gradEl.width = gw * dpr; gradEl.height = gh * dpr; }
    draw();
  }

  function draw() {
    drawGradient();
    drawDonut();
  }

  function drawGradient() {
    var dpr = window.devicePixelRatio || 1;
    var ctx = gradEl.getContext('2d');
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    var w = 18, h = gradEl.height / dpr;
    ctx.clearRect(0, 0, w, h);
    var grad = ctx.createLinearGradient(0, h, 0, 0);
    grad.addColorStop(0, '#4488FF');
    grad.addColorStop(0.35, '#44DDAA');
    grad.addColorStop(0.65, '#FFD700');
    grad.addColorStop(1, '#FF4444');
    ctx.beginPath();
    ctx.roundRect(2, 2, 14, h - 4, 4);
    ctx.fillStyle = grad;
    ctx.fill();
    ctx.strokeStyle = 'rgba(125,211,252,0.15)';
    ctx.lineWidth = 1;
    ctx.stroke();
  }

  function getWindCounts() {
    if (!currentWindSpeeds || !windVisible) return null;
    var wd = cachedWindGrid;
    var baseSpeed = wd ? wd.speed : 1;
    var calm = 0, mod = 0, gust = 0;
    graphEdges.forEach(function (e) {
      var ratio = currentWindSpeeds[e.id] / baseSpeed;
      if (ratio < 0.5) calm++;
      else if (ratio > 1.3) gust++;
      else mod++;
    });
    return [calm, mod, gust];
  }

  function drawDonut() {
    var divW = donutDiv.clientWidth;
    var divH = donutDiv.clientHeight;
    if (divW < 10 || divH < 10) return;

    d3.select(donutDiv).selectAll('svg').remove();
    var svg = d3.select(donutDiv).append('svg')
      .attr('viewBox', '0 0 ' + divW + ' ' + divH)
      .attr('preserveAspectRatio', 'xMidYMid meet');

    var cx = divW / 2, cy = divH / 2;
    var outerR = Math.max(8, Math.min(cx, cy) - 14);
    var innerR = outerR * 0.55;
    var counts = getWindCounts();

    if (!counts) {
      svg.append('path')
        .attr('d', d3.arc().outerRadius(outerR).innerRadius(innerR)({ startAngle: 0, endAngle: Math.PI * 2 }))
        .attr('transform', 'translate(' + cx + ',' + cy + ')')
        .attr('fill', 'rgba(100,180,255,0.06)')
        .attr('stroke', 'rgba(100,180,255,0.12)')
        .attr('stroke-width', 1);
      svg.append('text')
        .attr('x', cx).attr('y', cy)
        .attr('text-anchor', 'middle').attr('dominant-baseline', 'central')
        .attr('fill', 'rgba(148,163,184,0.3)')
        .attr('font-size', '8px')
        .attr('font-family', 'Microsoft YaHei')
        .text('待分析');
      return;
    }

    var total = counts[0] + counts[1] + counts[2];
    if (total === 0) return;
    var WIND_COLORS = ['#4488FF', '#44DDAA', '#FF4444'];
    var LABELS = ['静风', '适中', '强风'];
    var data = counts.map(function (v, i) { return { val: v, color: WIND_COLORS[i], label: LABELS[i] }; });

    var pie = d3.pie().value(function (d) { return d.val; }).sort(null);
    var arc = d3.arc().outerRadius(outerR).innerRadius(innerR);
    var labelArc = d3.arc().outerRadius(outerR + 14).innerRadius(outerR + 14);

    var g = svg.append('g').attr('transform', 'translate(' + cx + ',' + cy + ')');

    g.selectAll('path')
      .data(pie(data))
      .enter().append('path')
      .attr('d', arc)
      .attr('fill', function (d) { return d.data.color + 'BB'; })
      .attr('stroke', 'rgba(0,0,0,0.15)')
      .attr('stroke-width', 0.5)
      .style('filter', function (d) { return 'drop-shadow(0 0 4px ' + d.data.color + '40)'; });

    g.selectAll('.label-name')
      .data(pie(data))
      .enter().append('text')
      .attr('class', 'label-name')
      .attr('transform', function (d) { return 'translate(' + labelArc.centroid(d) + ')'; })
      .attr('text-anchor', 'middle')
      .attr('fill', function (d) { return d.data.color; })
      .attr('font-size', '7px')
      .attr('font-family', 'Microsoft YaHei')
      .text(function (d) { return d.data.label; });

    g.selectAll('.label-pct')
      .data(pie(data))
      .enter().append('text')
      .attr('class', 'label-pct')
      .attr('transform', function (d) { return 'translate(' + labelArc.centroid(d) + ')'; })
      .attr('text-anchor', 'middle')
      .attr('dy', 9)
      .attr('fill', 'rgba(248,250,252,0.7)')
      .attr('font-size', '7px')
      .attr('font-family', 'Courier New')
      .text(function (d) { return Math.round(d.data.val / total * 100) + '%'; });

    g.append('text')
      .attr('text-anchor', 'middle')
      .attr('dy', '0.1em')
      .attr('fill', 'rgba(248,250,252,0.85)')
      .attr('font-size', 'bold 11px')
      .attr('font-family', 'Courier New')
      .text(total);
    g.append('text')
      .attr('text-anchor', 'middle')
      .attr('dy', '2.8em')
      .attr('fill', 'rgba(148,163,184,0.5)')
      .attr('font-size', '6px')
      .attr('font-family', 'Microsoft YaHei')
      .text('路段');
  }

  var loadingTimer = null;

  function showLoading() {
    var divW = donutDiv.clientWidth;
    var divH = donutDiv.clientHeight;
    if (divW < 10 || divH < 10) return;
    d3.select(donutDiv).selectAll('svg').remove();
    var svg = d3.select(donutDiv).append('svg')
      .attr('viewBox', '0 0 ' + divW + ' ' + divH)
      .attr('preserveAspectRatio', 'xMidYMid meet');
    var cx = divW / 2, cy = divH / 2;
    var r = Math.max(8, Math.min(cx, cy) - 14);
    var ir = r * 0.55;

    svg.append('path')
      .attr('d', d3.arc().outerRadius(r).innerRadius(ir)({ startAngle: 0, endAngle: Math.PI * 2 }))
      .attr('transform', 'translate(' + cx + ',' + cy + ')')
      .attr('fill', 'rgba(100,180,255,0.04)')
      .attr('stroke', 'rgba(100,180,255,0.08)')
      .attr('stroke-width', 1);

    var arcGen = d3.arc().outerRadius(r).innerRadius(ir);
    var spinArc = svg.append('path')
      .attr('transform', 'translate(' + cx + ',' + cy + ')')
      .attr('fill', 'rgba(56,189,248,0.25)')
      .attr('stroke', 'rgba(56,189,248,0.4)')
      .attr('stroke-width', 0.8);

    var angle = 0;
    loadingTimer = setInterval(function () {
      angle += 0.08;
      spinArc.attr('d', arcGen({ startAngle: angle, endAngle: angle + 1.2 }));
    }, 30);

    svg.append('text')
      .attr('x', cx).attr('y', cy)
      .attr('text-anchor', 'middle').attr('dominant-baseline', 'central')
      .attr('fill', 'rgba(125,211,252,0.6)')
      .attr('font-size', '8px')
      .attr('font-family', 'Microsoft YaHei')
      .text('分析中...');
  }

  function hideLoading() {
    if (loadingTimer) { clearInterval(loadingTimer); loadingTimer = null; }
  }

  setTimeout(function () { resize(); }, 400);
  window.addEventListener('resize', function () { resize(); });
  window._redrawWindCharts = function () { hideLoading(); draw(); };
  window._showWindLoading = showLoading;
})();

// ========== 二维路网小地图 ==========
(function () {
  var canvas = document.getElementById('minimapCanvas');
  if (!canvas) return;
  var ctx = canvas.getContext('2d');
  var SIZE = 256;
  var dpr = window.devicePixelRatio || 1;
  canvas.width = SIZE * dpr;
  canvas.height = SIZE * dpr;
  ctx.scale(dpr, dpr);

  var minLon = Infinity, maxLon = -Infinity, minLat = Infinity, maxLat = -Infinity;
  graphNodes.forEach(function (n) {
    if (n.lon < minLon) minLon = n.lon; if (n.lon > maxLon) maxLon = n.lon;
    if (n.lat < minLat) minLat = n.lat; if (n.lat > maxLat) maxLat = n.lat;
  });
  var pad = 0.0004;
  minLon -= pad; maxLon += pad; minLat -= pad; maxLat += pad;
  var lonR = maxLon - minLon, latR = maxLat - minLat;
  if (lonR > latR) { var m = (minLat + maxLat) / 2; minLat = m - lonR / 2; maxLat = m + lonR / 2; }
  else { var m = (minLon + maxLon) / 2; minLon = m - latR / 2; maxLon = m + latR / 2; }

  function toXY(lon, lat) {
    return {
      x: (lon - minLon) / (maxLon - minLon) * SIZE,
      y: (1 - (lat - minLat) / (maxLat - minLat)) * SIZE
    };
  }

  function shadowCSS(ratio) {
    var r, g, b;
    if (ratio < 0.5) { var t = ratio / 0.5; r = 255; g = Math.round(68 + t * 147); b = Math.round(68 - t * 68); }
    else { var t = (ratio - 0.5) / 0.5; r = Math.round(255 - t * 221); g = Math.round(215 - t * 45); b = Math.round(0 + t * 34); }
    return 'rgba(' + r + ',' + g + ',' + b + ',0.9)';
  }
  function floodCSS(depth) {
    var t = floodThresholds || [0.0002, 0.017, 0.047];
    if (depth < t[0]) return 'rgba(179,166,77,0.75)';
    if (depth < t[1]) return 'rgba(100,181,255,0.85)';
    if (depth < t[2]) return 'rgba(51,130,255,0.9)';
    return 'rgba(20,61,202,0.95)';
  }

  function edgeColor(edge) {
    if (currentFloodDepths && floodVisible) return floodCSS(currentFloodDepths[edge.id] || 0);
    if (currentShadowRatios) return shadowCSS(currentShadowRatios[edge.id] || 0);
    return 'rgba(255,255,255,0.5)';
  }

  function draw() {
    ctx.clearRect(0, 0, SIZE, SIZE);
    ctx.fillStyle = 'rgba(6,12,28,0.35)';
    ctx.fillRect(0, 0, SIZE, SIZE);

    // Build a set of edge IDs that belong to selected nav path for highlighting
    var selectedPathEdgeIds = {};
    var selectedPathColor = 'rgba(125,211,252,0.8)';
    if (typeof navCandidatePaths !== 'undefined' && navCandidatePaths.length > 0 &&
        typeof navSelectedIdx !== 'undefined' && navCandidatePaths[navSelectedIdx]) {
      var selPath = navCandidatePaths[navSelectedIdx];
      selPath.edges.forEach(function (eid) { selectedPathEdgeIds[eid] = true; });
      if (selPath.modeColor) {
        // Convert mode color to a light blue-ish visible color on minimap
        selectedPathColor = 'rgba(125,211,252,0.9)';
      }
    }

    // Dim non-selected candidate path edges
    var candidateEdgeIds = {};
    if (typeof navCandidatePaths !== 'undefined') {
      navCandidatePaths.forEach(function (c, idx) {
        if (idx !== navSelectedIdx) {
          c.edges.forEach(function (eid) { candidateEdgeIds[eid] = true; });
        }
      });
    }

    graphEdges.forEach(function (edge) {
      ctx.beginPath();
      var isSelected = !!selectedPathEdgeIds[edge.id];
      var isCandidate = !!candidateEdgeIds[edge.id];
      if (isSelected) {
        ctx.strokeStyle = selectedPathColor;
        ctx.lineWidth = 4;
      } else if (isCandidate) {
        ctx.strokeStyle = 'rgba(125,211,252,0.3)';
        ctx.lineWidth = 3;
      } else {
        ctx.strokeStyle = edgeColor(edge);
        ctx.lineWidth = 2.2;
      }
      var cs = edge.coordinates;
      for (var i = 0; i < cs.length; i++) {
        var p = toXY(cs[i][0], cs[i][1]);
        i === 0 ? ctx.moveTo(p.x, p.y) : ctx.lineTo(p.x, p.y);
      }
      ctx.stroke();
    });

    var nc = (currentShadowRatios || (currentFloodDepths && floodVisible)) ? 'rgba(255,255,255,0.2)' : 'rgba(255,255,255,0.4)';
    graphNodes.forEach(function (n) {
      var p = toXY(n.lon, n.lat);
      ctx.beginPath(); ctx.arc(p.x, p.y, 2.5, 0, Math.PI * 2);
      ctx.fillStyle = nc; ctx.fill();
    });

    // Draw nav start/end markers on minimap
    if (typeof navState !== 'undefined') {
      if (navState.start) {
        var sn = nodeMap[navState.start];
        if (sn) {
          var sp = toXY(sn.lon, sn.lat);
          ctx.beginPath(); ctx.arc(sp.x, sp.y, 6, 0, Math.PI * 2);
          ctx.fillStyle = 'rgba(255,255,255,0.2)'; ctx.fill();
          ctx.beginPath(); ctx.arc(sp.x, sp.y, 3.5, 0, Math.PI * 2);
          ctx.fillStyle = 'rgba(255,255,255,0.9)'; ctx.fill();
          ctx.strokeStyle = 'rgba(56,189,248,0.6)'; ctx.lineWidth = 1.5; ctx.stroke();
        }
      }
      if (navState.end) {
        var en = nodeMap[navState.end];
        if (en) {
          var ep = toXY(en.lon, en.lat);
          ctx.beginPath(); ctx.arc(ep.x, ep.y, 6, 0, Math.PI * 2);
          ctx.fillStyle = 'rgba(255,255,255,0.2)'; ctx.fill();
          ctx.beginPath(); ctx.arc(ep.x, ep.y, 3.5, 0, Math.PI * 2);
          ctx.fillStyle = 'rgba(255,255,255,0.9)'; ctx.fill();
          ctx.strokeStyle = 'rgba(167,139,250,0.6)'; ctx.lineWidth = 1.5; ctx.stroke();
        }
      }
    }

    try {
      var cx = viewer.canvas.clientWidth / 2, cy = viewer.canvas.clientHeight / 2;
      var picked = viewer.camera.pickEllipsoid(new Cesium.Cartesian2(cx, cy), viewer.scene.globe.ellipsoid);
      if (picked) {
        var carto = Cesium.Cartographic.fromCartesian(picked);
        var cp = toXY(Cesium.Math.toDegrees(carto.longitude), Cesium.Math.toDegrees(carto.latitude));
        ctx.beginPath(); ctx.arc(cp.x, cp.y, 8, 0, Math.PI * 2);
        ctx.fillStyle = 'rgba(125,211,252,0.15)'; ctx.fill();
        ctx.beginPath(); ctx.arc(cp.x, cp.y, 4, 0, Math.PI * 2);
        ctx.fillStyle = 'rgba(125,211,252,0.85)'; ctx.fill();
        ctx.strokeStyle = 'rgba(255,255,255,0.6)'; ctx.lineWidth = 1; ctx.stroke();
      }
    } catch (e) { /* ignore */ }
  }

  setInterval(draw, 600);
  setTimeout(draw, 800);
})();

// ========== 太阳弧仪表盘 ==========
(function () {
  var canvas = document.getElementById('sunDialCanvas');
  if (!canvas) return;
  var ctx = canvas.getContext('2d');

  function resize() {
    var wrap = canvas.parentElement;
    var dpr = window.devicePixelRatio || 1;
    canvas.width = wrap.clientWidth * dpr;
    canvas.height = wrap.clientHeight * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    drawSunDial();
  }

  var SOLAR_NOON = 12 + 20 / 60;

  function sunElevation(hours) {
    var utcH = hours - 8;
    var solarHours = utcH + 114.613 / 15;
    var decl = Cesium.Math.toRadians(23.45 * Math.sin(Cesium.Math.toRadians(360 * (172 - 81) / 365)));
    var ha = Cesium.Math.toRadians(15 * (solarHours - 12));
    var lat = Cesium.Math.toRadians(30.459);
    var sinE = Math.sin(lat) * Math.sin(decl) + Math.cos(lat) * Math.cos(decl) * Math.cos(ha);
    return Math.asin(Math.max(-1, Math.min(1, sinE))) * 180 / Math.PI;
  }

  function timeToAngle(t) {
    if (t <= SOLAR_NOON) return Math.PI - (t - 6) / (SOLAR_NOON - 6) * Math.PI / 2;
    return Math.PI / 2 - (t - SOLAR_NOON) / (18 - SOLAR_NOON) * Math.PI / 2;
  }

  function arcPt(angle, radius, cx, cy) {
    return { x: cx + radius * Math.cos(angle), y: cy - radius * Math.sin(angle) };
  }

  function drawSunDial() {
    var w = canvas.parentElement.clientWidth;
    var h = canvas.parentElement.clientHeight;
    ctx.clearRect(0, 0, w, h);
    var cx = w / 2;
    var cy = h - 6;
    var r = Math.min(cx - 10, h - 14);
    if (r < 20) return;

    var curHours = parseFloat(document.getElementById('timeSlider').value);
    var curElev = sunElevation(curHours);

    ctx.beginPath();
    ctx.arc(cx, cy, r, Math.PI, 0, false);
    ctx.strokeStyle = 'rgba(125,211,252,0.15)';
    ctx.lineWidth = 1.5;
    ctx.stroke();

    ctx.beginPath();
    ctx.arc(cx, cy, r * 0.55, Math.PI, 0, false);
    ctx.strokeStyle = 'rgba(125,211,252,0.06)';
    ctx.lineWidth = 1;
    ctx.setLineDash([3, 4]);
    ctx.stroke();
    ctx.setLineDash([]);

    for (var t = 6; t <= 18; t++) {
      var a = timeToAngle(t);
      var isMajor = (t % 3 === 0);
      var inner = r - (isMajor ? 7 : 4);
      var outer = r + 3;
      var p1 = arcPt(a, inner, cx, cy);
      var p2 = arcPt(a, outer, cx, cy);
      ctx.beginPath();
      ctx.moveTo(p1.x, p1.y);
      ctx.lineTo(p2.x, p2.y);
      ctx.strokeStyle = isMajor ? 'rgba(125,211,252,0.3)' : 'rgba(125,211,252,0.15)';
      ctx.lineWidth = isMajor ? 1.2 : 0.8;
      ctx.stroke();
      if (isMajor) {
        var lp = arcPt(a, r + 13, cx, cy);
        ctx.fillStyle = 'rgba(148,163,184,0.55)';
        ctx.font = '7px Microsoft YaHei';
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        var lbl = (t === 6) ? '6:00' : (t === 18) ? '18:00' : t + 'h';
        ctx.fillText(lbl, lp.x, lp.y);
      }
    }

    var maxElev = sunElevation(SOLAR_NOON);
    ctx.beginPath();
    var started = false;
    for (var t = 6; t <= 18; t += 0.2) {
      var elev = sunElevation(t);
      if (elev < 0) { started = false; continue; }
      var a = timeToAngle(t);
      var dist = (elev / Math.max(maxElev, 1)) * (r - 10);
      var pt = arcPt(a, dist, cx, cy);
      if (!started) { ctx.moveTo(pt.x, pt.y); started = true; }
      else ctx.lineTo(pt.x, pt.y);
    }
    var grad = ctx.createLinearGradient(cx - r, cy, cx + r, cy);
    grad.addColorStop(0, 'rgba(251,191,36,0.08)');
    grad.addColorStop(0.5, 'rgba(251,191,36,0.45)');
    grad.addColorStop(1, 'rgba(251,191,36,0.08)');
    ctx.strokeStyle = grad;
    ctx.lineWidth = 1.5;
    ctx.stroke();
    ctx.lineTo(cx + r, cy);
    ctx.lineTo(cx - r, cy);
    ctx.closePath();
    var fillGrad = ctx.createLinearGradient(cx, cy - r, cx, cy);
    fillGrad.addColorStop(0, 'rgba(251,191,36,0.06)');
    fillGrad.addColorStop(1, 'rgba(251,191,36,0.0)');
    ctx.fillStyle = fillGrad;
    ctx.fill();

    for (var t = 7; t <= 17; t++) {
      var elev = sunElevation(t);
      if (elev < 1) continue;
      var a = timeToAngle(t);
      var dist = (elev / Math.max(maxElev, 1)) * (r - 10);
      var pt = arcPt(a, dist, cx, cy);
      if (Math.abs(t - Math.round(curHours)) < 0.3) continue;
      ctx.beginPath();
      ctx.arc(pt.x, pt.y, 1.8, 0, Math.PI * 2);
      ctx.fillStyle = 'rgba(251,191,36,0.35)';
      ctx.fill();
    }

    if (curElev > 0) {
      var na = timeToAngle(curHours);
      var nLen = r - 6;
      ctx.beginPath();
      ctx.moveTo(cx, cy);
      var nTip = arcPt(na, nLen, cx, cy);
      ctx.lineTo(nTip.x, nTip.y);
      ctx.strokeStyle = 'rgba(56,189,248,0.65)';
      ctx.lineWidth = 1.5;
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(nTip.x, nTip.y, 2.5, 0, Math.PI * 2);
      ctx.fillStyle = 'rgba(56,189,248,0.7)';
      ctx.fill();

      var sunDist = (curElev / Math.max(maxElev, 1)) * (r - 10);
      var sunPt = arcPt(na, sunDist, cx, cy);
      ctx.beginPath();
      ctx.arc(sunPt.x, sunPt.y, 12, 0, Math.PI * 2);
      ctx.fillStyle = 'rgba(251,191,36,0.10)';
      ctx.fill();
      ctx.beginPath();
      ctx.arc(sunPt.x, sunPt.y, 7, 0, Math.PI * 2);
      ctx.fillStyle = 'rgba(251,191,36,0.22)';
      ctx.fill();
      ctx.beginPath();
      ctx.arc(sunPt.x, sunPt.y, 4, 0, Math.PI * 2);
      ctx.fillStyle = '#fbbf24';
      ctx.fill();

      ctx.fillStyle = 'rgba(56,189,248,0.85)';
      ctx.font = 'bold 10px Courier New';
      ctx.textAlign = 'center';
      ctx.fillText(curElev.toFixed(1) + '°', cx, cy - 5);
    } else {
      ctx.fillStyle = 'rgba(148,163,184,0.35)';
      ctx.font = '9px Microsoft YaHei';
      ctx.textAlign = 'center';
      ctx.fillText('太阳在地平线下', cx, cy / 2 + 6);
    }

    ctx.beginPath();
    ctx.moveTo(cx - r - 6, cy);
    ctx.lineTo(cx + r + 6, cy);
    ctx.strokeStyle = 'rgba(125,211,252,0.12)';
    ctx.lineWidth = 1;
    ctx.stroke();

    ctx.fillStyle = 'rgba(148,163,184,0.3)';
    ctx.font = '6px Microsoft YaHei';
    ctx.textAlign = 'left';
    ctx.fillText('6:00', cx - r - 4, cy + 9);
    ctx.textAlign = 'right';
    ctx.fillText('18:00', cx + r + 4, cy + 9);
    ctx.textAlign = 'center';
    ctx.fillText('12:20', cx, cy + 9);

    ctx.beginPath();
    ctx.arc(cx, cy, 2, 0, Math.PI * 2);
    ctx.fillStyle = 'rgba(56,189,248,0.35)';
    ctx.fill();
  }

  document.getElementById('timeSlider').addEventListener('input', function () {
    drawSunDial();
  });

  setTimeout(function () { resize(); }, 300);
  window.addEventListener('resize', function () { resize(); });
})();
