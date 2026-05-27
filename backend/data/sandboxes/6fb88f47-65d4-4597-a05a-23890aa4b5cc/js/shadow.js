/**
 * shadow.js - 阴影分析与热力图模块
 * 包含：包围盒加载与可视化、建筑足迹/地表要素加载、
 *       太阳方向计算、阴影多边形生成、缓冲区采样、
 *       热力图构建与预加载系统
 * 依赖：config.js, coordinate.js, cesium-init.js
 */

// ========== 全局状态 ==========
var buildingFootprints = null; // [{parts:[[{x,y}...],...], h:number, name:string}]
var footprintsLoaded = false;
var lakePolygons = null;   // [{pts:[{x,y}...], cx, cy, radius}]
var treePolygons = null;   // [[{x,y}...], ...]
var surfaceFeaturesLoaded = false;
var edgeEntities = {};
var nodeEntities = {};
var currentShadowRatios = null;
var isAnalyzing = false;
var boxVisible = false;
var boxPrimitives = [];

// 热力图状态
var heatmapEntities = [];
var heatmapVisible = false;
var cachedPolygons = null;
var cachedGridData = null;
var heatmapAnimId = null;
var preloadedData = {};
var isPreloading = false;
var PRELOAD_TIMES = [];
for (var pt = 6; pt <= 18; pt += PRELOAD_STEP) PRELOAD_TIMES.push(pt);

// ========== OBB 工具 ==========

function createECEFOBB(boxArray, transform) {
  var localCenter = new Cesium.Cartesian3(boxArray[0], boxArray[1], boxArray[2]);
  var halfAxes = new Cesium.Matrix3(
    boxArray[3], boxArray[6], boxArray[9],
    boxArray[4], boxArray[7], boxArray[10],
    boxArray[5], boxArray[8], boxArray[11]
  );
  var ecefCenter = Cesium.Matrix4.multiplyByPoint(transform, localCenter, new Cesium.Cartesian3());
  var rot = Cesium.Matrix4.getMatrix3(transform, new Cesium.Matrix3());
  var ecefHalfAxes = Cesium.Matrix3.multiply(rot, halfAxes, new Cesium.Matrix3());
  return new Cesium.OrientedBoundingBox(ecefCenter, ecefHalfAxes);
}

// OBB 8 个角点（本地坐标）
function getOBBCorners(obb) {
  var c = obb.center, h = obb.halfAxes;
  var corners = [];
  for (var sx = -1; sx <= 1; sx += 2)
    for (var sy = -1; sy <= 1; sy += 2)
      for (var sz = -1; sz <= 1; sz += 2)
        corners.push({
          x: c.x + sx * h[0] + sy * h[1] + sz * h[2],
          y: c.y + sx * h[3] + sy * h[4] + sz * h[5],
          z: c.z + sx * h[6] + sy * h[7] + sz * h[8]
        });
  return corners;
}

// OBB 8 个角点（ECEF 坐标）
function getOBBCornersECEF(obb) {
  var c = obb.center, h = obb.halfAxes;
  var corners = [];
  for (var sx = -1; sx <= 1; sx += 2)
    for (var sy = -1; sy <= 1; sy += 2)
      for (var sz = -1; sz <= 1; sz += 2)
        corners.push(new Cesium.Cartesian3(
          c.x + sx * h[0] + sy * h[1] + sz * h[2],
          c.y + sx * h[3] + sy * h[4] + sz * h[5],
          c.z + sx * h[6] + sy * h[7] + sz * h[8]
        ));
  return corners;
}

// ========== 包围盒加载 ==========

function walkToLevel(node, depth, results, transform) {
  if (depth === SHADOW_BOX_LEVEL) {
    if (node.boundingVolume && node.boundingVolume.box) {
      results.push(createECEFOBB(node.boundingVolume.box, transform));
    }
    return;
  }
  if (node.children) {
    node.children.forEach(function (child) { walkToLevel(child, depth + 1, results, transform); });
  }
}

