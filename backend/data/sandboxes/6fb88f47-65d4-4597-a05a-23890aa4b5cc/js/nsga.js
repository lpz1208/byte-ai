/**
 * nsga.js - NSGA-II 多目标路径优化模块
 * 包含：加权代价计算、候选路径生成、非支配排序、
 *       Pareto 前沿提取、多目标路径 UI
 * 依赖：config.js, coordinate.js, cesium-init.js, shadow.js, navigation.js
 */

function setEdgeCostsWeighted(w1, w2, w3) {
  graphEdges.forEach(function (edge) {
    var cost = w1 * edge.length;
    if (currentShadowRatios && currentShadowRatios[edge.id] !== undefined) {
      cost += w2 * edge.length * 3.0 * (1 - currentShadowRatios[edge.id]);
    }
    if (edge._windSpeed !== undefined) {
      cost += w3 * edge.length * (2.0 / Math.max(edge._windSpeed, 0.1) + 1.5 *
        (currentShadowRatios && currentShadowRatios[edge.id] !== undefined ? (1 - currentShadowRatios[edge.id]) : 0));
    }
    if (edge._floodDepth !== undefined && edge._floodDepth > 0) {
      cost += edge.length * Math.min(edge._floodDepth * 50, 100);
    }
    edge.dynamicCost = cost;
  });
}

function generateCandidatePaths(startId, endId) {
  var weightCombos = [
    [1, 0, 0], [0, 1, 0], [0, 0, 1],
    [0.5, 0.5, 0], [0.5, 0, 0.5], [0, 0.5, 0.5],
    [0.33, 0.33, 0.33],
    [0.6, 0.2, 0.2], [0.2, 0.6, 0.2], [0.2, 0.2, 0.6],
    [0.7, 0.3, 0], [0.7, 0, 0.3], [0, 0.7, 0.3],
    [0.3, 0.7, 0], [0.3, 0, 0.7], [0, 0.3, 0.7],
    [0.8, 0.1, 0.1], [0.1, 0.8, 0.1], [0.1, 0.1, 0.8],
    [0.4, 0.4, 0.2], [0.4, 0.2, 0.4], [0.2, 0.4, 0.4],
    [0.9, 0.05, 0.05], [0.05, 0.9, 0.05], [0.05, 0.05, 0.9]
  ];

  var seen = {};
  var candidates = [];

  function addPath(result) {
    if (!result) return;
    var key = result.edges.join(',');
    if (seen[key]) return;
    seen[key] = true;
    candidates.push(result);
  }

  weightCombos.forEach(function (w) {
    setEdgeCostsWeighted(w[0], w[1], w[2]);
    addPath(dijkstra(startId, endId));
  });

  var topPaths = candidates.slice(0, 5);
  topPaths.forEach(function (p) {
    for (var ei = 0; ei < p.edges.length; ei++) {
      var blockedEid = p.edges[ei];
      var orig = edgeMap[blockedEid].dynamicCost;
      edgeMap[blockedEid].dynamicCost = 1e12;
      addPath(dijkstra(startId, endId));
      edgeMap[blockedEid].dynamicCost = orig;
    }
  });

  graphEdges.forEach(function (edge) { delete edge.dynamicCost; });

  var evaluated = candidates.map(function (p) {
    var s = pathStats(p.edges);
    return { path: p, objectives: [s.length, 1 - s.avgShade, 1 / Math.max(s.avgWind, 0.01)], stats: s };
  });

  return evaluated;
}

function allEqual(a, b) {
  for (var i = 0; i < a.length; i++) if (Math.abs(a[i] - b[i]) > 1e-10) return false;
  return true;
}

