/**
 * wind.js - 风场模拟模块
 * 包含：基准风参数获取、建筑几何绕流计算、风场网格生成、
 *       道路风速采样、流动箭头可视化系统
 * 依赖：config.js, coordinate.js, cesium-init.js, shadow.js
 */

var windFieldEntities = [];
var windVisible = false;
var currentWindSpeeds = null;
var cachedWindGrid = null;
var _forecastWindOverride = null;

function forecastOverrideWind(dirText, speed) {
  _forecastWindOverride = { dir: dirText, speed: speed };
  if (windVisible) {
    clearWindField();
    windVisible = false;
    document.getElementById('btnWind').textContent = '模拟风场';
    document.getElementById('btnWind').click();
  }
}

function getBaseWind() {
  if (_forecastWindOverride) {
    var dirClean = _forecastWindOverride.dir.replace('风', '');
    var fromDeg = DIR_DEG[dirClean];
    if (fromDeg === undefined) fromDeg = 180;
    var flowDeg = (fromDeg + 180) % 360;
    var rad = Cesium.Math.toRadians(flowDeg);
    return { speed: _forecastWindOverride.speed, dx: Math.sin(rad), dy: Math.cos(rad), flowDeg: flowDeg };
  }

  var pText = document.getElementById('wPower').textContent;
  var level = parseInt(pText) || 3;
  var speed = BEAUFORT_MPS[Math.min(level, 8)];
  var dirText = (document.getElementById('wWind').textContent || '南风').replace('风', '');
  var fromDeg = DIR_DEG[dirText];
  if (fromDeg === undefined) fromDeg = 180;
  var flowDeg = (fromDeg + 180) % 360;
  var rad = Cesium.Math.toRadians(flowDeg);
  return { speed: speed, dx: Math.sin(rad), dy: Math.cos(rad), flowDeg: flowDeg };
}

function windToColor(speed, maxSpd) {
  var t = Math.min(speed / maxSpd, 1);
  var r, g, b;
  if (t < 0.25) {
    var s = t / 0.25;
    r = 0.17 + s * 0.1; g = 0.4 + s * 0.46; b = 1.0 - s * 0.2;
  } else if (t < 0.5) {
    var s = (t - 0.25) / 0.25;
    r = s * 0.2; g = 0.86 + s * 0.04; b = 0.8 * (1 - s);
  } else if (t < 0.75) {
    var s = (t - 0.5) / 0.25;
    r = 0.2 + s * 0.8; g = 0.9 - s * 0.06; b = 0;
  } else {
    var s = (t - 0.75) / 0.25;
    r = 1.0; g = 0.84 * (1 - s); b = 0;
  }
  return new Cesium.Color(r, g, b, 0.45);
}

function getNearbyBuildings(x, y, radius) {
  if (!buildingFootprints) return [];
  var near = [];
  for (var b = 0; b < buildingFootprints.length; b++) {
    var bld = buildingFootprints[b];
    for (var p = 0; p < bld.parts.length; p++) {
      var bb = polyBounds(bld.parts[p]);
      if (x + radius >= bb.x0 && x - radius <= bb.x1 && y + radius >= bb.y0 && y - radius <= bb.y1) {
        near.push(bld);
        break;
      }
    }
  }
  return near;
}

function nearestBldDistPoly(x, y, nearBlds) {
  var min = Infinity;
  for (var b = 0; b < nearBlds.length; b++) {
    for (var p = 0; p < nearBlds[b].parts.length; p++) {
      var d = distToPoly(x, y, nearBlds[b].parts[p]);
      if (Math.abs(d) < Math.abs(min)) min = d;
    }
  }
  return min;
}

function distInDirPoly(ox, oy, dx, dy, nearBlds, maxD) {
  for (var d = 2; d <= maxD; d += 2) {
    var px = ox + dx * d, py = oy + dy * d;
    for (var b = 0; b < nearBlds.length; b++) {
      for (var p = 0; p < nearBlds[b].parts.length; p++) {
        if (ptInPoly(px, py, nearBlds[b].parts[p])) return d;
      }
    }
  }
  return maxD;
}

function ptInAnyBldPoly(x, y, nearBlds) {
  for (var b = 0; b < nearBlds.length; b++) {
    for (var p = 0; p < nearBlds[b].parts.length; p++) {
      if (ptInPoly(x, y, nearBlds[b].parts[p])) return { bld: nearBlds[b], partIdx: p };
    }
  }
  return null;
}