function loadAllTilesetBoxes(onDone) {
  var rootTile = tileset._root;
  if (!rootTile) return;
  var transform = rootTile.computedTransform || rootTile.transform;
  if (!transform) return;
  tilesetTransformECEF = transform.clone ? transform.clone() : new Cesium.Matrix4(
    transform[0], transform[1], transform[2], transform[3],
    transform[4], transform[5], transform[6], transform[7],
    transform[8], transform[9], transform[10], transform[11],
    transform[12], transform[13], transform[14], transform[15]
  );

  cachedTileBoxes = [];
  var pending = TILESET_FILES.length;

  TILESET_FILES.forEach(function (url) {
    fetch(url)
      .then(function (r) { return r.json(); })
      .then(function (data) {
        if (data.root) walkToLevel(data.root, 0, cachedTileBoxes, tilesetTransformECEF);
        pending--;
        if (pending === 0) {
          console.log('阴影分析：已加载 Level ' + SHADOW_BOX_LEVEL + ' 包围盒 ' + cachedTileBoxes.length + ' 个');
          if (onDone) onDone();
        }
      })
      .catch(function (e) {
        console.warn('加载包围盒失败:', url, e);
        pending--;
        if (pending === 0 && onDone) onDone();
      });
  });
}

// ========== 建筑足迹加载 ==========

function loadBuildingFootprints(onDone) {
  if (footprintsLoaded) { if (onDone) onDone(); return; }
  fetch('footprint/Future_City_Buildings.geojson')
    .then(function (r) { return r.json(); })
    .then(function (data) {
      buildingFootprints = [];
      data.features.forEach(function (f) {
        var height = f.properties.MEAN_Height_1 || 0;
        if (height < 1) return;
        var parts = [];
        var geom = f.geometry;
        var rings;
        if (geom.type === 'Polygon') {
          rings = geom.coordinates;
        } else if (geom.type === 'MultiPolygon') {
          rings = [];
          geom.coordinates.forEach(function (poly) { rings = rings.concat(poly); });
        }
        if (rings) {
          rings.forEach(function (ring) {
            if (ring.length < 3) return;
            var pts = ring.map(function (c) { return lonlatToLocal(c[0], c[1]); });
            parts.push(pts);
          });
        }
        if (parts.length > 0) {
          buildingFootprints.push({ parts: parts, h: height, name: f.properties.name1 || '' });
        }
      });
      footprintsLoaded = true;
      buildBuildingNameMap();
      console.log('[风场] 加载建筑足迹: ' + buildingFootprints.length + ' 栋建筑');
      if (onDone) onDone();
    })
    .catch(function (e) {
      console.error('[风场] 加载建筑足迹失败:', e);
      if (onDone) onDone();
    });
}

// ========== 地表要素加载 ==========

function loadSurfaceFeatures(onDone) {
  var pending = 2;
  lakePolygons = [];
  treePolygons = [];

  function parseRingsToPts(geometry) {
    var rings;
    if (geometry.type === 'Polygon') rings = geometry.coordinates;
    else if (geometry.type === 'MultiPolygon') {
      rings = [];
      geometry.coordinates.forEach(function (poly) { rings = rings.concat(poly); });
    }
    return rings || [];
  }

  function checkDone() {
    pending--;
    if (pending === 0) {
      surfaceFeaturesLoaded = true;
      console.log('[风场] 地表要素: 湖泊 ' + lakePolygons.length + ' 个, 树林 ' + treePolygons.length + ' 块');
      if (onDone) onDone();
    }
  }

  fetch('footprint/Future_City_lake.geojson')
    .then(function (r) { return r.json(); })
    .then(function (data) {
      data.features.forEach(function (f) {
        var rings = parseRingsToPts(f.geometry);
        rings.forEach(function (ring) {
          if (ring.length < 3) return;
          var pts = ring.map(function (c) { return lonlatToLocal(c[0], c[1]); });
          var cx = 0, cy = 0;
          pts.forEach(function (p) { cx += p.x; cy += p.y; });
          cx /= pts.length; cy /= pts.length;
          var maxR = 0;
          pts.forEach(function (p) { var d = Math.sqrt((p.x - cx) * (p.x - cx) + (p.y - cy) * (p.y - cy)); if (d > maxR) maxR = d; });
          lakePolygons.push({ pts: pts, cx: cx, cy: cy, radius: maxR });
        });
      });
      checkDone();
    })
    .catch(function (e) { console.warn('[风场] 湖泊加载失败:', e); checkDone(); });

  fetch('footprint/Future_City_tree.geojson')
    .then(function (r) { return r.json(); })
    .then(function (data) {
      data.features.forEach(function (f) {
        var rings = parseRingsToPts(f.geometry);
        rings.forEach(function (ring) {
          if (ring.length < 3) return;
          var pts = ring.map(function (c) { return lonlatToLocal(c[0], c[1]); });
          treePolygons.push(pts);
        });
      });
      checkDone();
    })
    .catch(function (e) { console.warn('[风场] 树林加载失败:', e); checkDone(); });
}

