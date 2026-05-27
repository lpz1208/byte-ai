"""
将 GeoJSON 路网数据转换为图结构 (GraphNode / GraphEdge)
输出为 JavaScript 文件，供 Cesium 前端直接引用

策略：
  1. 每个 GeoJSON 坐标点都创建为节点（2m 内自动合并）
  2. 相邻坐标点之间创建边（保留原始折线几何）
  3. 这样不同 Feature 的交叉处自然合并为同一节点
  4. 最后检查连通性，必要时桥接剩余断连分量
"""

import json
import math
import os
from collections import deque

# ---------- 配置 ----------
INPUT_FILE = "未来城路网.geojson"
OUTPUT_FILE = "roadGraph.js"
MERGE_RADIUS_M = 2.0
BRIDGE_MAX_M = 120.0


def haversine(lon1, lat1, lon2, lat2):
    R = 6371000
    p1, p2 = math.radians(lat1), math.radians(lat2)
    dp = math.radians(lat2 - lat1)
    dl = math.radians(lon2 - lon1)
    a = math.sin(dp / 2) ** 2 + math.cos(p1) * math.cos(p2) * math.sin(dl / 2) ** 2
    return 2 * R * math.atan2(math.sqrt(a), math.sqrt(1 - a))


class SpatialIndex:
    def __init__(self, cell_size_m=5.0):
        self.cell_size_m = cell_size_m
        self.grid = {}

    def _cell(self, lon, lat):
        deg = self.cell_size_m / 111000.0
        return (int(math.floor(lon / deg)), int(math.floor(lat / deg)))

    def insert(self, lon, lat, node_id):
        self.grid.setdefault(self._cell(lon, lat), []).append((lon, lat, node_id))

    def query_nearest(self, lon, lat, radius_m):
        deg = self.cell_size_m / 111000.0
        cx, cy = self._cell(lon, lat)
        best_id, best_d = None, radius_m
        for dx in (-1, 0, 1):
            for dy in (-1, 0, 1):
                for (lo, la, nid) in self.grid.get((cx + dx, cy + dy), []):
                    d = haversine(lon, lat, lo, la)
                    if d < best_d:
                        best_id, best_d = nid, d
        return best_id, best_d


def build_graph(geojson_path):
    with open(geojson_path, "r", encoding="utf-8") as f:
        data = json.load(f)

    # --- 收集所有线段 ---
    all_segments = []
    for feature in data["features"]:
        geom = feature["geometry"]
        if geom["type"] == "LineString":
            all_segments.append(geom["coordinates"])
        elif geom["type"] == "MultiLineString":
            all_segments.extend(geom["coordinates"])

    # --- 节点管理 ---
    nodes = {}
    idx = SpatialIndex(cell_size_m=MERGE_RADIUS_M * 2)
    nid_counter = 0
    eid_counter = 0
    edges = []

    def get_or_create(coord):
        nonlocal nid_counter
        lon, lat = round(coord[0], 7), round(coord[1], 7)
        existing, dist = idx.query_nearest(lon, lat, MERGE_RADIUS_M)
        if existing is not None:
            return existing
        nid = f"n{nid_counter}"
        nid_counter += 1
        node = {"id": nid, "lon": lon, "lat": lat, "connectedEdges": []}
        nodes[nid] = node
        idx.insert(lon, lat, nid)
        return nid

    # --- 为每条线段的每对相邻坐标创建边 ---
    for seg_coords in all_segments:
        if len(seg_coords) < 2:
            continue

        # 将每个坐标映射到节点
        node_ids = [get_or_create(c) for c in seg_coords]

        # 去除连续重复节点（由合并引起）
        deduped = [node_ids[0]]
        for nid in node_ids[1:]:
            if nid != deduped[-1]:
                deduped.append(nid)

        if len(deduped) < 2:
            continue

        # 在原始坐标中找到每对节点对应的坐标段，保留折线几何
        node_idx = 0
        for i in range(len(deduped) - 1):
            from_id = deduped[i]
            to_id = deduped[i + 1]

            # 收集这一小段对应的所有原始坐标
            # 从 node_ids 中找到 from_id 和 to_id 对应的起止索引
            start_j = None
            end_j = None
            for j in range(len(node_ids)):
                if node_ids[j] == from_id and start_j is None:
                    start_j = j
                if node_ids[j] == to_id:
                    end_j = j

            if start_j is None or end_j is None:
                continue

            sub_coords = seg_coords[start_j:end_j + 1]
            length = sum(
                haversine(sub_coords[k][0], sub_coords[k][1],
                          sub_coords[k + 1][0], sub_coords[k + 1][1])
                for k in range(len(sub_coords) - 1)
            )
            if length < 0.01:
                continue

            eid = f"e{eid_counter}"
            eid_counter += 1
            edge = {
                "id": eid,
                "from": from_id,
                "to": to_id,
                "coordinates": [[round(c[0], 7), round(c[1], 7)] for c in sub_coords],
                "length": round(length, 2),
            }
            edges.append(edge)
            nodes[from_id]["connectedEdges"].append(eid)
            nodes[to_id]["connectedEdges"].append(eid)

    print(f"初始构建: {len(nodes)} 节点, {len(edges)} 边")

    # --- 连通性检查 & 桥接 ---
    def find_components():
        adj = {nid: set() for nid in nodes}
        for e in edges:
            adj[e["from"]].add(e["to"])
            adj[e["to"]].add(e["from"])
        visited = set()
        comps = []
        for nid in nodes:
            if nid in visited:
                continue
            comp = []
            q = deque([nid])
            visited.add(nid)
            while q:
                u = q.popleft()
                comp.append(u)
                for v in adj[u]:
                    if v not in visited:
                        visited.add(v)
                        q.append(v)
            comps.append(comp)
        return comps

    comps = find_components()
    print(f"连通分量: {len(comps)}")

    if len(comps) > 1:
        comps.sort(key=len, reverse=True)
        main_ids = set(comps[0])
        # 建立主网络空间索引
        main_idx = SpatialIndex(cell_size_m=BRIDGE_MAX_M)
        for nid in main_ids:
            n = nodes[nid]
            main_idx.insert(n["lon"], n["lat"], nid)

        bridge_count = 0
        for comp in comps[1:]:
            best_d = float("inf")
            best_src = best_dst = None
            for nid in comp:
                n = nodes[nid]
                nearby, d = main_idx.query_nearest(n["lon"], n["lat"], BRIDGE_MAX_M)
                if nearby is not None and d < best_d:
                    best_d = d
                    best_src, best_dst = nid, nearby

            if best_src and best_d <= BRIDGE_MAX_M:
                sn, dn = nodes[best_src], nodes[best_dst]
                eid = f"e{eid_counter}"
                eid_counter += 1
                bridge = {
                    "id": eid,
                    "from": best_src,
                    "to": best_dst,
                    "coordinates": [[sn["lon"], sn["lat"]], [dn["lon"], dn["lat"]]],
                    "length": round(best_d, 2),
                    "bridge": True,
                }
                edges.append(bridge)
                sn["connectedEdges"].append(eid)
                dn["connectedEdges"].append(eid)
                main_ids.update(comp)
                for nid2 in comp:
                    n2 = nodes[nid2]
                    main_idx.insert(n2["lon"], n2["lat"], nid2)
                bridge_count += 1
                print(f"  bridge: {best_src} <-> {best_dst}, {best_d:.1f}m")
            else:
                print(f"  warning: gap {best_d:.1f}m > {BRIDGE_MAX_M}m, skipped")

        print(f"bridged: {bridge_count}")

    comps = find_components()
    print(f"final components: {len(comps)}")

    nodes_list = sorted(nodes.values(), key=lambda n: int(n["id"][1:]))
    edges_list = sorted(edges, key=lambda e: int(e["id"][1:]))
    return nodes_list, edges_list