function nonDominatedSort(population) {
  var n = population.length;
  var domCount = new Array(n).fill(0);
  var domSet = [];
  for (var i = 0; i < n; i++) domSet.push([]);
  var rank = new Array(n).fill(0);

  for (var i = 0; i < n; i++) {
    for (var j = i + 1; j < n; j++) {
      var oi = population[i].objectives;
      var oj = population[j].objectives;
      var iDomJ = true, jDomI = true;
      for (var k = 0; k < oi.length; k++) {
        if (oi[k] > oj[k]) iDomJ = false;
        if (oj[k] > oi[k]) jDomI = false;
      }
      if (iDomJ && !allEqual(oi, oj)) { domSet[i].push(j); domCount[j]++; }
      if (jDomI && !allEqual(oi, oj)) { domSet[j].push(i); domCount[i]++; }
    }
  }

  var fronts = [[]];
  for (var i = 0; i < n; i++) {
    if (domCount[i] === 0) { rank[i] = 0; fronts[0].push(i); }
  }
  var fi = 0;
  while (fi < fronts.length && fronts[fi].length > 0) {
    var next = [];
    fronts[fi].forEach(function (i) {
      domSet[i].forEach(function (j) {
        domCount[j]--;
        if (domCount[j] === 0) { rank[j] = fi + 1; next.push(j); }
      });
    });
    if (next.length > 0) fronts.push(next);
    fi++;
  }

  for (var f = 0; f < fronts.length; f++) {
    if (fronts[f].length <= 2) {
      fronts[f].forEach(function (i) { population[i].crowding = Infinity; });
      continue;
    }
    var numObj = population[0].objectives.length;
    var cd = new Array(fronts[f].length).fill(0);
    for (var k = 0; k < numObj; k++) {
      var sorted = fronts[f].slice().sort(function (a, b) {
        return population[a].objectives[k] - population[b].objectives[k];
      });
      cd[sorted[0]] = Infinity;
      cd[sorted[sorted.length - 1]] = Infinity;
      var range = population[sorted[sorted.length - 1]].objectives[k] - population[sorted[0]].objectives[k];
      if (range < 1e-10) continue;
      for (var s = 1; s < sorted.length - 1; s++) {
        cd[sorted[s]] += (population[sorted[s + 1]].objectives[k] - population[sorted[s - 1]].objectives[k]) / range;
      }
    }
    fronts[f].forEach(function (idx, pos) { population[idx].crowding = cd[pos]; });
  }

  return { fronts: fronts, rank: rank };
}

function runMultiObjective(startId, endId) {
  var candidates = generateCandidatePaths(startId, endId);
  if (candidates.length === 0) return [];

  var result = nonDominatedSort(candidates);
  var paretoIdx = result.fronts[0] || [];
  paretoIdx.sort(function (a, b) { return (candidates[b].crowding || 0) - (candidates[a].crowding || 0); });

  return paretoIdx.map(function (idx) {
    var c = candidates[idx];
    return { path: c.path, stats: c.stats, objectives: c.objectives, crowding: c.crowding };
  });
}