// ========== 包围盒可视化 ==========

function collectBoxesAtLevel(node, blockName, transform, results, depth, targetLevel) {
  if (depth === targetLevel) {
    if (node.boundingVolume && node.boundingVolume.box) {
      results.push({
        obb: createECEFOBB(node.boundingVolume.box, transform),
        block: blockName
      });
    }
    return;
  }
  if (node.children) {
    node.children.forEach(function (child) {
      collectBoxesAtLevel(child, blockName, transform, results, depth + 1, targetLevel);
    });
  }
}

function loadAllBoxesForViz(callback) {
  if (!tilesetTransformECEF) {
    alert('请等待 3D 模型加载完成');
    return;
  }
  var allBoxes = [];
  var pending = 0;

  var files = [
    { url: '3D_Tiles/tileset.json', name: 'Root' },
    { url: '3D_Tiles/Data/BlockAB/tileset.json', name: 'BlockAB' },
    { url: '3D_Tiles/Data/BlockAY/tileset.json', name: 'BlockAY' },
    { url: '3D_Tiles/Data/BlockXB/tileset.json', name: 'BlockXB' },
    { url: '3D_Tiles/Data/BlockXY/tileset.json', name: 'BlockXY' }
  ];

  pending = files.length;

  files.forEach(function (f) {
    fetch(f.url)
      .then(function (r) { return r.json(); })
      .then(function (data) {
        if (data.root) collectBoxesAtLevel(data.root, f.name, tilesetTransformECEF, allBoxes, 0, SHADOW_BOX_LEVEL);
        pending--;
        if (pending === 0) callback(allBoxes);
      })
      .catch(function (e) {
        console.warn('加载失败: ' + f.url, e);
        pending--;
        if (pending === 0) callback(allBoxes);
      });
  });
}