function computeWindField() {
  var t0 = performance.now();
  var w = getBaseWind();

  var e0 = Infinity, e1 = -Infinity, n0 = Infinity, n1 = -Infinity;
  graphNodes.forEach(function (nd) {
    var lp = lonlatToLocal(nd.lon, nd.lat);
    if (lp.x < e0) e0 = lp.x; if (lp.x > e1) e1 = lp.x;
    if (lp.y < n0) n0 = lp.y; if (lp.y > n1) n1 = lp.y;
  });
  e0 -= 30; n0 -= 30; e1 += 30; n1 += 30;

  var gs = WIND_GRID_SIZE;
  var cols = Math.ceil((e1 - e0) / gs) + 1;
  var rows = Math.ceil((n1 - n0) / gs) + 1;
  var grid = [];
  var dirGrid = [];

  for (var r = 0; r < rows; r++) {
    grid[r] = [];
    dirGrid[r] = [];
    for (var c = 0; c < cols; c++) {
      var x = e0 + c * gs, y = n0 + r * gs;
      var near = getNearbyBuildings(x, y, 80);
      var minDist = nearestBldDistPoly(x, y, near);
      var sf = 1.0;

      if (minDist < 0) {
        sf = Math.max(0.02, 0.3 * (1 + minDist / 20));
      } else if (minDist < 20) {
        sf = 0.3 + 0.7 * (minDist / 20);
      }

      var upD = distInDirPoly(x, y, -w.dx, -w.dy, near, 80);
      if (upD < 80) {
        sf *= 0.15 + 0.85 * (1 - Math.exp(-upD / 25));
      }

      var cx = w.dy, cy = -w.dx;
      var gapL = distInDirPoly(x, y, -cx, -cy, near, 40);
      var gapR = distInDirPoly(x, y, cx, cy, near, 40);
      var gap = gapL + gapR;
      if (gap < 80) {
        sf *= Math.min(Math.sqrt(80 / Math.max(gap, 4)), 2.5);
      }

      var dnD = distInDirPoly(x, y, w.dx, w.dy, near, 12);
      if (dnD < 12) {
        sf *= 0.4 + 0.6 * (dnD / 12);
      }

      if (treePolygons) {
        for (var ti = 0; ti < treePolygons.length; ti++) {
          var tbb = polyBounds(treePolygons[ti]);
          if (x + 15 < tbb.x0 || x - 15 > tbb.x1 || y + 15 < tbb.y0 || y - 15 > tbb.y1) continue;
          var td = distToPoly(x, y, treePolygons[ti]);
          if (td < 0) { sf *= 0.3; break; }
          else if (td < 15) { sf *= 0.5 + 0.5 * (td / 15); break; }
        }
      }

      grid[r][c] = w.speed * Math.max(sf, 0);

      var localDx = w.dx, localDy = w.dy;
      var hitResult = ptInAnyBldPoly(x, y, near);
      if (hitResult) {
        var poly = hitResult.bld.parts[hitResult.partIdx];
        var ne = nearestEdgeNormal(x, y, poly);
        localDx = ne.nx;
        localDy = ne.ny;
      } else {
        for (var bi = 0; bi < near.length; bi++) {
          var bld = near[bi];
          var bcx = 0, bcy = 0, ptCount = 0;
          for (var pi = 0; pi < bld.parts.length; pi++) {
            for (var vi = 0; vi < bld.parts[pi].length; vi++) {
              bcx += bld.parts[pi][vi].x; bcy += bld.parts[pi][vi].y; ptCount++;
            }
          }
          if (ptCount > 0) { bcx /= ptCount; bcy /= ptCount; }

          var minBDist = Infinity;
          for (var pi = 0; pi < bld.parts.length; pi++) {
            var d = Math.abs(distToPoly(x, y, bld.parts[pi]));
            if (d < minBDist) minBDist = d;
          }

          if (minBDist > 0.1 && minBDist < 35) {
            var str = Math.pow((35 - minBDist) / 35, 1.5);
            var sideX = x - bcx, sideY = y - bcy;
            var cross = w.dx * sideY - w.dy * sideX;
            var perpX, perpY;
            if (cross >= 0) { perpX = -w.dy; perpY = w.dx; }
            else { perpX = w.dy; perpY = -w.dx; }
            var sideLen = Math.sqrt(sideX * sideX + sideY * sideY);
            if (sideLen > 0.01) {
              localDx += perpX * str * 2.5 + (sideX / sideLen) * str * 0.6;
              localDy += perpY * str * 2.5 + (sideY / sideLen) * str * 0.6;
            }
          }
        }
      }

      if (lakePolygons) {
        var fSel = document.getElementById('forecastSelect');
        var fVal = fSel ? fSel.value : 'live';
        var isDaytime = true;
        if (fVal !== 'live') { isDaytime = fVal.indexOf('|day') >= 0; }
        else { var nowH = new Date().getHours(); isDaytime = nowH >= 6 && nowH < 18; }

        for (var li = 0; li < lakePolygons.length; li++) {
          var lake = lakePolygons[li];
          var bb = polyBounds(lake.pts);
          var scanR = lake.radius * 3.5;
          if (x + scanR < bb.x0 || x - scanR > bb.x1 || y + scanR < bb.y0 || y - scanR > bb.y1) continue;

          var nearestShoreX = 0, nearestShoreY = 0, shoreDist = Infinity;
          var nPts = lake.pts.length;
          for (var si = 0; si < nPts; si++) {
            var sj = (si + 1) % nPts;
            var ax = lake.pts[si].x, ay = lake.pts[si].y;
            var bx = lake.pts[sj].x, by = lake.pts[sj].y;
            var edx = bx - ax, edy = by - ay;
            var eLenSq = edx * edx + edy * edy;
            var et = eLenSq > 0.0001 ? Math.max(0, Math.min(1, ((x - ax) * edx + (y - ay) * edy) / eLenSq)) : 0;
            var px = ax + et * edx, py = ay + et * edy;
            var ddx = x - px, ddy = y - py;
            var dd = Math.sqrt(ddx * ddx + ddy * ddy);
            if (dd < shoreDist) { shoreDist = dd; nearestShoreX = px; nearestShoreY = py; }
          }
          if (shoreDist > scanR || shoreDist < 0.1) continue;

          var shoreNormX = (x - nearestShoreX) / shoreDist;
          var shoreNormY = (y - nearestShoreY) / shoreDist;
          var strength = Math.pow(1 - shoreDist / scanR, 2) * 0.4;
          var thermX = isDaytime ? shoreNormX : -shoreNormX;
          var thermY = isDaytime ? shoreNormY : -shoreNormY;
          localDx = localDx * (1 - strength) + thermX * strength;
          localDy = localDy * (1 - strength) + thermY * strength;
        }
      }

      var dLen = Math.sqrt(localDx * localDx + localDy * localDy);
      if (dLen > 0.01) { localDx /= dLen; localDy /= dLen; }
      dirGrid[r][c] = { dx: localDx, dy: localDy };
    }
  }

  var elapsed = ((performance.now() - t0) / 1000).toFixed(2);
  console.log('[风场] 计算完成: 耗时 ' + elapsed + 's');

  return { grid: grid, dirGrid: dirGrid, rows: rows, cols: cols, e0: e0, n0: n0, gs: gs, speed: w.speed, dx: w.dx, dy: w.dy };
}

