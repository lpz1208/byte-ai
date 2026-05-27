/**
 * coordinate.js - 本地 ENU 坐标系与几何工具函数
 * 包含：经纬度 ↔ 本地 ENU 坐标转换、距离计算、折线插值、
 *       凸包算法、点在多边形内判断、阴影比→颜色映射
 */

// ========== 本地 ENU 坐标系（东-北-天） ==========
// LOCAL_ORIGIN is defined in config.js
var localOriginECEF = Cesium.Cartesian3.fromDegrees(LOCAL_ORIGIN.lon, LOCAL_ORIGIN.lat, 0);
var _latR = Cesium.Math.toRadians(LOCAL_ORIGIN.lat);
var _lonR = Cesium.Math.toRadians(LOCAL_ORIGIN.lon);
var _sLat = Math.sin(_latR), _cLat = Math.cos(_latR);
var _sLon = Math.sin(_lonR), _cLon = Math.cos(_lonR);

function ecefToLocal(pt) {
  var dx = pt.x - localOriginECEF.x, dy = pt.y - localOriginECEF.y, dz = pt.z - localOriginECEF.z;
  return {
    x: -_sLon * dx + _cLon * dy,
    y: -_sLat * _cLon * dx - _sLat * _sLon * dy + _cLat * dz,
    z: _cLat * _cLon * dx + _cLat * _sLon * dy + _sLat * dz
  };
}

function ecefVecToLocal(v) {
  return {
    x: -_sLon * v.x + _cLon * v.y,
    y: -_sLat * _cLon * v.x - _sLat * _sLon * v.y + _cLat * v.z,
    z: _cLat * _cLon * v.x + _cLat * _sLon * v.y + _sLat * v.z
  };
}

function lonlatToLocal(lon, lat) {
  return ecefToLocal(Cesium.Cartesian3.fromDegrees(lon, lat, 0));
}

function localToLonLat(lx, ly) {
  var lat = LOCAL_ORIGIN.lat + (ly / 6371000) * (180 / Math.PI);
  var lon = LOCAL_ORIGIN.lon + (lx / (6371000 * Math.cos(_latR))) * (180 / Math.PI);
  return { lon: lon, lat: lat };
}

// ========== 距离与插值 ==========

function haversineDistance(c1, c2) {
  var R = 6371000;
  var dLat = Cesium.Math.toRadians(c2[1] - c1[1]);
  var dLon = Cesium.Math.toRadians(c2[0] - c1[0]);
  var a = Math.sin(dLat / 2) * Math.sin(dLat / 2) +
    Math.cos(Cesium.Math.toRadians(c1[1])) *
    Math.cos(Cesium.Math.toRadians(c2[1])) *
    Math.sin(dLon / 2) * Math.sin(dLon / 2);
  return R * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
}

function interpolateAlongPolyline(coordinates, t) {
  if (coordinates.length < 2) return coordinates[0];
  var segLengths = [];
  var totalLength = 0;
  for (var i = 1; i < coordinates.length; i++) {
    var d = haversineDistance(coordinates[i - 1], coordinates[i]);
    segLengths.push(Math.max(d, 0.01));
    totalLength += Math.max(d, 0.01);
  }
  if (totalLength < 0.01) return coordinates[0];
  var target = t * totalLength;
  var accum = 0;
  for (var i = 0; i < segLengths.length; i++) {
    if (accum + segLengths[i] >= target || i === segLengths.length - 1) {
      var frac = (segLengths[i] > 0) ? (target - accum) / segLengths[i] : 0;
      frac = Math.max(0, Math.min(1, frac));
      return [
        coordinates[i][0] + frac * (coordinates[i + 1][0] - coordinates[i][0]),
        coordinates[i][1] + frac * (coordinates[i + 1][1] - coordinates[i][1])
      ];
    }
    accum += segLengths[i];
  }
  return coordinates[coordinates.length - 1];
}

// ========== 颜色映射 ==========

function shadowRatioToColor(ratio) {
  var r, g, b;
  if (ratio < 0.5) {
    var t = ratio / 0.5;
    r = 255;
    g = Math.round(68 + t * (215 - 68));
    b = Math.round(68 - t * 68);
  } else {
    var t = (ratio - 0.5) / 0.5;
    r = Math.round(255 - t * (255 - 34));
    g = Math.round(215 - t * (215 - 170));
    b = Math.round(0 + t * 34);
  }
  return new Cesium.Color(r / 255, g / 255, b / 255, 0.95);
}

// ========== 几何算法 ==========

