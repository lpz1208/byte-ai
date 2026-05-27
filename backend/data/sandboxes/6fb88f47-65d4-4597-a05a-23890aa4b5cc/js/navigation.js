/**
 * navigation.js - 林荫导航与 AI 智能推荐模块
 * 包含：导航状态管理、起终点设置、路径计算与绘制、
 *       AI 智能推荐（智谱 GLM API）、建筑名称映射
 * 依赖：config.js, coordinate.js, cesium-init.js, shadow.js
 */

var navState = {
  start: null,
  end: null,
  pathEntities: [],
  startMarker: null,
  endMarker: null,
  active: false,
  startBldEntities: [],
  endBldEntities: [],
};
var navClickHandler = null;
var buildingNameMap = {};
var aiTargetMarkers = [];
var aiPendingData = null;
var aiChatHistory = [];
var navCandidatePaths = [];
var navSelectedIdx = 0;

function buildBuildingNameMap() {
  buildingNameMap = {};
  if (!buildingFootprints) return;
  buildingFootprints.forEach(function (b) {
    if (b.name && b.name.length > 0) {
      buildingNameMap[b.name] = b;
    }
  });
}

function findNearestNodesToBuilding(bld, topN) {
  var dists = [];
  graphNodes.forEach(function (nd) {
    var lp = lonlatToLocal(nd.lon, nd.lat);
    var minD = Infinity;
    for (var p = 0; p < bld.parts.length; p++) {
      var d = Math.abs(distToPoly(lp.x, lp.y, bld.parts[p]));
      if (d < minD) minD = d;
    }
    dists.push({ nodeId: nd.id, dist: minD });
  });
  dists.sort(function (a, b) {
    return a.dist - b.dist;
  });
  return dists.slice(0, topN);
}

function findNearestBuilding(nodeId) {
  if (!buildingFootprints || buildingFootprints.length === 0) return null;
  var node = nodeMap[nodeId];
  if (!node) return null;
  var np = lonlatToLocal(node.lon, node.lat);
  var minD = Infinity,
    nearest = null;
  for (var b = 0; b < buildingFootprints.length; b++) {
    var bld = buildingFootprints[b];
    for (var p = 0; p < bld.parts.length; p++) {
      var d = Math.abs(distToPoly(np.x, np.y, bld.parts[p]));
      if (d < minD) {
        minD = d;
        nearest = bld;
      }
    }
  }
  return nearest;
}

function findOBBsForBuilding(bld) {
  if (!cachedTileBoxes || cachedTileBoxes.length === 0) return [];
  var cx = 0,
    cy = 0,
    cnt = 0;
  bld.parts.forEach(function (part) {
    part.forEach(function (pt) {
      cx += pt.x;
      cy += pt.y;
      cnt++;
    });
  });
  if (cnt === 0) return [];
  cx /= cnt;
  cy /= cnt;
  var maxR = 0;
  bld.parts.forEach(function (part) {
    part.forEach(function (pt) {
      var d = Math.sqrt((pt.x - cx) * (pt.x - cx) + (pt.y - cy) * (pt.y - cy));
      if (d > maxR) maxR = d;
    });
  });
  var matched = [];
  for (var i = 0; i < cachedTileBoxes.length; i++) {
    var lc = ecefToLocal(cachedTileBoxes[i].center);
    var d = Math.sqrt((lc.x - cx) * (lc.x - cx) + (lc.y - cy) * (lc.y - cy));
    if (d < maxR + 8) matched.push(cachedTileBoxes[i]);
  }
  if (matched.length === 0) {
    var minD = Infinity,
      nearest = null;
    for (var j = 0; j < cachedTileBoxes.length; j++) {
      var lc2 = ecefToLocal(cachedTileBoxes[j].center);
      var d2 = Math.sqrt(
        (lc2.x - cx) * (lc2.x - cx) + (lc2.y - cy) * (lc2.y - cy),
      );
      if (d2 < minD) {
        minD = d2;
        nearest = cachedTileBoxes[j];
      }
    }
    if (nearest) matched.push(nearest);
  }
  return matched;
}

function getBuildingMaxHeight(bld) {
  var obbs = findOBBsForBuilding(bld);

  if (!obbs || obbs.length === 0) {
    return bld.h || 30;
  }

  var maxHeight = 0;

  obbs.forEach(function (obb) {
    var corners = getOBBCornersECEF(obb);

    corners.forEach(function (corner) {
      var carto = Cesium.Cartographic.fromCartesian(corner);

      if (carto.height > maxHeight) {
        maxHeight = carto.height;
      }
    });
  });

  return maxHeight;
}

function drawOBBHighlight(obbs, cssColor) {
  var entities = [];
  var cesiumColor = Cesium.Color.fromCssColorString(cssColor);
  var lineColor = cesiumColor.withAlpha(0.85);
  var faceColor = cesiumColor.withAlpha(0.15);
  var FACE_IDX = [
    [0, 1, 3, 2],
    [4, 5, 7, 6],
    [0, 1, 5, 4],
    [2, 3, 7, 6],
    [0, 2, 6, 4],
    [1, 3, 7, 5],
  ];
  obbs.forEach(function (obb) {
    var cn = getOBBCornersECEF(obb);
    FACE_IDX.forEach(function (fi) {
      entities.push(
        viewer.entities.add({
          polygon: {
            hierarchy: new Cesium.PolygonHierarchy([
              cn[fi[0]],
              cn[fi[1]],
              cn[fi[3]],
              cn[fi[2]],
            ]),
            perPositionHeight: true,
            material: faceColor,
            outline: true,
            outlineColor: lineColor,
          },
        }),
      );
    });
    var edges = [
      [0, 1],
      [1, 3],
      [3, 2],
      [2, 0],
      [4, 5],
      [5, 7],
      [7, 6],
      [6, 4],
      [0, 4],
      [1, 5],
      [2, 6],
      [3, 7],
    ];
    edges.forEach(function (eg) {
      entities.push(
        viewer.entities.add({
          polyline: {
            positions: [cn[eg[0]], cn[eg[1]]],
            width: 2.5,
            material: new Cesium.PolylineGlowMaterialProperty({
              glowPower: 0.15,
              color: lineColor,
            }),
          },
        }),
      );
    });
  });
  return entities;
}

function drawFootprintHighlight(bld, cssColor) {
  if (!bld) return [];

  var entities = [];

  var cesiumColor = Cesium.Color.fromCssColorString(cssColor);

  var maxHeight = getBuildingMaxHeight(bld) * 0.7;

  var EXPAND = 1.5;

  bld.parts.forEach(function (part) {
    // ========= 外扩轮廓 =========

    var cx = 0;
    var cy = 0;

    part.forEach(function (pt) {
      cx += pt.x;
      cy += pt.y;
    });

    cx /= part.length;
    cy /= part.length;

    var expanded = part.map(function (pt) {
      var dx = pt.x - cx;
      var dy = pt.y - cy;

      var dist = Math.sqrt(dx * dx + dy * dy);

      if (dist < 0.01) {
        return pt;
      }

      var scale = (dist + EXPAND) / dist;

      return {
        x: cx + dx * scale,
        y: cy + dy * scale,
      };
    });

    // ========= footprint positions =========

    var positions = expanded.map(function (pt) {
      var ll = localToLonLat(pt.x, pt.y);

      return Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat, 0);
    });

    // ========= 主体 =========

    var polygonEntity = viewer.entities.add({
      polygon: {
        hierarchy: new Cesium.PolygonHierarchy(positions),

        height: 0,

        extrudedHeight: maxHeight + 4,

        material: cesiumColor.withAlpha(0.12),

        outline: true,

        outlineColor: cesiumColor.withAlpha(0.95),

        outlineWidth: 3,

        closeTop: true,

        closeBottom: true,
      },
    });

    entities.push(polygonEntity);

    // ========= 顶部发光边缘 =========

    var topPositions = expanded.map(function (pt) {
      var ll = localToLonLat(pt.x, pt.y);

      return Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat, maxHeight + 5);
    });

    topPositions.push(topPositions[0]);

    var roofLine = viewer.entities.add({
      polyline: {
        positions: topPositions,

        width: 4,

        material: new Cesium.PolylineGlowMaterialProperty({
          glowPower: 0.25,

          color: cesiumColor.withAlpha(0.95),
        }),

        clampToGround: false,
      },
    });

    entities.push(roofLine);
  });

  return entities;
}