function drawAllBoxes() {
  clearAllBoxes();
  var btn = document.getElementById('btnShowBoxes');
  btn.textContent = '加载中...';
  btn.disabled = true;

  loadAllBoxesForViz(function (allBoxes) {
    console.log('共加载 ' + allBoxes.length + ' 个包围盒');

    var counts = {};
    allBoxes.forEach(function (b) { counts[b.block] = (counts[b.block] || 0) + 1; });
    Object.keys(counts).forEach(function (k) {
      console.log('  ' + k + ': ' + counts[k] + ' 个');
    });

    var blockNames = Object.keys(BLOCK_LINE_COLORS);
    blockNames.forEach(function (bName) {
      var lineColor = Cesium.Color.fromCssColorString(BLOCK_LINE_COLORS[bName]);
      var faceColor = Cesium.Color.fromCssColorString(BLOCK_FACE_COLORS[bName]);
      var blockBoxes = allBoxes.filter(function (b) { return b.block === bName; });
      if (blockBoxes.length === 0) return;

      var coll = new Cesium.PolylineCollection();
      blockBoxes.forEach(function (item) {
        var cn = getOBBCornersECEF(item.obb);
        coll.add({ positions: [cn[0], cn[1], cn[3], cn[2], cn[0]], width: 1.2 });
        coll.add({ positions: [cn[4], cn[5], cn[7], cn[6], cn[4]], width: 1.2 });
        coll.add({ positions: [cn[0], cn[4]], width: 1.2 });
        coll.add({ positions: [cn[1], cn[5]], width: 1.2 });
        coll.add({ positions: [cn[2], cn[6]], width: 1.2 });
        coll.add({ positions: [cn[3], cn[7]], width: 1.2 });
      });
      coll.material = Cesium.Material.fromType('Color', { color: lineColor });
      viewer.scene.primitives.add(coll);
      boxPrimitives.push(coll);
    });

    // 为顶级块绘制半透明面 + 标签
    var labelBoxes = allBoxes.filter(function (b) {
      return b.block === 'Root' ||
        (b.block !== 'Root' && cachedTileBoxes && cachedTileBoxes.some(function (tb) {
          return tb.center && b.obb.center &&
            Math.abs(tb.center.x - b.obb.center.x) < 1 &&
            Math.abs(tb.center.y - b.obb.center.y) < 1 &&
            Math.abs(tb.center.z - b.obb.center.z) < 1;
        }));
    });

    if (labelBoxes.length === 0) {
      labelBoxes = allBoxes.filter(function (b) { return b.block === 'Root'; });
    }

    var FACE_IDX = [[0,1,3,2],[4,5,7,6],[0,1,5,4],[2,3,7,6],[0,2,6,4],[1,3,7,5]];
    viewer.entities.suspendEvents();
    labelBoxes.slice(0, 6).forEach(function (item) {
      var cn = getOBBCornersECEF(item.obb);
      var faceColor = Cesium.Color.fromCssColorString(BLOCK_FACE_COLORS[item.block] || BLOCK_FACE_COLORS.Root);
      var lineColor = Cesium.Color.fromCssColorString(BLOCK_LINE_COLORS[item.block] || BLOCK_LINE_COLORS.Root);

      FACE_IDX.forEach(function (fi) {
        var e = viewer.entities.add({
          polygon: {
            hierarchy: new Cesium.PolygonHierarchy([cn[fi[0]], cn[fi[1]], cn[fi[3]], cn[fi[2]]]),
            perPositionHeight: true,
            material: faceColor,
            outline: true,
            outlineColor: lineColor,
            outlineWidth: 2
          }
        });
        boxPrimitives.push(e);
      });

      var topCn = cn[0];
      for (var k = 1; k < cn.length; k++) { if (cn[k].z > topCn.z) topCn = cn[k]; }
      var lbl = viewer.entities.add({
        position: topCn,
        label: {
          text: item.block + (item.block === 'Root' ? '' : ' (Block)'),
          font: '14px Microsoft YaHei',
          fillColor: lineColor,
          style: Cesium.LabelStyle.FILL_AND_OUTLINE,
          outlineWidth: 2,
          outlineColor: Cesium.Color.BLACK.withAlpha(0.7),
          verticalOrigin: Cesium.VerticalOrigin.BOTTOM,
          pixelOffset: new Cesium.Cartesian2(0, -8),
          disableDepthTestDistance: Number.POSITIVE_INFINITY
        }
      });
      boxPrimitives.push(lbl);
    });
    viewer.entities.resumeEvents();

    boxVisible = true;
    btn.textContent = '隐藏包围盒';
    btn.disabled = false;
    document.getElementById('analyzeStatus').textContent =
      '已显示 ' + allBoxes.length + ' 个包围盒';
  });
}

function clearAllBoxes() {
  boxPrimitives.forEach(function (p) {
    if (p instanceof Cesium.Entity) {
      viewer.entities.remove(p);
    } else {
      viewer.scene.primitives.remove(p);
    }
  });
  boxPrimitives = [];
  boxVisible = false;
  document.getElementById('btnShowBoxes').textContent = '显示全部包围盒';
}

// ========== 太阳方向计算 ==========

function computeSunDirectionENU(julianDate) {
  var d = Cesium.JulianDate.toDate(julianDate);
  var utcH = d.getUTCHours() + d.getUTCMinutes() / 60 + d.getUTCSeconds() / 3600;
  var startOfYear = Date.UTC(d.getUTCFullYear(), 0, 1);
  var dayOfYear = Math.floor((d.getTime() - startOfYear) / 86400000) + 1;

  var declination = Cesium.Math.toRadians(23.45 * Math.sin(Cesium.Math.toRadians(360 * (dayOfYear - 81) / 365)));
  var solarHours = utcH + CAMPUS_LON / 15;
  var hourAngle = Cesium.Math.toRadians(15 * (solarHours - 12));
  var lat = Cesium.Math.toRadians(CAMPUS_LAT);

  var sinElev = Math.sin(lat) * Math.sin(declination) +
                Math.cos(lat) * Math.cos(declination) * Math.cos(hourAngle);
  var elevation = Math.asin(Math.max(-1, Math.min(1, sinElev)));

  var cosElev = Math.cos(elevation);
  var cosAz = cosElev > 0.001
    ? (Math.sin(declination) - Math.sin(lat) * Math.sin(elevation)) / (Math.cos(lat) * cosElev)
    : 0;
  cosAz = Math.max(-1, Math.min(1, cosAz));
  var azimuth = Math.acos(cosAz);
  if (hourAngle > 0) azimuth = 2 * Math.PI - azimuth;

  return {
    x: Math.cos(elevation) * Math.sin(azimuth),
    y: Math.cos(elevation) * Math.cos(azimuth),
    z: Math.sin(elevation)
  };
}