function sampleRoadWind(wd) {
  var speeds = {};
  graphEdges.forEach(function (edge) {
    var samples = generateBufferSamples(edge);
    if (samples.length === 0) { speeds[edge.id] = wd.speed; return; }
    var total = 0;
    for (var i = 0; i < samples.length; i++) {
      var gc = (samples[i].x - wd.e0) / wd.gs;
      var gr = (samples[i].y - wd.n0) / wd.gs;
      var c0 = Math.floor(gc), r0 = Math.floor(gr);
      if (c0 < 0 || c0 >= wd.cols - 1 || r0 < 0 || r0 >= wd.rows - 1) { total += wd.speed; continue; }
      var fc = gc - c0, fr = gr - r0;
      total += wd.grid[r0][c0] * (1 - fc) * (1 - fr) +
               wd.grid[r0][c0 + 1] * fc * (1 - fr) +
               wd.grid[r0 + 1][c0] * (1 - fc) * fr +
               wd.grid[r0 + 1][c0 + 1] * fc * fr;
    }
    speeds[edge.id] = total / samples.length;
  });
  return speeds;
}

function getWindSpeedAt(x, y, wd) {
  var gc = (x - wd.e0) / wd.gs;
  var gr = (y - wd.n0) / wd.gs;
  var c0 = Math.floor(gc), r0 = Math.floor(gr);
  if (c0 < 0 || c0 >= wd.cols - 1 || r0 < 0 || r0 >= wd.rows - 1) return -1;
  var fc = gc - c0, fr = gr - r0;
  return wd.grid[r0][c0] * (1 - fc) * (1 - fr) +
         wd.grid[r0][c0 + 1] * fc * (1 - fr) +
         wd.grid[r0 + 1][c0] * (1 - fc) * fr +
         wd.grid[r0 + 1][c0 + 1] * fc * fr;
}