// function drawFootprintHighlight(bld, cssColor) {
//   if (!bld) return [];
//   var entities = [];
//   var cesiumColor = Cesium.Color.fromCssColorString(cssColor);
//   var EXPAND = 2.5;
//   bld.parts.forEach(function (part) {
//     var cx2 = 0, cy2 = 0;
//     part.forEach(function (pt) { cx2 += pt.x; cy2 += pt.y; });
//     cx2 /= part.length; cy2 /= part.length;
//     var expanded = part.map(function (pt) {
//       var ddx = pt.x - cx2, ddy = pt.y - cy2;
//       var dist = Math.sqrt(ddx * ddx + ddy * ddy);
//       if (dist < 0.1) return { x: pt.x, y: pt.y };
//       var scale = (dist + EXPAND) / dist;
//       return { x: cx2 + ddx * scale, y: cy2 + ddy * scale };
//     });
//     var positions = expanded.map(function (pt) {
//       var ll = localToLonLat(pt.x, pt.y);
//       return Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat);
//     });
//     entities.push(viewer.entities.add({
//       polygon: {
//         hierarchy: new Cesium.PolygonHierarchy(positions),
//         height: 0.5,
//         extrudedHeight: bld.h + 3,
//         material: cesiumColor.withAlpha(0.2),
//         outline: true,
//         outlineColor: cesiumColor.withAlpha(0.7),
//         closeTop: true,
//         closeBottom: true
//       }
//     }));
//   });
//   return entities;
// }

function highlightBuildingForNode(nodeId, cssColor, stateKey) {
  navState[stateKey].forEach(function (e) {
    viewer.entities.remove(e);
  });

  navState[stateKey] = [];

  var bld = findNearestBuilding(nodeId);

  if (!bld) return;

  navState[stateKey] = drawFootprintHighlight(bld, cssColor);
}

// function highlightBuildingForNode(nodeId, cssColor, stateKey) {
//   navState[stateKey].forEach(function (e) { viewer.entities.remove(e); });
//   navState[stateKey] = [];
//   var bld = findNearestBuilding(nodeId);
//   if (!bld) return;
//   if (cachedTileBoxes && cachedTileBoxes.length > 0) {
//     var obbs = findOBBsForBuilding(bld);
//     if (obbs.length > 0) {
//       navState[stateKey] = drawOBBHighlight(obbs, cssColor);
//       return;
//     }
//   }
//   navState[stateKey] = drawFootprintHighlight(bld, cssColor);
// }

function populateNavBuildingSelects() {
  if (!buildingFootprints || buildingFootprints.length === 0) return;
  var startSel = document.getElementById("navStartSel");
  var endSel = document.getElementById("navEndSel");
  while (startSel.options.length > 1) startSel.remove(1);
  while (endSel.options.length > 1) endSel.remove(1);

  var named = buildingFootprints.filter(function (b) {
    return b.name && b.name.length > 0;
  });
  named.sort(function (a, b) {
    return a.name.localeCompare(b.name, "zh");
  });

  named.forEach(function (bld) {
    var nearest = findNearestNodesToBuilding(bld, 3);
    nearest.forEach(function (n) {
      var opt1 = document.createElement("option");
      opt1.value = n.nodeId;
      opt1.textContent = bld.name + " (最近" + n.dist.toFixed(0) + "m)";
      startSel.appendChild(opt1);

      var opt2 = document.createElement("option");
      opt2.value = n.nodeId;
      opt2.textContent = bld.name + " (最近" + n.dist.toFixed(0) + "m)";
      endSel.appendChild(opt2);
    });
  });
}

function setupNavClickHandler() {
  if (navClickHandler) return;
  navClickHandler = new Cesium.ScreenSpaceEventHandler(viewer.scene.canvas);

  navClickHandler.setInputAction(function (click) {
    if (!navState.active) return;
    var cartesian = viewer.camera.pickEllipsoid(
      click.position,
      viewer.scene.globe.ellipsoid,
    );
    if (!cartesian) return;
    var carto = Cesium.Cartographic.fromCartesian(cartesian);
    var clickLon = Cesium.Math.toDegrees(carto.longitude);
    var clickLat = Cesium.Math.toDegrees(carto.latitude);

    var minD = Infinity,
      nearestNode = null;
    graphNodes.forEach(function (nd) {
      var d = haversineDistance([clickLon, clickLat], [nd.lon, nd.lat]);
      if (d < minD) {
        minD = d;
        nearestNode = nd.id;
      }
    });

    if (!nearestNode || minD > 50) return;

    if (!navState.start) {
      setNavStart(nearestNode);
    } else if (!navState.end && nearestNode !== navState.start) {
      setNavEnd(nearestNode);
    }
  }, Cesium.ScreenSpaceEventType.LEFT_CLICK);
}

function setNavStart(nodeId) {
  navState.start = nodeId;
  var sn = nodeMap[nodeId];
  document.getElementById("navStartClick").textContent = nodeId;
  document.getElementById("navStartClick").style.color = "#e2e8f0";
  var startSel = document.getElementById("navStartSel");
  for (var i = 0; i < startSel.options.length; i++) {
    if (startSel.options[i].value === nodeId) {
      startSel.selectedIndex = i;
      break;
    }
  }
  if (navState.startMarker) viewer.entities.remove(navState.startMarker);
  highlightBuildingForNode(nodeId, "#ffffff", "startBldEntities");
  navState.startMarker = viewer.entities.add({
    position: Cesium.Cartesian3.fromDegrees(sn.lon, sn.lat, 20),
    point: {
      pixelSize: 12,
      color: Cesium.Color.WHITE.withAlpha(0.95),
      outlineColor: Cesium.Color.WHITE.withAlpha(0.3),
      outlineWidth: 3,
      disableDepthTestDistance: Number.POSITIVE_INFINITY,
    },
    label: {
      text: " 起 ",
      font: "13px Microsoft YaHei",
      fillColor: Cesium.Color.WHITE,
      style: Cesium.LabelStyle.FILL,
      backgroundColor: new Cesium.Color(1, 1, 1, 0.12),
      backgroundPadding: new Cesium.Cartesian2(10, 6),
      verticalOrigin: Cesium.VerticalOrigin.BOTTOM,
      pixelOffset: new Cesium.Cartesian2(0, -16),
      disableDepthTestDistance: Number.POSITIVE_INFINITY,
    },
  });
}

