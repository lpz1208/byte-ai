/**
 * flood.js - 积水分析模块
 * 包含：路网高度采样、积水深度计算、路网积水可视化、降雨量滑块联动
 * 依赖：config.js, coordinate.js, cesium-init.js, shadow.js, wind.js
 */

var nodeHeights = null;
var currentFloodDepths = null;
var floodVisible = false;
var floodThresholds = null;

async function sampleRoadHeights() {
  document.getElementById('floodStatus').textContent = '正在采样地面高度...';

  var positions = graphNodes.map(function (n) {
    return new Cesium.Cartographic(
      Cesium.Math.toRadians(n.lon),
      Cesium.Math.toRadians(n.lat)
    );
  });

  try {
    var results = await viewer.scene.sampleHeightMostDetailed(positions);

    nodeHeights = {};
    var validCount = 0;
    for (var i = 0; i < graphNodes.length; i++) {
      var h = results[i] !== undefined ? results[i] : null;
      if (h !== null && !isNaN(h) && h > -100) {
        graphNodes[i]._groundHeight = h;
        nodeHeights[graphNodes[i].id] = h;
        validCount++;
      }
    }

    console.log('[积水] 高度采样完成: ' + validCount + '/' + graphNodes.length + ' 个节点有有效高度');

    if (validCount < graphNodes.length * 0.3) {
      console.log('[积水] 采样点不足，使用建筑物高度差估算');
      estimateHeightsFromBuildings();
    }
  } catch (e) {
    console.warn('[积水] sampleHeight 失败，使用估算方法:', e);
    estimateHeightsFromBuildings();
  }
}

function estimateHeightsFromBuildings() {
  nodeHeights = {};
  var cx = 0, cy = 0;
  graphNodes.forEach(function (nd) {
    var lp = lonlatToLocal(nd.lon, nd.lat);
    cx += lp.x; cy += lp.y;
  });
  cx /= graphNodes.length; cy /= graphNodes.length;

  graphNodes.forEach(function (nd) {
    var lp = lonlatToLocal(nd.lon, nd.lat);
    var near = getNearbyBuildings(lp.x, lp.y, 80);

    var buildElev = 0;
    near.forEach(function (b) {
      for (var p = 0; p < b.parts.length; p++) {
        var d = Math.abs(distToPoly(lp.x, lp.y, b.parts[p]));
        if (d < 40) buildElev += b.h * 0.02 / Math.max(d / 5, 0.5);
      }
    });

    var lakeDep = 0;
    if (lakePolygons) {
      lakePolygons.forEach(function (lake) {
        var d = Math.sqrt((lp.x - lake.cx) * (lp.x - lake.cx) + (lp.y - lake.cy) * (lp.y - lake.cy));
        if (d < lake.radius * 3) lakeDep += Math.max(0, (1 - d / (lake.radius * 3))) * 4;
      });
    }

    var treeDep = 0;
    if (treePolygons) {
      treePolygons.forEach(function (poly) {
        if (ptInPoly(lp.x, lp.y, poly)) treeDep = 1.5;
      });
    }

    var dx = lp.x - cx, dy = lp.y - cy;
    var terrain = 0;
    terrain += Math.sin(dx / 120 + 0.5) * Math.cos(dy / 100) * 2.5;
    terrain += Math.sin(dx / 60 + dy / 80) * 1.2;
    terrain += Math.cos(dx / 200 - 0.3) * Math.sin(dy / 180) * 1.8;
    terrain += dy / 600 * 3;

    var h = terrain + buildElev - lakeDep - treeDep;
    nd._groundHeight = h;
    nodeHeights[nd.id] = h;
  });

  var hMin = Infinity, hMax = -Infinity;
  graphNodes.forEach(function (nd) {
    if (nd._groundHeight < hMin) hMin = nd._groundHeight;
    if (nd._groundHeight > hMax) hMax = nd._groundHeight;
  });
  console.log('[积水] 估算高度: min=' + hMin.toFixed(2) + 'm, max=' + hMax.toFixed(2) + 'm');
}