// ========== 阴影多边形计算 ==========

function computeShadowPolygons() {
  if (!cachedTileBoxes || cachedTileBoxes.length === 0) return [];

  var sd = computeSunDirectionENU(viewer.clock.currentTime);
  if (sd.z < 0.03) return [];

  var polygons = [];
  for (var b = 0; b < cachedTileBoxes.length; b++) {
    var obb = cachedTileBoxes[b];
    var cornersECEF = getOBBCorners(obb);
    var projected = [];

    for (var ci = 0; ci < cornersECEF.length; ci++) {
      var lp = ecefToLocal(cornersECEF[ci]);
      if (lp.z < 0) continue;
      var t = lp.z / sd.z;
      projected.push({ x: lp.x - t * sd.x, y: lp.y - t * sd.y });
    }

    if (projected.length < 3) continue;
    var hull = convexHull2D(projected);
    if (hull.length >= 3) polygons.push(hull);
  }
  return polygons;
}

// ========== 缓冲区采样 ==========

function generateBufferSamples(edge) {
  var coords = edge.coordinates;
  if (coords.length < 2) return [];
  var local = coords.map(function (c) { return lonlatToLocal(c[0], c[1]); });

  var segs = [], totalLen = 0;
  for (var i = 1; i < local.length; i++) {
    var dx = local[i].x - local[i - 1].x, dy = local[i].y - local[i - 1].y;
    var len = Math.sqrt(dx * dx + dy * dy);
    segs.push(Math.max(len, 0.01));
    totalLen += Math.max(len, 0.01);
  }

  var numLong = Math.max(2, Math.ceil(totalLen / SAMPLE_SPACING));
  var offsets = [];
  for (var k = 0; k < TRANSVERSE_COUNT; k++)
    offsets.push(-BUFFER_WIDTH + 2 * BUFFER_WIDTH * k / (TRANSVERSE_COUNT - 1));

  var samples = [];
  for (var li = 0; li < numLong; li++) {
    var t = numLong === 1 ? 0.5 : li / (numLong - 1);
    var target = t * totalLen, accum = 0, si = 0;
    for (var s = 0; s < segs.length; s++) {
      if (accum + segs[s] >= target) { si = s; break; }
      accum += segs[s];
      if (s === segs.length - 1) si = s;
    }
    var frac = segs[si] > 0.01 ? (target - accum) / segs[si] : 0;
    frac = Math.max(0, Math.min(1, frac));

    var px = local[si].x + frac * (local[si + 1].x - local[si].x);
    var py = local[si].y + frac * (local[si + 1].y - local[si].y);

    var dx = local[si + 1].x - local[si].x, dy = local[si + 1].y - local[si].y;
    var segLen = Math.sqrt(dx * dx + dy * dy);
    if (segLen < 0.01) { dx = 1; dy = 0; segLen = 1; }
    var perpX = -dy / segLen, perpY = dx / segLen;

    for (var k = 0; k < offsets.length; k++)
      samples.push({ x: px + offsets[k] * perpX, y: py + offsets[k] * perpY });
  }
  return samples;
}

function isLocalPointInShadow(lx, ly, polygons) {
  for (var i = 0; i < polygons.length; i++) {
    if (pointInConvexPoly(lx, ly, polygons[i])) return true;
  }
  return false;
}

// ========== 阴影分析主流程 ==========