function setNavEnd(nodeId) {
  navState.end = nodeId;
  var en = nodeMap[nodeId];
  document.getElementById("navEndClick").textContent = nodeId;
  document.getElementById("navEndClick").style.color = "#e2e8f0";
  var endSel = document.getElementById("navEndSel");
  for (var i = 0; i < endSel.options.length; i++) {
    if (endSel.options[i].value === nodeId) {
      endSel.selectedIndex = i;
      break;
    }
  }
  if (navState.endMarker) viewer.entities.remove(navState.endMarker);
  highlightBuildingForNode(nodeId, "#ffffff", "endBldEntities");
  navState.endMarker = viewer.entities.add({
    position: Cesium.Cartesian3.fromDegrees(en.lon, en.lat, 20),
    point: {
      pixelSize: 12,
      color: Cesium.Color.WHITE.withAlpha(0.95),
      outlineColor: Cesium.Color.WHITE.withAlpha(0.3),
      outlineWidth: 3,
      disableDepthTestDistance: Number.POSITIVE_INFINITY,
    },
    label: {
      text: " 终 ",
      font: "13px Microsoft YaHei",
      fillColor: Cesium.Color.WHITE,
      style: Cesium.LabelStyle.FILL,
      backgroundColor: new Cesium.Color(1, 1, 1, 0.12),
      backgroundPadding: new Cesium.Cartesian2(10, 6),
      verticalOrigin: Cesium.VerticalOrigin.BOTTOM,
      pixelOffset: new Cesium.Cartesian2(0, -16),
      disableDepthTestDistance: Number.POSITIVE_INFINITY,
    },
  });
}

function flyToRouteStart() {
  if (!navCandidatePaths || navCandidatePaths.length === 0) return;
  var selPath = navCandidatePaths[navSelectedIdx];
  if (!selPath || !selPath.edges || selPath.edges.length === 0) return;

  var startNodeId = navState.start;
  if (!startNodeId) return;
  var startNode = nodeMap[startNodeId];
  if (!startNode) return;

  // Compute the direction from start along the first edge
  var firstEdge = edgeMap[selPath.edges[0]];
  var dirLon, dirLat;
  if (firstEdge.from === startNodeId) {
    // Path goes forward: use the second coordinate of the edge
    var secondCoord =
      firstEdge.coordinates.length > 1
        ? firstEdge.coordinates[1]
        : firstEdge.coordinates[0];
    dirLon = secondCoord[0];
    dirLat = secondCoord[1];
  } else {
    // Path goes backward: use the second-to-last coordinate
    var prevCoord =
      firstEdge.coordinates.length > 1
        ? firstEdge.coordinates[firstEdge.coordinates.length - 2]
        : firstEdge.coordinates[0];
    dirLon = prevCoord[0];
    dirLat = prevCoord[1];
  }

  // Camera offset: slightly behind and above the start node
  var offsetDist = 0.00025; // ~25m behind
  var dx = startNode.lon - dirLon;
  var dy = startNode.lat - dirLat;
  var dl = Math.sqrt(dx * dx + dy * dy);
  if (dl < 1e-8) {
    dx = 0.0001;
    dy = 0;
    dl = Math.sqrt(dx * dx + dy * dy);
  }
  var camLon = startNode.lon + (dx / dl) * offsetDist;
  var camLat = startNode.lat + (dy / dl) * offsetDist;

  viewer.camera.flyTo({
    destination: Cesium.Cartesian3.fromDegrees(camLon, camLat, 35),
    orientation: {
      heading: Cesium.Math.toRadians(0),
      pitch: Cesium.Math.toRadians(-15),
      roll: 0,
    },
    duration: 1.8,
  });

  // After arriving, look toward the path direction (adjust heading)
  setTimeout(function () {
    var startCartesian = Cesium.Cartesian3.fromDegrees(
      startNode.lon,
      startNode.lat,
      20,
    );
    var dirCartesian = Cesium.Cartesian3.fromDegrees(dirLon, dirLat, 20);
    var headingDir = new Cesium.Cartesian3();
    Cesium.Cartesian3.subtract(dirCartesian, startCartesian, headingDir);
    Cesium.Cartesian3.normalize(headingDir, headingDir);

    // Compute heading angle
    var startNormal = Cesium.Cartesian3.normalize(
      startCartesian,
      new Cesium.Cartesian3(),
    );
    var right = new Cesium.Cartesian3();
    Cesium.Cartesian3.cross(startNormal, headingDir, right);
    Cesium.Cartesian3.normalize(right, right);
    var forward = new Cesium.Cartesian3();
    Cesium.Cartesian3.cross(right, startNormal, forward);
    Cesium.Cartesian3.normalize(forward, forward);

    // Heading from east-reference
    var east = new Cesium.Cartesian3(
      -Math.sin(Cesium.Math.toRadians(startNode.lon)),
      Math.cos(Cesium.Math.toRadians(startNode.lon)),
      0,
    );
    var north = new Cesium.Cartesian3(
      -Math.sin(Cesium.Math.toRadians(startNode.lat)) *
        Math.cos(Cesium.Math.toRadians(startNode.lon)),
      -Math.sin(Cesium.Math.toRadians(startNode.lat)) *
        Math.sin(Cesium.Math.toRadians(startNode.lon)),
      Math.cos(Cesium.Math.toRadians(startNode.lat)),
    );
    var headingRad = Math.atan2(
      Cesium.Cartesian3.dot(forward, east),
      Cesium.Cartesian3.dot(forward, north),
    );

    viewer.camera.flyTo({
      destination: Cesium.Cartesian3.fromDegrees(camLon, camLat, 35),
      orientation: {
        heading: headingRad,
        pitch: Cesium.Math.toRadians(-12),
        roll: 0,
      },
      duration: 1.2,
    });
  }, 2000);
}

function appendConfirmButton(container) {
  var wrap = document.createElement("div");
  wrap.style.cssText =
    "display:flex;align-items:center;justify-content:space-between;margin-top:10px;padding-top:8px;border-top:1px solid rgba(125,211,252,0.1);";

  // 左侧：飞到起点按钮
  var leftGroup = document.createElement("div");
  leftGroup.style.cssText = "display:flex;align-items:center;gap:8px;";

  var startLabel = document.createElement("span");
  startLabel.textContent = "起点";
  startLabel.style.cssText = "font-size:11px;color:#94a3b8;";

  var btn = document.createElement("button");
  btn.className = "nav-action-btn";
  btn.title = "定位到起点";
  btn.style.cssText =
    "width:38px;height:38px;border-radius:50%;border:1.5px solid rgba(125,211,252,0.3);" +
    "background:linear-gradient(135deg, rgba(56,189,248,0.10), rgba(167,139,250,0.10));" +
    "color:#94a3b8;cursor:pointer;display:flex;align-items:center;justify-content:center;" +
    "backdrop-filter:blur(8px);-webkit-backdrop-filter:blur(8px);" +
    "box-shadow:0 2px 8px rgba(56,189,248,0.08);transition:all 0.25s;";
  btn.innerHTML =
    '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">' +
    '<circle cx="12" cy="12" r="10"/>' +
    '<circle cx="12" cy="12" r="3"/>' +
    "</svg>";
  btn.addEventListener("click", function () {
    flyToRouteStart();
  });
  btn.addEventListener("mouseenter", function () {
    this.style.borderColor = "rgba(125,211,252,0.6)";
    this.style.boxShadow = "0 2px 14px rgba(56,189,248,0.2)";
    this.style.background =
      "linear-gradient(135deg, rgba(56,189,248,0.20), rgba(167,139,250,0.20))";
    this.style.color = "#e2e8f0";
  });
  btn.addEventListener("mouseleave", function () {
    this.style.borderColor = "rgba(125,211,252,0.3)";
    this.style.boxShadow = "0 2px 8px rgba(56,189,248,0.08)";
    this.style.background =
      "linear-gradient(135deg, rgba(56,189,248,0.10), rgba(167,139,250,0.10))";
    this.style.color = "#94a3b8";
  });

  leftGroup.appendChild(startLabel);
  leftGroup.appendChild(btn);

  // 右侧：开始导览按钮
  var rightGroup = document.createElement("div");
  rightGroup.style.cssText = "display:flex;align-items:center;gap:8px;";

  var tourBtn = document.createElement("button");
  tourBtn.className = "nav-action-btn";
  tourBtn.title = "开始全程导览";
  tourBtn.style.cssText =
    "padding:0 16px;height:38px;border-radius:19px;border:1.5px solid rgba(74,222,128,0.4);" +
    "background:linear-gradient(135deg, rgba(74,222,128,0.15), rgba(34,197,94,0.15));" +
    "color:#4ade80;cursor:pointer;display:flex;align-items:center;justify-content:center;gap:6px;" +
    "backdrop-filter:blur(8px);-webkit-backdrop-filter:blur(8px);font-size:12px;font-weight:500;" +
    "box-shadow:0 2px 8px rgba(74,222,128,0.15);transition:all 0.25s;";
  tourBtn.innerHTML =
    '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">' +
    '<polygon points="5 3 19 12 5 21 5 3"/>' +
    "</svg><span>全程导览</span>";
  tourBtn.addEventListener("click", function () {
    if (window.PathTour) {
      window.PathTour.start();
    }
  });
  tourBtn.addEventListener("mouseenter", function () {
    this.style.borderColor = "rgba(74,222,128,0.7)";
    this.style.boxShadow = "0 2px 14px rgba(74,222,128,0.3)";
    this.style.background =
      "linear-gradient(135deg, rgba(74,222,128,0.25), rgba(34,197,94,0.25))";
    this.style.color = "#86efac";
  });
  tourBtn.addEventListener("mouseleave", function () {
    this.style.borderColor = "rgba(74,222,128,0.4)";
    this.style.boxShadow = "0 2px 8px rgba(74,222,128,0.15)";
    this.style.background =
      "linear-gradient(135deg, rgba(74,222,128,0.15), rgba(34,197,94,0.15))";
    this.style.color = "#4ade80";
  });

  rightGroup.appendChild(tourBtn);

  wrap.appendChild(leftGroup);
  wrap.appendChild(rightGroup);
  container.appendChild(wrap);
}