function computeFlooding(rainfallMm) {
  if (!nodeHeights) return null;

  var nodeFloodRisk = {};
  graphNodes.forEach(function (nd) {
    if (nd._groundHeight === undefined) { nodeFloodRisk[nd.id] = 0; return; }
    var h = nd._groundHeight;
    var neighbors = [];
    nd.connectedEdges.forEach(function (eid) {
      var edge = edgeMap[eid];
      if (!edge) return;
      var otherId = edge.from === nd.id ? edge.to : edge.from;
      var other = nodeMap[otherId];
      if (other && other._groundHeight !== undefined) neighbors.push(other);
    });
    if (neighbors.length === 0) { nodeFloodRisk[nd.id] = 0; return; }

    var higherCount = 0;
    var totalDiff = 0;
    neighbors.forEach(function (nb) {
      var diff = nb._groundHeight - h;
      if (diff > 0) { higherCount++; totalDiff += diff; }
    });
    var trappedRatio = higherCount / neighbors.length;
    var avgDiff = higherCount > 0 ? totalDiff / higherCount : 0;
    nodeFloodRisk[nd.id] = trappedRatio * avgDiff;
  });

  var hMin = Infinity;
  graphNodes.forEach(function (nd) {
    if (nd._groundHeight !== undefined && nd._groundHeight < hMin) hMin = nd._groundHeight;
  });

  var globalWaterLevel = hMin + rainfallMm / 1000 * 3;
  var floodDepths = {};
  var maxDepth = 0;

  graphEdges.forEach(function (edge) {
    var fromH = nodeHeights[edge.from];
    var toH = nodeHeights[edge.to];
    if (fromH === undefined || toH === undefined) { floodDepths[edge.id] = 0; return; }

    var edgeMinH = Math.min(fromH, toH);
    var localFlood = Math.max(nodeFloodRisk[edge.from] || 0, nodeFloodRisk[edge.to] || 0);
    var globalDepth = Math.max(0, globalWaterLevel - edgeMinH);
    var rainfallFactor = rainfallMm / 100;
    var depth = globalDepth + localFlood * rainfallFactor;

    if (depth > 0) depth *= (1 + Math.log(1 + rainfallMm / 50));

    floodDepths[edge.id] = depth;
    if (depth > maxDepth) maxDepth = depth;
  });

  graphEdges.forEach(function (edge) {
    edge._floodDepth = floodDepths[edge.id];
    edge._floodRatio = maxDepth > 0 ? floodDepths[edge.id] / maxDepth : 0;
  });

  currentFloodDepths = floodDepths;

  if (!floodThresholds) {
    var sorted = [];
    graphEdges.forEach(function (edge) { sorted.push(floodDepths[edge.id]); });
    sorted.sort(function (a, b) { return a - b; });
    var n = sorted.length;
    floodThresholds = [
      sorted[Math.floor(n * 0.25)],
      sorted[Math.floor(n * 0.50)],
      sorted[Math.floor(n * 0.75)]
    ];
    if (floodThresholds[2] < 1e-6) {
      floodThresholds = [0.0002, 0.017, 0.047];
    }
    console.log('[积水] 校准阈值(50mm): P25=' + floodThresholds[0].toFixed(4) +
      ', P50=' + floodThresholds[1].toFixed(4) + ', P75=' + floodThresholds[2].toFixed(4));
  }

  return { depths: floodDepths, maxDepth: maxDepth, waterLevel: globalWaterLevel };
}

function floodDepthToColor(depth) {
  var t = floodThresholds || [0.0002, 0.017, 0.047];
  if (depth < t[0]) return new Cesium.Color(0.7, 0.65, 0.3, 0.6);
  else if (depth < t[1]) return new Cesium.Color(0.39, 0.71, 1.0, 0.85);
  else if (depth < t[2]) return new Cesium.Color(0.2, 0.51, 1.0, 0.9);
  else return new Cesium.Color(0.08, 0.24, 0.8, 0.95);
}

function updateFloodColors(depths) {
  var t = floodThresholds || [0.0002, 0.017, 0.047];
  graphEdges.forEach(function (edge) {
    var entity = edgeEntities[edge.id];
    if (!entity) return;
    var depth = depths[edge.id] || 0;
    var color = floodDepthToColor(depth);
    var width;
    if (depth < t[0]) width = 4;
    else if (depth < t[1]) width = 5;
    else if (depth < t[2]) width = 6;
    else width = 7;
    entity.polyline.material = new Cesium.ColorMaterialProperty(color);
    entity.polyline.width = width;
  });
}