function runShadowAnalysis(onComplete) {
  if (!cachedTileBoxes || cachedTileBoxes.length === 0) {
    document.getElementById('analyzeStatus').textContent = '正在加载 Level ' + SHADOW_BOX_LEVEL + ' 包围盒...';
    loadAllTilesetBoxes(function () {
      if (!cachedTileBoxes || cachedTileBoxes.length === 0) {
        document.getElementById('analyzeStatus').textContent = '未检测到建筑数据，请等待模型加载后重试';
        isAnalyzing = false;
        document.getElementById('btnAnalyze').disabled = false;
        return;
      }
      doAnalysis(onComplete);
    });
  } else {
    doAnalysis(onComplete);
  }
}

function doAnalysis(onComplete) {
  var t0 = performance.now();
  var polygons = computeShadowPolygons();

  if (polygons.length === 0) {
    var allSunny = {};
    graphEdges.forEach(function (edge) { allSunny[edge.id] = 0; });
    updateAllEdgeColors(allSunny);
    onComplete(allSunny);
    return;
  }

  var edgeShadowRatios = {};
  var totalSamples = 0;

  graphEdges.forEach(function (edge) {
    var samples = generateBufferSamples(edge);
    if (samples.length === 0) { edgeShadowRatios[edge.id] = 0; return; }
    var shaded = 0;
    for (var i = 0; i < samples.length; i++) {
      if (isLocalPointInShadow(samples[i].x, samples[i].y, polygons)) shaded++;
    }
    edgeShadowRatios[edge.id] = shaded / samples.length;
    totalSamples += samples.length;
  });

  updateAllEdgeColors(edgeShadowRatios);

  cachedPolygons = polygons;
  preloadedData = {};
  if (heatmapEntities.length > 0) {
    clearHeatmap();
    heatmapVisible = false;
    document.getElementById('btnHeatmap').textContent = '显示热力图';
    document.getElementById('timeSlider').step = 0.5;
  }

  onComplete(edgeShadowRatios);
}

// ========== 路网边着色 ==========

function updateAllEdgeColors(ratios) {
  graphEdges.forEach(function (edge) {
    var entity = edgeEntities[edge.id];
    if (!entity) return;
    var ratio = ratios[edge.id] || 0;
    var color = shadowRatioToColor(ratio);
    entity.polyline.material = new Cesium.ColorMaterialProperty(color);
    entity.polyline.width = 5;
  });
}

function resetEdgeColors() {
  graphEdges.forEach(function (edge) {
    var entity = edgeEntities[edge.id];
    if (!entity) return;
    entity.polyline.material = new Cesium.ColorMaterialProperty(Cesium.Color.WHITE.withAlpha(0.75));
    entity.polyline.width = 3.5;
  });
}

// ========== 热力图 ==========

function exposureToColor(exposure) {
  var hue = 120 * (1 - exposure);
  var sat = 0.85;
  var light = 0.45 + 0.1 * exposure;
  return Cesium.Color.fromCssColorString('hsla(' + hue.toFixed(0) + ',' + (sat * 100).toFixed(0) + '%,' + (light * 100).toFixed(0) + '%,' + HEATMAP_ALPHA + ')');
}

function gaussianBlur(grid, rows, cols) {
  var kernel = [1, 2, 1, 2, 4, 2, 1, 2, 1];
  var result = [];
  for (var r = 0; r < rows; r++) {
    result[r] = [];
    for (var c = 0; c < cols; c++) {
      var sum = 0, w = 0;
      for (var dr = -1; dr <= 1; dr++) {
        for (var dc = -1; dc <= 1; dc++) {
          var rr = r + dr, cc = c + dc;
          if (rr >= 0 && rr < rows && cc >= 0 && cc < cols) {
            var k = kernel[(dr + 1) * 3 + (dc + 1)];
            sum += grid[rr][cc] * k;
            w += k;
          }
        }
      }
      result[r][c] = sum / w;
    }
  }
  return result;
}