function pathStats(edges) {
  var realLength = 0,
    totalShade = 0,
    shadeCount = 0,
    totalWind = 0,
    windCount = 0;
  var totalFlood = 0,
    floodCount = 0,
    maxFlood = 0;
  edges.forEach(function (eid) {
    realLength += edgeMap[eid].length;
    if (currentShadowRatios && currentShadowRatios[eid] !== undefined) {
      totalShade += currentShadowRatios[eid];
      shadeCount++;
    }
    if (edgeMap[eid]._windSpeed !== undefined) {
      totalWind += edgeMap[eid]._windSpeed;
      windCount++;
    }
    if (
      edgeMap[eid]._floodDepth !== undefined &&
      edgeMap[eid]._floodDepth > 0
    ) {
      totalFlood += edgeMap[eid]._floodDepth;
      floodCount++;
      if (edgeMap[eid]._floodDepth > maxFlood)
        maxFlood = edgeMap[eid]._floodDepth;
    }
  });
  return {
    length: realLength,
    avgShade: shadeCount > 0 ? totalShade / shadeCount : 0,
    avgWind: windCount > 0 ? totalWind / windCount : 0,
    avgFlood: floodCount > 0 ? totalFlood / floodCount : 0,
    maxFlood: maxFlood,
  };
}

function setEdgeCosts(mode) {
  graphEdges.forEach(function (edge) {
    if (mode === "shortest") {
      edge.dynamicCost = edge.length;
    } else if (mode === "shadiest") {
      if (currentShadowRatios && currentShadowRatios[edge.id] !== undefined) {
        edge.dynamicCost =
          edge.length * (1 + 3.0 * (1 - currentShadowRatios[edge.id]));
      } else {
        edge.dynamicCost = edge.length;
      }
    } else if (mode === "coolest") {
      if (edge._windSpeed !== undefined) {
        var wf = 1 + 2.0 / Math.max(edge._windSpeed, 0.1);
        if (currentShadowRatios && currentShadowRatios[edge.id] !== undefined) {
          wf += 1.5 * (1 - currentShadowRatios[edge.id]);
        }
        edge.dynamicCost = edge.length * wf;
      } else {
        edge.dynamicCost = edge.length;
      }
    } else if (mode === "flood") {
      var fd = edge._floodDepth || 0;
      var ff = 1 + 200.0 * fd;
      if (fd > 0.02) ff += 50;
      if (fd > 0.05) ff += 200;
      edge.dynamicCost = edge.length * ff;
    }
  });
}

function findTop2Paths(startId, endId) {
  var path1 = dijkstra(startId, endId);
  if (!path1) return [];
  var results = [{ path: path1, stats: pathStats(path1.edges) }];

  var candidates = [];
  for (var ei = 0; ei < path1.edges.length; ei++) {
    var blockedEid = path1.edges[ei];
    var origCost = edgeMap[blockedEid].dynamicCost;
    edgeMap[blockedEid].dynamicCost = 1e12;
    var alt = dijkstra(startId, endId);
    edgeMap[blockedEid].dynamicCost = origCost;
    if (!alt) continue;
    var same =
      alt.edges.length === path1.edges.length &&
      alt.edges.every(function (e, idx) {
        return e === path1.edges[idx];
      });
    if (same) continue;
    candidates.push({ path: alt, stats: pathStats(alt.edges) });
  }

  var seen = {};
  seen[path1.edges.join(",")] = true;
  var uniqueCandidates = [];
  for (var ci = 0; ci < candidates.length; ci++) {
    var key = candidates[ci].path.edges.join(",");
    if (!seen[key]) {
      seen[key] = true;
      uniqueCandidates.push(candidates[ci]);
    }
  }

  uniqueCandidates.sort(function (a, b) {
    return a.path.totalCost - b.path.totalCost;
  });
  if (uniqueCandidates.length > 0) results.push(uniqueCandidates[0]);
  return results;
}