function calcRouteNSGA(startId, endId) {
  var t0 = performance.now();
  document.getElementById('pathSlots').innerHTML =
    '<div style="font-size:11px;color:#1a73e8;padding:4px 0;">NSGA-II 正在生成候选路径...</div>';
  document.getElementById('pathResult').style.display = 'block';

  var paretoPaths = runMultiObjective(startId, endId);
  var elapsed = ((performance.now() - t0) / 1000).toFixed(2);

  if (paretoPaths.length === 0) {
    document.getElementById('pathSlots').innerHTML =
      '<div style="font-size:11px;color:#ff6b6b;">未找到可达路径</div>';
    return;
  }

  var showPaths = paretoPaths.slice(0, 8);

  for (var pi = showPaths.length - 1; pi >= 0; pi--) {
    var color = PARETO_COLORS[pi % PARETO_COLORS.length];
    var ents = drawPath(showPaths[pi].path.edges, color, 6);
    navCandidatePaths.push({
      entities: ents,
      edges: showPaths[pi].path.edges,
      stats: showPaths[pi].stats,
      objectives: showPaths[pi].objectives,
      modeColor: color,
      isBest: false
    });
  }

  navSelectedIdx = 0;

  var slotsDiv = document.getElementById('pathSlots');
  slotsDiv.innerHTML = '';

  var header = document.createElement('div');
  header.style.cssText = 'font-size:11px;color:#e67e00;margin-bottom:6px;border-bottom:1px solid rgba(255,215,0,0.3);padding-bottom:4px;';
  header.innerHTML = '<b>Pareto 前沿</b> (' + paretoPaths.length + ' 个非支配解, ' + elapsed + 's)';
  slotsDiv.appendChild(header);

  var legend = document.createElement('div');
  legend.style.cssText = 'font-size:10px;color:#607d8b;margin-bottom:6px;line-height:1.5;';
  legend.innerHTML = '三目标: <span style="color:#00BFFF">距离↓</span> · <span style="color:#4CAF50">暴晒↓</span> · <span style="color:#9C27B0">闷热↓</span><br>点击选择路径，数值越小越优';
  slotsDiv.appendChild(legend);

  showPaths.forEach(function (p, idx) {
    var color = PARETO_COLORS[idx % PARETO_COLORS.length];
    var s = p.stats;
    var obj = p.objectives;

    var maxLen = 0, maxExp = 0, maxHeat = 0;
    showPaths.forEach(function (sp) {
      if (sp.objectives[0] > maxLen) maxLen = sp.objectives[0];
      if (sp.objectives[1] > maxExp) maxExp = sp.objectives[1];
      if (sp.objectives[2] > maxHeat) maxHeat = sp.objectives[2];
    });
    maxLen = Math.max(maxLen, 1); maxExp = Math.max(maxExp, 0.01); maxHeat = Math.max(maxHeat, 0.01);

    var distScore = ((1 - obj[0] / maxLen) * 100).toFixed(0);
    var shadeScore = ((1 - obj[1] / maxExp) * 100).toFixed(0);
    var coolScore = ((1 - obj[2] / maxHeat) * 100).toFixed(0);

    var slot = document.createElement('div');
    slot.style.cssText = 'margin:3px 0;padding:4px 6px;border-radius:4px;border:1px solid rgba(0,0,0,0.08);background:rgba(0,0,0,0.02);';

    var label = document.createElement('label');
    label.style.cssText = 'display:flex;align-items:flex-start;gap:5px;cursor:pointer;font-size:11px;color:#2c3e50;';

    var radio = document.createElement('input');
    radio.type = 'radio';
    radio.name = 'pathChoice';
    radio.value = idx;
    radio.checked = idx === 0;
    radio.style.accentColor = color;
    radio.style.marginTop = '2px';
    radio.addEventListener('change', function () { switchPathDisplayNSGA(parseInt(this.value)); });

    var text = document.createElement('span');
    text.innerHTML =
      '<span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:' + color + ';vertical-align:middle;margin-right:3px;"></span>' +
      '<b style="color:' + color + ';">解' + (idx + 1) + '</b> ' +
      s.length.toFixed(0) + 'm' +
      '<br>' +
      '<span style="color:#607d8b;font-size:10px;">' +
      '  距离 <span style="color:#00BFFF">' + distScore + '</span>' +
      '  遮荫 <span style="color:#4CAF50">' + shadeScore + '</span>' +
      '  凉爽 <span style="color:#9C27B0">' + coolScore + '</span>' +
      '</span>';

    label.appendChild(radio);
    label.appendChild(text);
    slot.appendChild(label);
    slotsDiv.appendChild(slot);
  });

  if (typeof appendConfirmButton === 'function') appendConfirmButton(slotsDiv);

  switchPathDisplayNSGA(0);
}

function switchPathDisplayNSGA(selectedIdx) {
  navSelectedIdx = selectedIdx;
  navCandidatePaths.forEach(function (c, idx) {
    var isSelected = idx === selectedIdx;
    var color = isSelected ? c.modeColor : '#555555';
    var cc = Cesium.Color.fromCssColorString(color);
    c.entities.forEach(function (ent) {
      if (ent.polygon) {
        var hasOutline = !!ent.polygon.outline;
        if (hasOutline) {
          ent.polygon.material = cc.withAlpha(isSelected ? 0.35 : 0.06);
          ent.polygon.outlineColor = cc.withAlpha(isSelected ? 0.7 : 0.08);
        } else {
          ent.polygon.material = cc.withAlpha(isSelected ? 0.9 : 0.08);
        }
      }
      if (ent.polyline) {
        ent.polyline.material = new Cesium.PolylineGlowMaterialProperty({
          glowPower: isSelected ? 0.3 : 0.1,
          color: cc.withAlpha(isSelected ? 0.9 : 0.15)
        });
      }
    });
  });
}

function switchPathDisplay(selectedIdx) {
  navSelectedIdx = selectedIdx;
  navCandidatePaths.forEach(function (c, idx) {
    var isSelected = idx === selectedIdx;
    var color = isSelected ? c.modeColor : '#888888';
    var cc = Cesium.Color.fromCssColorString(color);
    c.entities.forEach(function (ent) {
      if (ent.polygon) {
        var hasOutline = !!ent.polygon.outline;
        if (hasOutline) {
          ent.polygon.material = cc.withAlpha(isSelected ? 0.35 : 0.06);
          ent.polygon.outlineColor = cc.withAlpha(isSelected ? 0.7 : 0.08);
        } else {
          ent.polygon.material = cc.withAlpha(isSelected ? 0.9 : 0.08);
        }
      }
      if (ent.polyline) {
        ent.polyline.material = new Cesium.PolylineGlowMaterialProperty({
          glowPower: 0.25,
          color: cc.withAlpha(isSelected ? 0.9 : 0.15)
        });
      }
    });
  });
}