function buildHeatmapData(polygons) {
  var minE = Infinity, maxE = -Infinity, minN = Infinity, maxN = -Infinity;
  graphNodes.forEach(function (n) {
    var lp = lonlatToLocal(n.lon, n.lat);
    if (lp.x < minE) minE = lp.x; if (lp.x > maxE) maxE = lp.x;
    if (lp.y < minN) minN = lp.y; if (lp.y > maxN) maxN = lp.y;
  });
  var PAD = 25;
  minE -= PAD; minN -= PAD; maxE += PAD; maxN += PAD;

  var gs = HEATMAP_GRID_SIZE;
  var cols = Math.ceil((maxE - minE) / gs) + 1;
  var rows = Math.ceil((maxN - minN) / gs) + 1;

  var SUB_OFF = [-gs * 0.3, 0, gs * 0.3];
  var grid = [];
  for (var r = 0; r < rows; r++) {
    grid[r] = [];
    for (var c = 0; c < cols; c++) {
      var x = minE + c * gs, y = minN + r * gs;
      var sunny = 0, total = 0;
      for (var si = 0; si < 3; si++)
        for (var sj = 0; sj < 3; sj++, total++)
          if (!isLocalPointInShadow(x + SUB_OFF[si], y + SUB_OFF[sj], polygons)) sunny++;
      grid[r][c] = sunny / total;
    }
  }

  for (var p = 0; p < HEATMAP_BLUR_PASSES; p++)
    grid = gaussianBlur(grid, rows, cols);

  return { grid: grid, rows: rows, cols: cols, minE: minE, minN: minN, gs: gs };
}

function createHeatmapEntities(data, progress) {
  var grid = data.grid, rows = data.rows, cols = data.cols;
  var minE = data.minE, minN = data.minN, gs = data.gs;
  var ep = easeInOutCubic(progress);
  var range = HEATMAP_MAX_HEIGHT - HEATMAP_BASE_HEIGHT;

  viewer.entities.suspendEvents();

  for (var i = 0; i < heatmapEntities.length; i++) {
    viewer.entities.remove(heatmapEntities[i]);
  }
  heatmapEntities = [];

  for (var r = 0; r < rows - 1; r++) {
    for (var c = 0; c < cols - 1; c++) {
      var e00 = grid[r][c], e10 = grid[r][c + 1];
      var e01 = grid[r + 1][c], e11 = grid[r + 1][c + 1];
      var avgE = (e00 + e10 + e01 + e11) / 4;

      var h00 = HEATMAP_BASE_HEIGHT + e00 * range * ep;
      var h10 = HEATMAP_BASE_HEIGHT + e10 * range * ep;
      var h01 = HEATMAP_BASE_HEIGHT + e01 * range * ep;
      var h11 = HEATMAP_BASE_HEIGHT + e11 * range * ep;

      var x0 = minE + c * gs, y0 = minN + r * gs;
      var p00 = localToLonLat(x0, y0);
      var p10 = localToLonLat(x0 + gs, y0);
      var p01 = localToLonLat(x0, y0 + gs);
      var p11 = localToLonLat(x0 + gs, y0 + gs);

      var entity = viewer.entities.add({
        polygon: {
          hierarchy: new Cesium.PolygonHierarchy([
            Cesium.Cartesian3.fromDegrees(p00.lon, p00.lat, h00),
            Cesium.Cartesian3.fromDegrees(p10.lon, p10.lat, h10),
            Cesium.Cartesian3.fromDegrees(p11.lon, p11.lat, h11),
            Cesium.Cartesian3.fromDegrees(p01.lon, p01.lat, h01)
          ]),
          perPositionHeight: true,
          material: exposureToColor(avgE),
          outline: false
        }
      });
      heatmapEntities.push(entity);
    }
  }

  viewer.entities.resumeEvents();
}

function buildHeatmap(polygons, precomputedData) {
  stopHeatmapAnim();
  clearHeatmap();
  cachedPolygons = polygons;

  var data = precomputedData || buildHeatmapData(polygons);
  cachedGridData = data;

  var ANIM_DURATION = 1500;
  var startTime = performance.now();
  createHeatmapEntities(data, 0);

  function animate() {
    var elapsed = performance.now() - startTime;
    var progress = Math.min(elapsed / ANIM_DURATION, 1);
    createHeatmapEntities(data, progress);
    if (progress < 1) {
      heatmapAnimId = requestAnimationFrame(animate);
    } else {
      heatmapAnimId = null;
    }
  }
  heatmapAnimId = requestAnimationFrame(animate);
}

function stopHeatmapAnim() {
  if (heatmapAnimId) { cancelAnimationFrame(heatmapAnimId); heatmapAnimId = null; }
}