function drawPath(edges, color, width) {
  var entities = [];
  var cesiumColor = Cesium.Color.fromCssColorString(color);
  var H = 0.5; // 贴近地面（0.5米高）
  var HALF_W = (width || 7) * 0.7;

  // 1) Merge all edge coordinates into one continuous polyline
  var merged = [];
  edges.forEach(function (eid, idx) {
    var edge = edgeMap[eid];
    for (var k = 0; k < edge.coordinates.length; k++) {
      if (idx > 0 && k === 0) {
        var last = merged[merged.length - 1];
        if (
          Math.abs(edge.coordinates[k][0] - last[0]) +
            Math.abs(edge.coordinates[k][1] - last[1]) <
          1e-6
        )
          continue;
      }
      merged.push(edge.coordinates[k]);
    }
  });

  var pts = merged.map(function (c) {
    return lonlatToLocal(c[0], c[1]);
  });
  if (pts.length < 2) return entities;

  // 2) Precompute segment normals
  var segN = [];
  for (var s = 0; s < pts.length - 1; s++) {
    var sdx = pts[s + 1].x - pts[s].x,
      sdy = pts[s + 1].y - pts[s].y;
    var sl = Math.sqrt(sdx * sdx + sdy * sdy);
    if (sl < 0.01) {
      sdx = 1;
      sdy = 0;
      sl = 1;
    }
    segN.push({ x: -sdy / sl, y: sdx / sl });
  }

  // 3) Offset with miter joins + round corners
  var leftPts = [],
    rightPts = [];
  var MAX_MITER = 2.5;
  var ROUND_SEGS = 4;

  for (var i = 0; i < pts.length; i++) {
    if (i === 0) {
      leftPts.push({
        x: pts[i].x + segN[0].x * HALF_W,
        y: pts[i].y + segN[0].y * HALF_W,
      });
      rightPts.push({
        x: pts[i].x - segN[0].x * HALF_W,
        y: pts[i].y - segN[0].y * HALF_W,
      });
    } else if (i === pts.length - 1) {
      var lastN = segN[segN.length - 1];
      leftPts.push({
        x: pts[i].x + lastN.x * HALF_W,
        y: pts[i].y + lastN.y * HALF_W,
      });
      rightPts.push({
        x: pts[i].x - lastN.x * HALF_W,
        y: pts[i].y - lastN.y * HALF_W,
      });
    } else {
      // miter join
      var n1 = segN[i - 1],
        n2 = segN[i];
      var mx = n1.x + n2.x,
        my = n1.y + n2.y;
      var ml = Math.sqrt(mx * mx + my * my);
      if (ml < 0.01) {
        leftPts.push({
          x: pts[i].x + n1.x * HALF_W,
          y: pts[i].y + n1.y * HALF_W,
        });
        rightPts.push({
          x: pts[i].x - n1.x * HALF_W,
          y: pts[i].y - n1.y * HALF_W,
        });
        continue;
      }
      mx /= ml;
      my /= ml;
      var dot = mx * n1.x + my * n1.y;
      var offset = HALF_W / Math.max(dot, 0.25);
      if (offset > HALF_W * MAX_MITER) offset = HALF_W * MAX_MITER;

      // rounded arc: add intermediate points from n1 to n2
      var startAngle = Math.atan2(n1.y, n1.x);
      var endAngle = Math.atan2(n2.y, n2.x);
      var diff = endAngle - startAngle;
      if (diff > Math.PI) diff -= 2 * Math.PI;
      if (diff < -Math.PI) diff += 2 * Math.PI;

      // left side arc
      for (var r = 0; r <= ROUND_SEGS; r++) {
        var t = r / ROUND_SEGS;
        var a = startAngle + diff * t;
        var cosA = Math.cos(a),
          sinA = Math.sin(a);
        leftPts.push({
          x: pts[i].x + cosA * HALF_W,
          y: pts[i].y + sinA * HALF_W,
        });
      }
      // right side arc (opposite normals)
      var rs = Math.atan2(-n1.y, -n1.x);
      var re = Math.atan2(-n2.y, -n2.x);
      var rd = re - rs;
      if (rd > Math.PI) rd -= 2 * Math.PI;
      if (rd < -Math.PI) rd += 2 * Math.PI;
      for (var r2 = 0; r2 <= ROUND_SEGS; r2++) {
        var t2 = r2 / ROUND_SEGS;
        var a2 = rs + rd * t2;
        rightPts.push({
          x: pts[i].x + Math.cos(a2) * HALF_W,
          y: pts[i].y + Math.sin(a2) * HALF_W,
        });
      }
    }
  }

  // 4) Single polygon
  var polyPos = [];
  leftPts.forEach(function (p) {
    var ll = localToLonLat(p.x, p.y);
    polyPos.push(Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat, H));
  });
  for (var j = rightPts.length - 1; j >= 0; j--) {
    var ll2 = localToLonLat(rightPts[j].x, rightPts[j].y);
    polyPos.push(Cesium.Cartesian3.fromDegrees(ll2.lon, ll2.lat, H));
  }

  entities.push(
    viewer.entities.add({
      polygon: {
        hierarchy: new Cesium.PolygonHierarchy(polyPos),
        perPositionHeight: true, // 使用绝对高度
        classificationType: Cesium.ClassificationType.TERRAIN, // 贴合地形
        material: cesiumColor.withAlpha(0.35),
        outline: true,
        outlineColor: cesiumColor.withAlpha(0.7),
      },
    }),
  );

  // 5) Arrows at edge junctions
  var ARROW_LEN = 3.5;
  for (var i = 0; i < edges.length - 1; i++) {
    var e1 = edgeMap[edges[i]];
    var e2 = edgeMap[edges[i + 1]];

    var sharedNode = null;
    if (e1.to === e2.from || e1.to === e2.to) sharedNode = e1.to;
    else if (e1.from === e2.from || e1.from === e2.to) sharedNode = e1.from;
    if (!sharedNode) continue;

    var nd = nodeMap[sharedNode];
    if (!nd) continue;
    var np = lonlatToLocal(nd.lon, nd.lat);

    var prevCoord = e1.coordinates[e1.coordinates.length - 2];
    var prevPt = lonlatToLocal(prevCoord[0], prevCoord[1]);
    var intoX = np.x - prevPt.x,
      intoY = np.y - prevPt.y;
    var intoLen = Math.sqrt(intoX * intoX + intoY * intoY);
    if (intoLen < 0.01) continue;
    intoX /= intoLen;
    intoY /= intoLen;

    var c0 = e2.coordinates[0],
      cLast = e2.coordinates[e2.coordinates.length - 1];
    var d0 = Math.abs(c0[0] - nd.lon) + Math.abs(c0[1] - nd.lat);
    var dLast = Math.abs(cLast[0] - nd.lon) + Math.abs(cLast[1] - nd.lat);
    var nextCoord =
      d0 < dLast
        ? e2.coordinates[1]
        : e2.coordinates[e2.coordinates.length - 2];
    if (!nextCoord) continue;
    var nextPt = lonlatToLocal(nextCoord[0], nextCoord[1]);
    var outX = nextPt.x - np.x,
      outY = nextPt.y - np.y;
    var outLen = Math.sqrt(outX * outX + outY * outY);
    if (outLen < 0.01) continue;
    outX /= outLen;
    outY /= outLen;

    var bx = intoX + outX,
      by = intoY + outY;
    var bLen = Math.sqrt(bx * bx + by * by);
    if (bLen < 0.01) continue;
    bx /= bLen;
    by /= bLen;

    var tipLL = localToLonLat(np.x + bx * ARROW_LEN, np.y + by * ARROW_LEN);
    var ang = 2.44;
    var lx = bx * Math.cos(ang) - by * Math.sin(ang);
    var ly = bx * Math.sin(ang) + by * Math.cos(ang);
    var rx = bx * Math.cos(-ang) - by * Math.sin(-ang);
    var ry = bx * Math.sin(-ang) + by * Math.cos(-ang);
    var wingLLL = localToLonLat(
      np.x + lx * ARROW_LEN * 1.3,
      np.y + ly * ARROW_LEN * 1.3,
    );
    var wingRLL = localToLonLat(
      np.x + rx * ARROW_LEN * 1.3,
      np.y + ry * ARROW_LEN * 1.3,
    );

    entities.push(
      viewer.entities.add({
        polygon: {
          hierarchy: new Cesium.PolygonHierarchy([
            Cesium.Cartesian3.fromDegrees(tipLL.lon, tipLL.lat, H + 0.5),
            Cesium.Cartesian3.fromDegrees(wingLLL.lon, wingLLL.lat, H + 0.5),
            Cesium.Cartesian3.fromDegrees(wingRLL.lon, wingRLL.lat, H + 0.5),
          ]),
          perPositionHeight: true,
          material: cesiumColor.withAlpha(0.9),
        },
      }),
    );
  }

  return entities;
}