function getWindDirAt(x, y, wd) {
  if (!wd.dirGrid) return { dx: wd.dx, dy: wd.dy };
  var gc = (x - wd.e0) / wd.gs;
  var gr = (y - wd.n0) / wd.gs;
  var c0 = Math.floor(gc), r0 = Math.floor(gr);
  if (c0 < 0 || c0 >= wd.cols - 1 || r0 < 0 || r0 >= wd.rows - 1) return { dx: wd.dx, dy: wd.dy };
  var fc = gc - c0, fr = gr - r0;
  var g00 = wd.dirGrid[r0][c0], g10 = wd.dirGrid[r0][c0 + 1];
  var g01 = wd.dirGrid[r0 + 1][c0], g11 = wd.dirGrid[r0 + 1][c0 + 1];
  var dx = g00.dx * (1 - fc) * (1 - fr) + g10.dx * fc * (1 - fr) + g01.dx * (1 - fc) * fr + g11.dx * fc * fr;
  var dy = g00.dy * (1 - fc) * (1 - fr) + g10.dy * fc * (1 - fr) + g01.dy * (1 - fc) * fr + g11.dy * fc * fr;
  var len = Math.sqrt(dx * dx + dy * dy);
  if (len > 0.01) { dx /= len; dy /= len; }
  return { dx: dx, dy: dy };
}

// ===== 流动箭头可视化系统 =====
var arrowBillboards = null;
var arrowLineCollection = null;
var arrowStates = [];
var arrowAnimRunning = false;

function createArrowCanvas() {
  var size = 64;
  var canvas = document.createElement('canvas');
  canvas.width = size; canvas.height = size;
  var ctx = canvas.getContext('2d');
  var cx = size / 2, cy = size / 2;
  var headLen = size * 0.28, headHalfW = size * 0.18;
  var tailW = size * 0.06, tailLen = size * 0.22;
  ctx.fillStyle = '#ffffff';
  ctx.beginPath();
  ctx.moveTo(cx, cy - headLen - tailLen);
  ctx.lineTo(cx + headHalfW, cy - tailLen);
  ctx.lineTo(cx + tailW, cy - tailLen);
  ctx.lineTo(cx + tailW, cy + tailLen * 0.3);
  ctx.lineTo(cx - tailW, cy + tailLen * 0.3);
  ctx.lineTo(cx - tailW, cy - tailLen);
  ctx.lineTo(cx - headHalfW, cy - tailLen);
  ctx.closePath();
  ctx.fill();
  return canvas;
}

function startArrowAnimation(wd) {
  stopArrowAnimation();
  cachedWindGrid = wd;

  var maxE = wd.e0 + (wd.cols - 1) * wd.gs;
  var maxN = wd.n0 + (wd.rows - 1) * wd.gs;
  var rangeE = maxE - wd.e0, rangeN = maxN - wd.n0;
  var arrowCanvas = createArrowCanvas();

  arrowBillboards = new Cesium.BillboardCollection();
  arrowStates = [];
  for (var i = 0; i < ARROW_COUNT; i++) {
    var px = wd.e0 + Math.random() * rangeE;
    var py = wd.n0 + Math.random() * rangeN;
    var speed = getWindSpeedAt(px, py, wd);
    if (speed < 0) speed = 0;
    var dir = getWindDirAt(px, py, wd);
    var ratio = wd.speed > 0 ? speed / wd.speed : 0;
    var color = windToColor(speed > 0 ? speed : wd.speed * 0.1, wd.speed * 2);

    var ll = localToLonLat(px, py);
    var bb = arrowBillboards.add({
      position: Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat, 12),
      image: arrowCanvas,
      color: color.withAlpha(0.7),
      scale: 0.25 + 0.15 * Math.min(ratio, 2),
      rotation: -Math.atan2(dir.dx, dir.dy),
      alignedAxis: Cesium.Cartesian3.UNIT_Z,
      horizontalOrigin: Cesium.HorizontalOrigin.CENTER,
      verticalOrigin: Cesium.VerticalOrigin.CENTER
    });
    arrowStates.push({
      x: px, y: py,
      age: Math.floor(Math.random() * ARROW_MAX_AGE),
      maxAge: ARROW_MAX_AGE + Math.floor(Math.random() * 60),
      billboard: bb
    });
  }
  viewer.scene.primitives.add(arrowBillboards);

  arrowLineCollection = new Cesium.PolylineCollection();
  graphEdges.forEach(function (edge) {
    var ws = currentWindSpeeds[edge.id];
    if (!ws) return;
    var ratio = wd.speed > 0 ? ws / wd.speed : 0;
    var density = Math.max(2, Math.min(8, Math.round(ratio * 5)));
    var color = windToColor(ws, wd.speed * 2);
    var coords = edge.coordinates;
    for (var k = 0; k < density; k++) {
      var t1 = k / density;
      var t2 = (k + 0.5) / density;
      var p1 = interpolateAlongPolyline(coords, t1);
      var p2 = interpolateAlongPolyline(coords, t2);
      var line = arrowLineCollection.add({
        positions: [
          Cesium.Cartesian3.fromDegrees(p1[0], p1[1], 18),
          Cesium.Cartesian3.fromDegrees(p2[0], p2[1], 18)
        ],
        width: Math.max(1.5, 2 * ratio)
      });
      line.material = Cesium.Material.fromType('Color', { color: color.withAlpha(0.6) });
    }
  });
  viewer.scene.primitives.add(arrowLineCollection);

  arrowAnimRunning = true;
  console.log('[风场] 流动箭头启动: ' + ARROW_COUNT + ' 个箭头');
}