function clearHeatmap() {
  stopHeatmapAnim();
  heatmapEntities.forEach(function (e) { viewer.entities.remove(e); });
  heatmapEntities = [];
}

// ========== 预加载系统 ==========

function preloadAllHeatmaps() {
  isPreloading = true;
  preloadedData = {};
  var btnHm = document.getElementById('btnHeatmap');
  var currentHours = Math.round(parseFloat(document.getElementById('timeSlider').value));
  var sorted = PRELOAD_TIMES.slice().sort(function (a, b) {
    return Math.abs(a - currentHours) - Math.abs(b - currentHours);
  });
  var index = 0;

  function preloadNext() {
    if (index >= sorted.length) {
      isPreloading = false;
      btnHm.disabled = false;
      btnHm.textContent = '隐藏热力图';
      document.getElementById('analyzeStatus').textContent =
        '预加载完成！拖动时间轴切换 (' + sorted.length + ' 帧，步长 ' + PRELOAD_STEP + 'h)';
      return;
    }

    var hours = sorted[index];
    var h = Math.floor(hours);
    var m = Math.round((hours - h) * 60);
    var date = new Date(2025, 6, 21, h, m, 0);
    viewer.clock.currentTime = Cesium.JulianDate.fromDate(date);

    var polygons = computeShadowPolygons();
    if (polygons.length > 0) {
      var gridData = buildHeatmapData(polygons);
      var edgeRatios = {};
      graphEdges.forEach(function (edge) {
        var samples = generateBufferSamples(edge);
        if (samples.length === 0) { edgeRatios[edge.id] = 0; return; }
        var shaded = 0;
        for (var si = 0; si < samples.length; si++) {
          if (isLocalPointInShadow(samples[si].x, samples[si].y, polygons)) shaded++;
        }
        edgeRatios[edge.id] = shaded / samples.length;
      });
      preloadedData[hours] = { gridData: gridData, edgeRatios: edgeRatios, polygons: polygons };
    }

    var pct = Math.round(((index + 1) / sorted.length) * 100);
    document.getElementById('analyzeStatus').textContent =
      '预加载热力图 ' + pct + '% (' + (index + 1) + '/' + sorted.length + ')';
    index++;
    setTimeout(preloadNext, 5);
  }
  preloadNext();
}

function switchToPreloadedTime(hours) {
  var data = preloadedData[hours];
  if (!data) return false;
  currentShadowRatios = data.edgeRatios;
  updateAllEdgeColors(data.edgeRatios);
  cachedPolygons = data.polygons;
  cachedGridData = data.gridData;
  stopHeatmapAnim();
  createHeatmapEntities(data.gridData, 1.0);
  return true;
}

function toggleHeatmap() {
  if (heatmapVisible) {
    stopHeatmapAnim();
    heatmapEntities.forEach(function (e) { e.show = false; });
    heatmapVisible = false;
    document.getElementById('timeSlider').step = 0.5;
    document.getElementById('btnHeatmap').textContent = '显示热力图';
  } else {
    if (!cachedPolygons && !currentShadowRatios) {
      alert('请先执行阴影分析');
      return;
    }
    heatmapVisible = true;

    var slider = document.getElementById('timeSlider');
    slider.step = PRELOAD_STEP;
    var hours = parseFloat(slider.value);
    var snapped = Math.round(hours / PRELOAD_STEP) * PRELOAD_STEP;
    snapped = Math.max(6, Math.min(18, snapped));
    slider.value = snapped;

    var sh = Math.floor(snapped);
    var sm = Math.round((snapped - sh) * 60);
    document.getElementById('timeDisplay').textContent =
      String(sh).padStart(2, '0') + ':' + String(sm).padStart(2, '0');

    var date = new Date(2025, 6, 21, sh, sm, 0);
    viewer.clock.currentTime = Cesium.JulianDate.fromDate(date);

    if (preloadedData[snapped]) {
      switchToPreloadedTime(snapped);
    } else if (cachedPolygons) {
      buildHeatmap(cachedPolygons);
    }

    if (Object.keys(preloadedData).length === 0 && !isPreloading) {
      preloadAllHeatmaps();
    }

    document.getElementById('btnHeatmap').textContent = '隐藏热力图';
  }
}