function calcRoute() {
  var startId = navState.start;
  var endId = navState.end;
  if (!startId || !endId) {
    alert("请设置起点和终点");
    return;
  }

  var mode = "shortest";
  var activeBtn = document.querySelector(".mode-circle-btn.active[data-mode]");
  if (activeBtn && activeBtn.dataset.mode !== "ai")
    mode = activeBtn.dataset.mode;

  if (mode === "flood") {
    var hasFlood = graphEdges.some(function (e) {
      return e._floodDepth !== undefined;
    });
    if (!hasFlood) {
      alert('请先执行积水分析（切换到积水面板并点击"执行分析"）');
      return;
    }
  }

  navCandidatePaths.forEach(function (c) {
    c.entities.forEach(function (e) {
      viewer.entities.remove(e);
    });
  });
  navCandidatePaths = [];

  if (mode === "nsga") {
    calcRouteNSGA(startId, endId);
    return;
  }

  var pathColors = {
    shortest: "#38bdf8",
    shadiest: "#c4b5fd",
    coolest: "#a78bfa",
    flood: "#64B4FF",
  };
  var dimColor = "rgba(125,211,252,0.25)";

  setEdgeCosts(mode);
  var topPaths = findTop2Paths(startId, endId);
  graphEdges.forEach(function (edge) {
    delete edge.dynamicCost;
  });

  if (topPaths.length === 0) {
    alert("未找到可达路径");
    return;
  }

  for (var pi = topPaths.length - 1; pi >= 0; pi--) {
    var isBest = pi === 0;
    var color = isBest ? pathColors[mode] : dimColor;
    var width = isBest ? 7 : 3;
    var ents = drawPath(topPaths[pi].path.edges, color, width);
    navCandidatePaths.push({
      entities: ents,
      edges: topPaths[pi].path.edges,
      stats: topPaths[pi].stats,
      modeColor: pathColors[mode],
      isBest: isBest,
    });
  }

  navSelectedIdx = 0;

  var slotsDiv = document.getElementById("pathSlots");
  slotsDiv.innerHTML = "";

  topPaths.forEach(function (p, idx) {
    var isBest = idx === 0;
    var s = p.stats;
    var tag = isBest ? "推荐" : "备选";

    var slot = document.createElement("div");
    slot.style.cssText =
      "margin:4px 0;padding:5px 6px;border-radius:4px;border:1px solid " +
      (isBest ? "rgba(56,189,248,0.35)" : "rgba(125,211,252,0.1)") +
      ";background:" +
      (isBest ? "rgba(56,189,248,0.08)" : "rgba(255,255,255,0.03)") +
      ";";

    var label = document.createElement("label");
    label.style.cssText =
      "display:flex;align-items:center;gap:4px;cursor:pointer;font-size:11px;color:#e2e8f0;";

    var radio = document.createElement("input");
    radio.type = "radio";
    radio.name = "pathChoice";
    radio.value = idx;
    radio.checked = isBest;
    radio.style.accentColor = pathColors[mode];
    radio.addEventListener("change", function () {
      switchPathDisplay(parseInt(this.value));
    });

    var text = document.createElement("span");
    var shadeStr = (s.avgShade * 100).toFixed(0);
    var windStr = s.avgWind.toFixed(1);
    var floodStr = s.maxFlood > 0 ? (s.avgFlood * 100).toFixed(1) : "0";
    var info =
      s.length.toFixed(0) +
      "m &nbsp; 遮荫" +
      shadeStr +
      "% &nbsp; 风速" +
      windStr +
      "m/s";
    if (mode === "flood") info += " &nbsp; 积水" + floodStr + "cm";
    text.innerHTML =
      '<b style="color:' +
      (isBest ? pathColors[mode] : "#94a3b8") +
      ';">' +
      tag +
      "</b> " +
      info;

    label.appendChild(radio);
    label.appendChild(text);
    slot.appendChild(label);
    slotsDiv.appendChild(slot);
  });

  appendConfirmButton(slotsDiv);
  document.getElementById("pathResult").style.display = "block";
}

function resetAllVisualization() {
  // Reset navigation state
  resetNavigation();
  document.getElementById("navPanel").classList.remove("active-nav");
  document.getElementById("btnStartNav").textContent = "启动导航";

  // Reset shadow analysis
  if (typeof currentShadowRatios !== "undefined") currentShadowRatios = null;
  if (typeof heatmapVisible !== "undefined" && heatmapVisible) {
    if (typeof toggleHeatmap === "function") toggleHeatmap();
  }
  if (typeof resetEdgeColors === "function") resetEdgeColors();

  // Reset flood
  if (typeof floodVisible !== "undefined") {
    floodVisible = false;
    if (typeof currentFloodDepths !== "undefined") currentFloodDepths = null;
    if (typeof updateFloodColors === "function") {
      graphEdges.forEach(function (e) {
        delete e._floodDepth;
      });
    }
  }

  // Reset wind
  if (typeof windVisible !== "undefined" && windVisible) {
    if (typeof clearWindField === "function") clearWindField();
    windVisible = false;
    graphEdges.forEach(function (e) {
      delete e._windSpeed;
      delete e._windDensity;
    });
  }

  // Reset UI elements
  var btnHeatmap = document.getElementById("btnHeatmap");
  if (btnHeatmap) btnHeatmap.disabled = true;
  var floodStatus = document.getElementById("floodStatus");
  if (floodStatus) floodStatus.textContent = "";
  var windStatus = document.getElementById("windStatus");
  if (windStatus) windStatus.textContent = "";
  var analyzeStatus = document.getElementById("analyzeStatus");
  if (analyzeStatus) analyzeStatus.textContent = "";

  // Reset buttons text
  var btnFlood = document.getElementById("btnFlood");
  if (btnFlood) {
    btnFlood.textContent = "执行分析";
    btnFlood.disabled = false;
  }
  var btnWind = document.getElementById("btnWind");
  if (btnWind) {
    btnWind.textContent = "模拟风场";
    btnWind.disabled = false;
  }

  // Redraw gauges
  if (window._redrawFloodCharts) window._redrawFloodCharts();
  if (window._redrawWindCharts) window._redrawWindCharts();
}

function resetNavigation() {
  navState.start = null;
  navState.end = null;
  navState.active = false;
  navState.pathEntities.forEach(function (e) {
    viewer.entities.remove(e);
  });
  navState.pathEntities = [];
  navCandidatePaths.forEach(function (c) {
    c.entities.forEach(function (e) {
      viewer.entities.remove(e);
    });
  });
  navCandidatePaths = [];
  clearAiTargetMarkers();
  aiPendingData = null;
  navSelectedIdx = 0;
  if (navState.startMarker) {
    viewer.entities.remove(navState.startMarker);
    navState.startMarker = null;
  }
  if (navState.endMarker) {
    viewer.entities.remove(navState.endMarker);
    navState.endMarker = null;
  }
  navState.startBldEntities.forEach(function (e) {
    viewer.entities.remove(e);
  });
  navState.startBldEntities = [];
  navState.endBldEntities.forEach(function (e) {
    viewer.entities.remove(e);
  });
  navState.endBldEntities = [];

  document.getElementById("navStartClick").textContent = "点击地图";
  document.getElementById("navStartClick").style.color = "#607d8b";
  document.getElementById("navEndClick").textContent = "点击地图";
  document.getElementById("navEndClick").style.color = "#607d8b";
  document.getElementById("navStartSel").selectedIndex = 0;
  document.getElementById("navEndSel").selectedIndex = 0;
  document.getElementById("pathResult").style.display = "none";
}

// ========== AI 智能导航 ==========

function clearAiTargetMarkers() {
  aiTargetMarkers.forEach(function (e) {
    viewer.entities.remove(e);
  });
  aiTargetMarkers = [];
}