def write_js(nodes, edges, output_path):
    nodes_json = json.dumps(nodes, ensure_ascii=False, indent=2)
    edges_json = json.dumps(edges, ensure_ascii=False, indent=2)

    JS_TEMPLATE = """// ============================================================
// 未来城校园路网图结构 — 自动生成，请勿手动编辑
// 生成脚本: geojson_to_graph.py
// ============================================================

const graphNodes = __NODES__;

const graphEdges = __EDGES__;

const nodeMap = Object.fromEntries(graphNodes.map(n => [n.id, n]));
const edgeMap = Object.fromEntries(graphEdges.map(e => [e.id, e]));

function getNeighbors(nodeId) {
    const node = nodeMap[nodeId];
    if (!node) return [];
    return node.connectedEdges.map(eid => {
        const edge = edgeMap[eid];
        return edge.from === nodeId ? edge.to : edge.from;
    });
}

function dijkstra(startId, endId) {
    const dist = {};
    const prev = {};
    const visited = new Set();
    const pq = [];

    graphNodes.forEach(n => { dist[n.id] = Infinity; });
    dist[startId] = 0;
    pq.push({ id: startId, cost: 0 });

    while (pq.length) {
        pq.sort((a, b) => a.cost - b.cost);
        const { id: uid } = pq.shift();
        if (visited.has(uid)) continue;
        visited.add(uid);
        if (uid === endId) break;

        const node = nodeMap[uid];
        for (const eid of node.connectedEdges) {
            const edge = edgeMap[eid];
            const vid = edge.from === uid ? edge.to : edge.from;
            const cost = edge.dynamicCost ?? edge.length;
            const alt = dist[uid] + cost;
            if (alt < dist[vid]) {
                dist[vid] = alt;
                prev[vid] = { node: uid, edge: eid };
                pq.push({ id: vid, cost: alt });
            }
        }
    }

    if (dist[endId] === Infinity) return null;
    const path = { nodes: [], edges: [], totalCost: dist[endId] };
    let cur = endId;
    while (cur !== startId) {
        path.nodes.unshift(cur);
        const p = prev[cur];
        path.edges.unshift(p.edge);
        cur = p.node;
    }
    path.nodes.unshift(startId);
    return path;
}
"""
    js = JS_TEMPLATE.replace("__NODES__", nodes_json).replace("__EDGES__", edges_json)

    with open(output_path, "w", encoding="utf-8") as f:
        f.write(js)
    print(f"\nwrote: {os.path.abspath(output_path)}")


if __name__ == "__main__":
    script_dir = os.path.dirname(os.path.abspath(__file__))
    nodes, edges = build_graph(os.path.join(script_dir, INPUT_FILE))
    write_js(nodes, edges, os.path.join(script_dir, OUTPUT_FILE))