// 凸包（Andrew 单调链）
function convexHull2D(pts) {
  var points = pts.slice().sort(function (a, b) { return a.x - b.x || a.y - b.y; });
  var n = points.length;
  if (n <= 2) return points.slice();
  function cross(O, A, B) { return (A.x - O.x) * (B.y - O.y) - (A.y - O.y) * (B.x - O.x); }
  var lower = [];
  for (var i = 0; i < n; i++) {
    while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], points[i]) <= 0) lower.pop();
    lower.push(points[i]);
  }
  var upper = [];
  for (var i = n - 1; i >= 0; i--) {
    while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], points[i]) <= 0) upper.pop();
    upper.push(points[i]);
  }
  lower.pop(); upper.pop();
  return lower.concat(upper);
}

// 点在凸多边形内（CCW 顺序）
function pointInConvexPoly(px, py, poly) {
  var n = poly.length;
  if (n < 3) return false;
  for (var i = 0; i < n; i++) {
    var j = (i + 1) % n;
    if ((poly[j].x - poly[i].x) * (py - poly[i].y) - (poly[j].y - poly[i].y) * (px - poly[i].x) < 0)
      return false;
  }
  return true;
}

// 射线法：点是否在多边形内
function ptInPoly(px, py, poly) {
  var inside = false;
  var n = poly.length;
  for (var i = 0, j = n - 1; i < n; j = i++) {
    var xi = poly[i].x, yi = poly[i].y;
    var xj = poly[j].x, yj = poly[j].y;
    if (((yi > py) !== (yj > py)) && (px < (xj - xi) * (py - yi) / (yj - yi) + xi)) {
      inside = !inside;
    }
  }
  return inside;
}

// 点到线段最短距离
function distPtToSeg(px, py, ax, ay, bx, by) {
  var dx = bx - ax, dy = by - ay;
  var lenSq = dx * dx + dy * dy;
  if (lenSq < 0.0001) return Math.sqrt((px - ax) * (px - ax) + (py - ay) * (py - ay));
  var t = Math.max(0, Math.min(1, ((px - ax) * dx + (py - ay) * dy) / lenSq));
  var projX = ax + t * dx, projY = ay + t * dy;
  return Math.sqrt((px - projX) * (px - projX) + (py - projY) * (py - projY));
}

// 点到多边形边界的最短距离（负值=在内部）
function distToPoly(px, py, poly) {
  var inside = ptInPoly(px, py, poly);
  var minDist = Infinity;
  var n = poly.length;
  for (var i = 0; i < n; i++) {
    var j = (i + 1) % n;
    var d = distPtToSeg(px, py, poly[i].x, poly[i].y, poly[j].x, poly[j].y);
    if (d < minDist) minDist = d;
  }
  return inside ? -minDist : minDist;
}

// 查找多边形最近边的外法线方向
function nearestEdgeNormal(px, py, poly) {
  var minD = Infinity, bestNx = 0, bestNy = 0;
  var n = poly.length;
  for (var i = 0; i < n; i++) {
    var j = (i + 1) % n;
    var ax = poly[i].x, ay = poly[i].y, bx = poly[j].x, by = poly[j].y;
    var dx = bx - ax, dy = by - ay;
    var lenSq = dx * dx + dy * dy;
    var t = lenSq > 0.0001 ? Math.max(0, Math.min(1, ((px - ax) * dx + (py - ay) * dy) / lenSq)) : 0;
    var projX = ax + t * dx, projY = ay + t * dy;
    var ddx = px - projX, ddy = py - projY;
    var d = Math.sqrt(ddx * ddx + ddy * ddy);
    if (d < minD) {
      minD = d;
      if (d > 0.01) { bestNx = ddx / d; bestNy = ddy / d; }
      else { var el = Math.sqrt(lenSq); if (el > 0.01) { bestNx = -dy / el; bestNy = dx / el; } }
    }
  }
  return { dist: minD, nx: bestNx, ny: bestNy };
}

// 计算多边形包围盒
function polyBounds(poly) {
  var x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
  for (var i = 0; i < poly.length; i++) {
    if (poly[i].x < x0) x0 = poly[i].x; if (poly[i].x > x1) x1 = poly[i].x;
    if (poly[i].y < y0) y0 = poly[i].y; if (poly[i].y > y1) y1 = poly[i].y;
  }
  return { x0: x0, x1: x1, y0: y0, y1: y1 };
}

// 缓动函数：先慢后快再慢
function easeInOutCubic(t) {
  return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
}