function addAiTargetMarker(buildingName, label, color, index) {
  var bld = buildingNameMap[buildingName];
  if (!bld) return null;
  var cx = 0,
    cy = 0,
    count = 0;
  bld.parts.forEach(function (part) {
    part.forEach(function (pt) {
      cx += pt.x;
      cy += pt.y;
      count++;
    });
  });
  if (count === 0) return null;
  cx /= count;
  cy /= count;
  var ll = localToLonLat(cx, cy);
  var entity = viewer.entities.add({
    position: Cesium.Cartesian3.fromDegrees(ll.lon, ll.lat, 100),
    point: {
      pixelSize: 14,
      color: Cesium.Color.fromCssColorString(color),
      outlineColor: Cesium.Color.WHITE,
      outlineWidth: 2,
      disableDepthTestDistance: Number.POSITIVE_INFINITY,
    },
    label: {
      text: label,
      font: "12px Microsoft YaHei",
      fillColor: Cesium.Color.fromCssColorString(color),
      style: Cesium.LabelStyle.FILL_AND_OUTLINE,
      outlineWidth: 2,
      outlineColor: Cesium.Color.BLACK.withAlpha(0.7),
      verticalOrigin: Cesium.VerticalOrigin.BOTTOM,
      pixelOffset: new Cesium.Cartesian2(0, -18),
      disableDepthTestDistance: Number.POSITIVE_INFINITY,
    },
  });
  aiTargetMarkers.push(entity);
  return entity;
}

function resolveBuildingName(input) {
  if (!input) return null;
  if (buildingNameMap[input]) return input;
  var found = null;
  Object.keys(buildingNameMap).forEach(function (name) {
    if (!found && (name.indexOf(input) >= 0 || input.indexOf(name) >= 0))
      found = name;
  });
  return found;
}

async function handleAiChat() {
  var input = document.getElementById("aiChatInput");
  var text = input.value.trim();
  if (!text) return;

  var slotsDiv = document.getElementById("pathSlots");
  document.getElementById("pathResult").style.display = "block";
  slotsDiv.innerHTML =
    '<div style="font-size:11px;color:#38bdf8;padding:2px 0;">AI 正在思考...</div>';

  var btnAi = document.getElementById("btnAiChat");
  btnAi.disabled = true;
  btnAi.innerHTML = "<span>分析...</span>";

  try {
    aiChatHistory.push({ role: "user", content: text });
    var messages = [{ role: "system", content: AI_SYSTEM_PROMPT }].concat(
      aiChatHistory.slice(-6),
    );

    var response = await fetch(
      "https://open.bigmodel.cn/api/paas/v4/chat/completions",
      {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: "Bearer " + ZHIPU_API_KEY,
        },
        body: JSON.stringify({
          model: "glm-4-flash",
          messages: messages,
          temperature: 0.3,
          max_tokens: 500,
        }),
      },
    );

    if (!response.ok) {
      var errBody = await response.text();
      throw new Error(
        "API 错误 " + response.status + ": " + errBody.substring(0, 200),
      );
    }

    var data = await response.json();
    var content = data.choices[0].message.content.trim();
    aiChatHistory.push({ role: "assistant", content: content });

    var jsonMatch = content.match(/\{[\s\S]*\}/);
    if (!jsonMatch) throw new Error("AI 未返回 JSON");
    var aiResult = JSON.parse(jsonMatch[0]);

    if (!aiResult.destinations || aiResult.destinations.length === 0) {
      throw new Error("AI 未返回目的地");
    }

    var ws = aiResult.weights || [0.34, 0.33, 0.33];
    var wsum = ws[0] + ws[1] + ws[2];
    if (wsum > 0) {
      ws[0] /= wsum;
      ws[1] /= wsum;
      ws[2] /= wsum;
    } else {
      ws = [0.34, 0.33, 0.33];
    }

    var startResolved = !!navState.start;

    if (!startResolved) {
      if (aiResult.start) {
        var startBldName = resolveBuildingName(aiResult.start);
        if (startBldName) {
          var startNodes = findNearestNodesToBuilding(
            buildingNameMap[startBldName],
            1,
          );
          if (startNodes.length > 0) {
            setNavStart(startNodes[0].nodeId);
            startResolved = true;
          }
        }
      }
      if (
        !startResolved &&
        aiResult.start_candidates &&
        aiResult.start_candidates.length > 0
      ) {
        var validStarts = aiResult.start_candidates.filter(function (n) {
          return resolveBuildingName(n);
        });
        if (validStarts.length === 1) {
          var sn = findNearestNodesToBuilding(
            buildingNameMap[resolveBuildingName(validStarts[0])],
            1,
          );
          if (sn.length > 0) {
            setNavStart(sn[0].nodeId);
            startResolved = true;
          }
        }
      }
    }

    aiResult.destinations.forEach(function (d) {
      if (buildingNameMap[d.name]) return;
      Object.keys(buildingNameMap).forEach(function (bname) {
        if (
          !buildingNameMap[d.name] &&
          (bname.indexOf(d.name) >= 0 || d.name.indexOf(bname) >= 0)
        ) {
          d.name = bname;
        }
      });
    });
    var dests = aiResult.destinations.filter(function (d) {
      return buildingNameMap[d.name];
    });
    if (dests.length === 0) throw new Error("AI 推荐的目的地不在校园建筑中");

    clearAiTargetMarkers();
    aiPendingData = {
      ws: ws,
      aiResult: aiResult,
      startResolved: startResolved,
    };

    slotsDiv.innerHTML = "";
    var summaryHtml = "";

    if (
      !startResolved &&
      aiResult.start_candidates &&
      aiResult.start_candidates.length >= 1
    ) {
      var resolvedCandidates = aiResult.start_candidates
        .map(function (n) {
          return resolveBuildingName(n);
        })
        .filter(function (n) {
          return n;
        });
      var uniqueCandidates = [];
      var seenSet = {};
      resolvedCandidates.forEach(function (n) {
        if (!seenSet[n]) {
          seenSet[n] = true;
          uniqueCandidates.push(n);
        }
      });

      if (uniqueCandidates.length === 1) {
        var autoSn = findNearestNodesToBuilding(
          buildingNameMap[uniqueCandidates[0]],
          1,
        );
        if (autoSn.length > 0) {
          setNavStart(autoSn[0].nodeId);
          startResolved = true;
          aiPendingData.startResolved = true;
        }
      } else if (uniqueCandidates.length > 1) {
        var startDiv = document.createElement("div");
        startDiv.style.cssText =
          "margin-bottom:6px;padding:5px;border-radius:4px;border:1px solid rgba(196,181,253,0.3);background:rgba(196,181,253,0.06);";
        startDiv.innerHTML =
          '<div style="font-size:11px;color:#c4b5fd;margin-bottom:4px;"><b>你当前可能在</b>（请选择起点）</div>';
        uniqueCandidates.forEach(function (sName) {
          var sbtn = document.createElement("button");
          sbtn.style.cssText =
            "display:inline-block;margin:2px 4px 2px 0;padding:3px 8px;border-radius:3px;border:1px solid rgba(196,181,253,0.4);background:rgba(196,181,253,0.1);color:#c4b5fd;cursor:pointer;font-size:11px;font-family:Microsoft YaHei;";
          sbtn.textContent = sName;
          sbtn.addEventListener("click", function () {
            var sn = findNearestNodesToBuilding(buildingNameMap[sName], 1);
            if (sn.length > 0) {
              setNavStart(sn[0].nodeId);
              startDiv.style.display = "none";
              aiPendingData.startResolved = true;
              checkAiReady();
            }
          });
          startDiv.appendChild(sbtn);
        });
        slotsDiv.appendChild(startDiv);
      }
    }
    if (!startResolved && !navState.start) {
      summaryHtml +=
        '<div style="font-size:11px;color:#7dd3fc;margin-bottom:4px;">请先设置起点（点击地图或选择建筑），AI 已为你推荐目的地</div>';
    }

    if (aiResult.summary) {
      summaryHtml +=
        '<div style="font-size:11px;color:#a78bfa;margin-bottom:6px;font-weight:600;">AI 分析</div>' +
        '<div style="font-size:11px;color:var(--text-primary);line-height:1.6;margin-bottom:6px;padding:5px;border-radius:4px;border:1px solid rgba(167,139,250,0.2);background:rgba(167,139,250,0.06);">' +
        aiResult.summary +
        "</div>";
    }

    var colors = ["#38bdf8", "#c4b5fd", "#a78bfa"];
    var labels = ["距离", "暴晒", "凉爽"];
    summaryHtml +=
      '<div style="display:flex;height:6px;border-radius:3px;overflow:hidden;margin:3px 0;">';
    for (var wi = 0; wi < 3; wi++)
      summaryHtml +=
        '<div style="background:' +
        colors[wi] +
        ";width:" +
        ws[wi] * 100 +
        '%;"></div>';
    summaryHtml +=
      '</div><div style="font-size:10px;color:#94a3b8;display:flex;justify-content:space-between;">';
    for (var li = 0; li < 3; li++)
      summaryHtml +=
        '<span style="color:' +
        colors[li] +
        ';">' +
        labels[li] +
        " " +
        (ws[li] * 100).toFixed(0) +
        "%</span>";
    summaryHtml += "</div>";

    var destColors = ["#38bdf8", "#c4b5fd", "#a78bfa", "#7dd3fc"];
    var destsDiv = document.createElement("div");
    destsDiv.innerHTML =
      '<div style="font-size:11px;color:#38bdf8;margin:6px 0 4px;"><b>推荐目的地</b></div>';

    dests.forEach(function (dest, idx) {
      var markerLabel = String.fromCharCode(65 + idx);
      addAiTargetMarker(
        dest.name,
        markerLabel + ". " + dest.name,
        destColors[idx % destColors.length],
      );

      var destSlot = document.createElement("div");
      destSlot.style.cssText =
        "margin:3px 0;padding:5px;border-radius:4px;border:1px solid " +
        (idx === 0 ? "rgba(56,189,248,0.35)" : "rgba(125,211,252,0.1)") +
        ";background:" +
        (idx === 0 ? "rgba(56,189,248,0.08)" : "rgba(255,255,255,0.03)") +
        ";";

      var btn = document.createElement("button");
      btn.style.cssText =
        "width:100%;text-align:left;background:none;border:none;cursor:pointer;padding:0;font-family:Microsoft YaHei;";
      btn.innerHTML =
        '<div style="font-size:12px;color:' +
        destColors[idx % destColors.length] +
        ';"><b>' +
        markerLabel +
        ".</b> " +
        dest.name +
        (idx === 0
          ? ' <span style="font-size:10px;color:#7dd3fc;">★ 推荐</span>'
          : "") +
        "</div>" +
        '<div style="font-size:10px;color:#94a3b8;margin-top:2px;line-height:1.4;">' +
        dest.reason +
        "</div>";

      btn.addEventListener("click", function () {
        var endNodes = findNearestNodesToBuilding(
          buildingNameMap[dest.name],
          1,
        );
        if (endNodes.length > 0) setNavEnd(endNodes[0].nodeId);
        checkAiReady();
      });

      destSlot.appendChild(btn);
      destsDiv.appendChild(destSlot);
    });

    slotsDiv.innerHTML = summaryHtml;
    slotsDiv.appendChild(destsDiv);

    if (dests.length === 1 && (startResolved || navState.start)) {
      var autoEndNodes = findNearestNodesToBuilding(
        buildingNameMap[dests[0].name],
        1,
      );
      if (autoEndNodes.length > 0) setNavEnd(autoEndNodes[0].nodeId);
      computeAiPath(ws, dests[0], aiResult);
    }
  } catch (e) {
    console.error("[AI] 错误:", e);
    slotsDiv.innerHTML =
      '<div style="font-size:11px;color:#ff6b6b;">AI 分析失败: ' +
      e.message +
      "</div>";
    document.getElementById("pathResult").style.display = "block";
  }

  btnAi.disabled = false;
  btnAi.innerHTML =
    '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2a10 10 0 0110 10c0 5.52-4.48 10-10 10S2 17.52 2 12 6.48 2 12 2z"/><path d="M8 14s1.5 2 4 2 4-2 4-2"/><circle cx="9" cy="9" r="1" fill="currentColor"/><circle cx="15" cy="9" r="1" fill="currentColor"/></svg><span>AI</span>';
}