function stopArrowAnimation() {
  arrowAnimRunning = false;
  if (arrowBillboards) { viewer.scene.primitives.remove(arrowBillboards); arrowBillboards = null; }
  if (arrowLineCollection) { viewer.scene.primitives.remove(arrowLineCollection); arrowLineCollection = null; }
  arrowStates = [];
}

function animateArrows() {
  if (!arrowAnimRunning || !arrowStates.length || !arrowBillboards || !cachedWindGrid) return;
  var wd = cachedWindGrid;
  var maxE = wd.e0 + (wd.cols - 1) * wd.gs;
  var maxN = wd.n0 + (wd.rows - 1) * wd.gs;
  var rangeE = maxE - wd.e0, rangeN = maxN - wd.n0;

  for (var i = 0; i < arrowStates.length; i++) {
    var a = arrowStates[i];
    a.age++;
    if (a.age > a.maxAge || a.x < wd.e0 || a.x > maxE || a.y < wd.n0 || a.y > maxN) {
      a.x = wd.e0 + Math.random() * rangeE;
      a.y = wd.n0 + Math.random() * rangeN;
      a.age = 0;
      a.maxAge = ARROW_MAX_AGE + Math.floor(Math.random() * 60);
    }
    var speed = getWindSpeedAt(a.x, a.y, wd);
    if (speed < 0) { a.age = a.maxAge; continue; }
    var dir = getWindDirAt(a.x, a.y, wd);
    var move = speed * ARROW_SPEED_FACTOR;
    a.x += dir.dx * move;
    a.y += dir.dy * move;

    var nearBlds = getNearbyBuildings(a.x, a.y, 10);
    var hitBld = ptInAnyBldPoly(a.x, a.y, nearBlds);
    if (hitBld) {
      a.x = wd.e0 + Math.random() * rangeE;
      a.y = wd.n0 + Math.random() * rangeN;
      a.age = 0;
      continue;
    }

    var lifeRatio = Math.max(0, 1 - a.age / a.maxAge);
    var ratio = wd.speed > 0 ? speed / wd.speed : 0;
    var color = windToColor(speed, wd.speed * 2);
    var ll = localToLonLat(a.x, a.y);
    a.billboard.position = Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat, 12);
    a.billboard.color = color.withAlpha(0.7 * lifeRatio);
    a.billboard.scale = (0.25 + 0.15 * Math.min(ratio, 2)) * (0.5 + 0.5 * lifeRatio);
    a.billboard.rotation = -Math.atan2(dir.dx, dir.dy);
    a.billboard.show = lifeRatio > 0.05;
  }
}

function clearWindField() {
  stopArrowAnimation();
  windFieldEntities.forEach(function (e) { viewer.entities.remove(e); });
  windFieldEntities = [];
}

// 注册动画帧
if (typeof viewer !== 'undefined') {
  viewer.scene.preRender.addEventListener(animateArrows);
}