function checkAiReady() {
  if (!aiPendingData) return;
  if (!navState.start || !navState.end) return;
  var endNode = nodeMap[navState.end];
  var selectedDest = null;
  if (aiPendingData.aiResult.destinations) {
    aiPendingData.aiResult.destinations.forEach(function (d) {
      if (buildingNameMap[d.name]) {
        var nodes = findNearestNodesToBuilding(buildingNameMap[d.name], 1);
        if (nodes.length > 0 && nodes[0].nodeId === navState.end)
          selectedDest = d;
      }
    });
  }
  computeAiPath(
    aiPendingData.ws,
    selectedDest || { name: "用户选择", reason: "" },
    aiPendingData.aiResult,
  );
}

function computeAiPath(ws, dest, aiResult) {
  if (!navState.start || !navState.end) return;

  navCandidatePaths.forEach(function (c) {
    c.entities.forEach(function (e) {
      viewer.entities.remove(e);
    });
  });
  navCandidatePaths = [];

  setEdgeCostsWeighted(ws[0], ws[1], ws[2]);
  var pathResult = dijkstra(navState.start, navState.end);
  graphEdges.forEach(function (edge) {
    delete edge.dynamicCost;
  });

  if (!pathResult) {
    document.getElementById("pathSlots").innerHTML +=
      '<div style="font-size:11px;color:#ff6b6b;margin-top:6px;">未找到可达路径</div>';
    return;
  }

  var s = pathStats(pathResult.edges);
  var ents = drawPath(pathResult.edges, "#a78bfa", 8);
  navCandidatePaths.push({
    entities: ents,
    edges: pathResult.edges,
    stats: s,
    modeColor: "#a78bfa",
    isBest: true,
  });
  navSelectedIdx = 0;

  var slotsDiv = document.getElementById("pathSlots");
  slotsDiv.innerHTML = "";

  var shadeStr = currentShadowRatios ? (s.avgShade * 100).toFixed(0) : "--";
  var windStr = s.avgWind > 0 ? s.avgWind.toFixed(1) : "--";

  var pathInfo = document.createElement("div");
  pathInfo.style.cssText =
    "padding:6px;border-radius:4px;border:1px solid rgba(56,189,248,0.3);background:rgba(56,189,248,0.06);margin-top:6px;";
  pathInfo.innerHTML =
    '<div style="font-size:11px;color:#a78bfa;"><b>AI 推荐路径</b></div>' +
    '<div style="font-size:11px;color:#e2e8f0;margin-top:3px;">目的地: <b style="color:#38bdf8;">' +
    dest.name +
    "</b> → " +
    s.length.toFixed(0) +
    "m</div>" +
    (dest.reason
      ? '<div style="font-size:10px;color:#94a3b8;margin-top:2px;line-height:1.4;">' +
        dest.reason +
        "</div>"
      : "") +
    '<div style="font-size:10px;color:#94a3b8;margin-top:3px;">遮荫 ' +
    shadeStr +
    "% · 风速 " +
    windStr +
    "m/s</div>";
  slotsDiv.appendChild(pathInfo);
  appendConfirmButton(slotsDiv);
  document.getElementById("pathResult").style.display = "block";
}
