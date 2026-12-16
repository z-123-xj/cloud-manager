/* 架构图 · 前端原型（假数据 + localStorage，不调用任何后端接口）
 * ---------------------------------------------------------------------------
 * 数据形状按后端表设计，下一阶段接后端时把 load()/save() 换成 API 即可：
 *   arch_diagrams(id, name, description, updated_at)
 *   arch_nodes(id, diagram_id, type, label, description, x, y, width)
 *   arch_edges(id, diagram_id, source, target, label, style, direction)
 * 画布为纯 SVG + DOM，零依赖，保持前端零构建。
 */
(function () {
  'use strict';

  const { ref, computed, onMounted, onUnmounted, nextTick } = CloudCore.Vue;
  const { showToast } = CloudCore;

  const STORE_KEY = 'cloud_arch_diagram_v1';
  const WORLD_W = 4000;
  const WORLD_H = 3000;
  const NODE_H = 66;
  const DEFAULT_W = 170;
  const MIN_ZOOM = 0.3;
  const MAX_ZOOM = 2;

  const NODE_TYPES = [
    { type: 'client', label: '终端 / 用户', icon: 'fa-user', color: '#3c8ac7' },
    { type: 'gateway', label: '网关 / 负载', icon: 'fa-network-wired', color: '#1d4e7a' },
    { type: 'service', label: '服务 / 应用', icon: 'fa-cube', color: '#2d6a9f' },
    { type: 'database', label: '数据库', icon: 'fa-database', color: '#8a63d2' },
    { type: 'cache', label: '缓存 / 消息', icon: 'fa-bolt', color: '#e6952c' },
    { type: 'storage', label: '存储', icon: 'fa-box-archive', color: '#2f9e8f' },
    { type: 'external', label: '外部系统', icon: 'fa-cloud', color: '#7a8fa3' },
    { type: 'group', label: '分组 / 区域', icon: 'fa-border-all', color: '#5e7a96' },
    { type: 'note', label: '备注', icon: 'fa-note-sticky', color: '#c9a227' },
  ];

  function typeOf(t) {
    return NODE_TYPES.find(x => x.type === t) || NODE_TYPES[2];
  }

  function uid(prefix) {
    return prefix + '_' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
  }

  function clampNum(v, min, max, fallback) {
    if (v === '' || v == null) return fallback;
    const n = Number(v);
    if (!isFinite(n)) return fallback;
    return Math.min(max, Math.max(min, n));
  }

  function demoDiagram() {
    return {
      id: 'demo-architecture',
      name: '示例：云管平台服务架构',
      description: '前端原型示例数据，可任意编辑、连线、导出',
      nodes: [
        { id: 'n_user', type: 'client', label: '终端用户', description: '浏览器 / 运维终端', x: 60, y: 190, width: 160 },
        { id: 'n_cdn', type: 'gateway', label: 'CDN / WAF', description: '静态资源加速', x: 290, y: 190, width: 160 },
        { id: 'n_gw', type: 'gateway', label: 'Tengine 网关', description: '80 / 443 反向代理', x: 520, y: 190, width: 170 },
        { id: 'n_spa', type: 'service', label: '云管前端 SPA', description: 'Vue 3 零构建', x: 790, y: 70, width: 175 },
        { id: 'n_api', type: 'service', label: 'API 服务', description: 'Gin · 8080', x: 790, y: 300, width: 175 },
        { id: 'n_nats', type: 'cache', label: 'NATS 消息', description: '异步任务', x: 1030, y: 70, width: 160 },
        { id: 'n_mysql', type: 'database', label: 'MySQL', description: '3306', x: 1030, y: 300, width: 160 },
        { id: 'n_redis', type: 'cache', label: 'Redis', description: '6379', x: 1030, y: 415, width: 160 },
        { id: 'n_sync', type: 'service', label: '同步服务', description: '云资产定时同步', x: 520, y: 470, width: 170 },
        { id: 'n_cloud', type: 'external', label: '云厂商 API', description: '阿里云 / AWS', x: 790, y: 470, width: 175 },
        { id: 'n_note', type: 'note', label: '说明', description: '原型数据 · 存本机浏览器', x: 60, y: 470, width: 170 },
      ],
      edges: [
        { id: 'e1', source: 'n_user', target: 'n_cdn', label: 'HTTPS', style: 'solid', direction: 'forward' },
        { id: 'e2', source: 'n_cdn', target: 'n_gw', label: '回源', style: 'solid', direction: 'forward' },
        { id: 'e3', source: 'n_gw', target: 'n_spa', label: '静态资源', style: 'solid', direction: 'forward' },
        { id: 'e4', source: 'n_gw', target: 'n_api', label: '/api 反代', style: 'solid', direction: 'forward' },
        { id: 'e5', source: 'n_api', target: 'n_nats', label: '发布', style: 'dashed', direction: 'forward' },
        { id: 'e6', source: 'n_api', target: 'n_mysql', label: '读写', style: 'solid', direction: 'both' },
        { id: 'e7', source: 'n_api', target: 'n_redis', label: '缓存', style: 'solid', direction: 'forward' },
        { id: 'e8', source: 'n_nats', target: 'n_sync', label: '订阅', style: 'dashed', direction: 'forward' },
        { id: 'e9', source: 'n_sync', target: 'n_cloud', label: '拉取资产', style: 'solid', direction: 'forward' },
        { id: 'e10', source: 'n_sync', target: 'n_mysql', label: '写入资产', style: 'solid', direction: 'forward' },
      ],
      updated_at: '',
    };
  }

  // 去掉自环等脏数据，保证渲染不会崩；导入外部 JSON 也走这里
  function normalize(raw) {
    const d = raw && typeof raw === 'object' ? raw : {};
    const ids = new Set();
    const nodes = (Array.isArray(d.nodes) ? d.nodes : []).filter(n => n && typeof n === 'object').map(n => {
      let id = String(n.id || '');
      if (!id || ids.has(id)) id = uid('n');
      ids.add(id);
      return {
        id: id,
        type: typeOf(String(n.type || 'service')).type,
        label: String(n.label == null ? '' : n.label).slice(0, 120),
        description: String(n.description == null ? '' : n.description).slice(0, 300),
        x: clampNum(n.x, 0, WORLD_W - 100, 100),
        y: clampNum(n.y, 0, WORLD_H - 100, 100),
        width: clampNum(n.width, 120, 360, DEFAULT_W),
      };
    });
    const eids = new Set();
    const edges = (Array.isArray(d.edges) ? d.edges : [])
      .filter(e => e && ids.has(String(e.source)) && ids.has(String(e.target)) && String(e.source) !== String(e.target))
      .map(e => {
        let id = String(e.id || '');
        if (!id || eids.has(id)) id = uid('e');
        eids.add(id);
        return {
          id: id,
          source: String(e.source),
          target: String(e.target),
          label: String(e.label == null ? '' : e.label).slice(0, 80),
          style: e.style === 'dashed' ? 'dashed' : 'solid',
          direction: ['forward', 'both', 'none'].indexOf(e.direction) >= 0 ? e.direction : 'forward',
        };
      });
    return {
      id: String(d.id || uid('arch')),
      name: String(d.name || '未命名架构图').slice(0, 120),
      description: String(d.description || '').slice(0, 300),
      nodes: nodes,
      edges: edges,
      updated_at: String(d.updated_at || ''),
    };
  }

  CloudCore.mountPage({
    key: 'architecture',
    title: '架构图',
    icon: 'fa-diagram-project',
    hasNavDir: false,
    template: document.getElementById('page-template').innerHTML,
    setup() {
      const diagram = ref(normalize(demoDiagram()));
      const selection = ref(null);          // { kind:'node'|'edge', id }
      const dirty = ref(false);
      const zoom = ref(1);
      const pan = ref({ x: 0, y: 0 });
      const panning = ref(false);
      const connecting = ref(null);         // { source }
      const linkEnd = ref(null);            // 连线预览终点（world 坐标）
      const canvasEl = ref(null);
      const fileInput = ref(null);
      const history = ref([]);
      const hIndex = ref(-1);

      const nodeTypes = NODE_TYPES;
      const worldW = WORLD_W;
      const worldH = WORLD_H;

      let drag = null; // { type:'node'|'pan', ... }

      // ---------- 选中项 ----------
      const selectedNode = computed(() => {
        const s = selection.value;
        if (!s || s.kind !== 'node') return null;
        return diagram.value.nodes.find(n => n.id === s.id) || null;
      });
      const selectedEdge = computed(() => {
        const s = selection.value;
        if (!s || s.kind !== 'edge') return null;
        return diagram.value.edges.find(e => e.id === s.id) || null;
      });
      const selectionLabel = computed(() => {
        if (selectedNode.value) return '节点';
        if (selectedEdge.value) return '连线';
        return '未选中';
      });
      const canUndo = computed(() => hIndex.value > 0);
      const canRedo = computed(() => hIndex.value < history.value.length - 1);
      const zoomPercent = computed(() => Math.round(zoom.value * 100));

      function findNode(id) {
        return diagram.value.nodes.find(n => n.id === id) || null;
      }
      function labelOf(id) {
        const n = findNode(id);
        return n ? (n.label || '未命名') : '已删除节点';
      }
      function noop() {}

      // ---------- 视图变换 ----------
      const canvasStyle = computed(() => ({
        backgroundSize: (20 * zoom.value) + 'px ' + (20 * zoom.value) + 'px',
        backgroundPosition: pan.value.x + 'px ' + pan.value.y + 'px',
      }));
      const worldStyle = computed(() => ({
        width: WORLD_W + 'px',
        height: WORLD_H + 'px',
        transform: 'translate(' + pan.value.x + 'px,' + pan.value.y + 'px) scale(' + zoom.value + ')',
      }));
      function nodeStyle(n) {
        return {
          left: n.x + 'px',
          top: n.y + 'px',
          width: (n.width || DEFAULT_W) + 'px',
          '--ag-accent': typeOf(n.type).color,
        };
      }
      function toWorld(e) {
        const rect = canvasEl.value ? canvasEl.value.getBoundingClientRect() : { left: 0, top: 0 };
        return {
          x: (e.clientX - rect.left - pan.value.x) / zoom.value,
          y: (e.clientY - rect.top - pan.value.y) / zoom.value,
        };
      }

      // ---------- 连线几何 ----------
      const edgeGeometry = computed(() => {
        const map = {};
        diagram.value.nodes.forEach(n => { map[n.id] = n; });
        const sel = selection.value;
        return diagram.value.edges.map(e => {
          const a = map[e.source], b = map[e.target];
          if (!a || !b) return null;
          const aw = a.width || DEFAULT_W, bw = b.width || DEFAULT_W;
          const ac = { x: a.x + aw / 2, y: a.y + NODE_H / 2 };
          const bc = { x: b.x + bw / 2, y: b.y + NODE_H / 2 };
          let x1, y1, x2, y2, path;
          if (Math.abs(bc.x - ac.x) >= Math.abs(bc.y - ac.y)) {
            const right = bc.x >= ac.x;
            x1 = right ? a.x + aw : a.x;
            y1 = ac.y;
            x2 = right ? b.x : b.x + bw;
            y2 = bc.y;
            const c = Math.max(40, Math.abs(x2 - x1) * 0.45), d = right ? 1 : -1;
            path = `M ${x1} ${y1} C ${x1 + d * c} ${y1}, ${x2 - d * c} ${y2}, ${x2} ${y2}`;
          } else {
            const down = bc.y >= ac.y;
            x1 = ac.x;
            y1 = down ? a.y + NODE_H : a.y;
            x2 = bc.x;
            y2 = down ? b.y : b.y + NODE_H;
            const c = Math.max(40, Math.abs(y2 - y1) * 0.45), d = down ? 1 : -1;
            path = `M ${x1} ${y1} C ${x1} ${y1 + d * c}, ${x2} ${y2 - d * c}, ${x2} ${y2}`;
          }
          const active = !!sel && sel.kind === 'edge' && sel.id === e.id;
          const arrow = active ? 'url(#ag-arrow-active)' : 'url(#ag-arrow)';
          const label = e.label || '';
          return {
            id: e.id,
            path: path,
            mx: (x1 + x2) / 2,
            my: (y1 + y2) / 2,
            label: label,
            labelW: label.length * 10 + 16,
            active: active,
            dash: e.style === 'dashed' ? '7 5' : null,
            markerEnd: e.direction === 'none' ? null : arrow,
            markerStart: e.direction === 'both' ? arrow : null,
          };
        }).filter(Boolean);
      });
      const linkPreview = computed(() => {
        const c = connecting.value, end = linkEnd.value;
        if (!c || !end) return null;
        const a = findNode(c.source);
        if (!a) return null;
        const x1 = a.x + (a.width || DEFAULT_W), y1 = a.y + NODE_H / 2;
        return `M ${x1} ${y1} C ${x1 + 70} ${y1}, ${end.x - 70} ${end.y}, ${end.x} ${end.y}`;
      });

      // ---------- 历史（撤销 / 重做）----------
      function snapshot() {
        return JSON.stringify({
          name: diagram.value.name,
          nodes: diagram.value.nodes,
          edges: diagram.value.edges,
        });
      }
      function commit() {
        const s = snapshot();
        dirty.value = true;
        if (history.value[hIndex.value] === s) return;
        const next = history.value.slice(0, hIndex.value + 1);
        next.push(s);
        if (next.length > 80) next.shift();
        history.value = next;
        hIndex.value = history.value.length - 1;
      }
      function resetHistory() {
        history.value = [snapshot()];
        hIndex.value = 0;
      }
      function applySnapshot(s) {
        const d = JSON.parse(s);
        diagram.value.name = d.name;
        diagram.value.nodes = d.nodes;
        diagram.value.edges = d.edges;
        selection.value = null;
        cancelConnect();
        dirty.value = true;
      }
      function undo() {
        if (!canUndo.value) return;
        hIndex.value -= 1;
        applySnapshot(history.value[hIndex.value]);
      }
      function redo() {
        if (!canRedo.value) return;
        hIndex.value += 1;
        applySnapshot(history.value[hIndex.value]);
      }

      // ---------- 本地存储 / 导入导出 ----------
      function load() {
        let parsed = null;
        try {
          const raw = localStorage.getItem(STORE_KEY);
          if (raw) parsed = JSON.parse(raw);
        } catch (err) { parsed = null; }
        diagram.value = parsed ? normalize(parsed) : normalize(demoDiagram());
      }
      function save() {
        diagram.value.updated_at = new Date().toISOString();
        try {
          localStorage.setItem(STORE_KEY, JSON.stringify(diagram.value));
          dirty.value = false;
          showToast('已保存到本机浏览器（原型数据）', 'success');
        } catch (err) {
          showToast('本地保存失败：' + (err && err.message ? err.message : err), 'error');
        }
      }
      function exportJson() {
        diagram.value.updated_at = new Date().toISOString();
        const blob = new Blob([JSON.stringify(diagram.value, null, 2)], { type: 'application/json;charset=utf-8' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = (diagram.value.name || 'architecture').replace(/[\\/:*?"<>|]/g, '_') + '.json';
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 0);
        showToast('已导出架构图 JSON', 'success');
      }
      function triggerImport() {
        if (fileInput.value) fileInput.value.click();
      }
      function importJson(e) {
        const input = e.target;
        const f = input.files && input.files[0];
        if (!f) return;
        const reader = new FileReader();
        reader.onload = () => {
          try {
            diagram.value = normalize(JSON.parse(String(reader.result)));
            selection.value = null;
            cancelConnect();
            resetHistory();
            dirty.value = true;
            nextTick(() => fitView());
            showToast('已导入架构图', 'success');
          } catch (err) {
            showToast('导入失败：不是有效的架构图 JSON', 'error');
          }
          input.value = '';
        };
        reader.onerror = () => { showToast('读取文件失败', 'error'); input.value = ''; };
        reader.readAsText(f, 'utf-8');
      }

      // ---------- 增删改 ----------
      function selectNode(n) { selection.value = { kind: 'node', id: n.id }; }
      function selectEdge(e) { selection.value = { kind: 'edge', id: e.id }; }
      function selectEdgeById(id) {
        const e = diagram.value.edges.find(x => x.id === id);
        if (e) selectEdge(e);
      }
      function addNode(type, x, y) {
        const t = typeOf(type);
        const n = {
          id: uid('n'),
          type: t.type,
          label: t.label,
          description: '',
          x: Math.round(clampNum(x, 0, WORLD_W - DEFAULT_W, 100) / 10) * 10,
          y: Math.round(clampNum(y, 0, WORLD_H - NODE_H, 100) / 10) * 10,
          width: DEFAULT_W,
        };
        diagram.value.nodes.push(n);
        selection.value = { kind: 'node', id: n.id };
        commit();
        return n;
      }
      function addNodeAtCenter(type) {
        const rect = canvasEl.value ? canvasEl.value.getBoundingClientRect() : { width: 900, height: 560 };
        let x = (rect.width / 2 - pan.value.x) / zoom.value - DEFAULT_W / 2;
        let y = (rect.height / 2 - pan.value.y) / zoom.value - NODE_H / 2;
        const list = diagram.value.nodes;
        let guard = 0;
        while (list.some(n => Math.abs(n.x - x) < 20 && Math.abs(n.y - y) < 20) && guard < 12) {
          x += 30; y += 30; guard += 1;
        }
        addNode(type || 'service', x, y);
      }
      function duplicateNode(n) {
        if (!n) return;
        const copy = Object.assign({}, n, {
          id: uid('n'),
          x: n.x + 30,
          y: n.y + 30,
          label: (n.label || '节点') + ' 副本',
        });
        diagram.value.nodes.push(copy);
        selection.value = { kind: 'node', id: copy.id };
        commit();
      }
      function cancelConnect() {
        connecting.value = null;
        linkEnd.value = null;
      }
      function startConnect(n) {
        connecting.value = { source: n.id };
        linkEnd.value = { x: n.x + (n.width || DEFAULT_W) + 70, y: n.y + NODE_H / 2 };
      }
      function addEdge(source, target) {
        if (source === target) return;
        if (diagram.value.edges.some(e => e.source === source && e.target === target)) {
          showToast('这两个节点之间已有连线', 'error');
          return;
        }
        const e = { id: uid('e'), source: source, target: target, label: '', style: 'solid', direction: 'forward' };
        diagram.value.edges.push(e);
        selection.value = { kind: 'edge', id: e.id };
        commit();
      }
      function deleteNode(id) {
        diagram.value.nodes = diagram.value.nodes.filter(n => n.id !== id);
        diagram.value.edges = diagram.value.edges.filter(e => e.source !== id && e.target !== id);
        if (selection.value && selection.value.id === id) selection.value = null;
        if (connecting.value && connecting.value.source === id) cancelConnect();
        commit();
      }
      function deleteEdge(id) {
        diagram.value.edges = diagram.value.edges.filter(e => e.id !== id);
        if (selection.value && selection.value.id === id) selection.value = null;
        commit();
      }
      function deleteSelection() {
        const s = selection.value;
        if (!s) return;
        if (s.kind === 'node') deleteNode(s.id);
        else deleteEdge(s.id);
      }
      function clearCanvas() {
        if (!window.confirm('确定清空当前画布的全部节点和连线吗？可用「撤销」恢复。')) return;
        diagram.value.nodes = [];
        diagram.value.edges = [];
        selection.value = null;
        cancelConnect();
        commit();
      }
      function resetDemo() {
        if (!window.confirm('恢复示例数据会覆盖当前画布，确定吗？可用「撤销」恢复。')) return;
        diagram.value = normalize(demoDiagram());
        selection.value = null;
        cancelConnect();
        commit();
        nextTick(() => fitView());
      }

      // ---------- 视图操作 ----------
      function setZoom(next, anchorX, anchorY) {
        const rect = canvasEl.value ? canvasEl.value.getBoundingClientRect() : { width: 900, height: 560 };
        const mx = anchorX == null ? rect.width / 2 : anchorX;
        const my = anchorY == null ? rect.height / 2 : anchorY;
        const nz = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, next));
        const wx = (mx - pan.value.x) / zoom.value;
        const wy = (my - pan.value.y) / zoom.value;
        zoom.value = nz;
        pan.value = { x: mx - wx * nz, y: my - wy * nz };
      }
      function zoomBy(delta) { setZoom(zoom.value + delta); }
      function onWheel(e) {
        const rect = canvasEl.value.getBoundingClientRect();
        setZoom(zoom.value * (e.deltaY < 0 ? 1.1 : 1 / 1.1), e.clientX - rect.left, e.clientY - rect.top);
      }
      function fitView() {
        const rect = canvasEl.value ? canvasEl.value.getBoundingClientRect() : null;
        if (!rect || !rect.width) return;
        const ns = diagram.value.nodes;
        if (!ns.length) { zoom.value = 1; pan.value = { x: 0, y: 0 }; return; }
        let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
        ns.forEach(n => {
          minX = Math.min(minX, n.x);
          minY = Math.min(minY, n.y);
          maxX = Math.max(maxX, n.x + (n.width || DEFAULT_W));
          maxY = Math.max(maxY, n.y + NODE_H);
        });
        const pad = 56;
        const w = Math.max(1, maxX - minX), h = Math.max(1, maxY - minY);
        const z = Math.min(1.35, Math.max(MIN_ZOOM, Math.min((rect.width - 2 * pad) / w, (rect.height - 2 * pad) / h)));
        zoom.value = z;
        pan.value = {
          x: (rect.width - w * z) / 2 - minX * z,
          y: (rect.height - h * z) / 2 - minY * z,
        };
      }
      function focusNode(n) {
        const rect = canvasEl.value ? canvasEl.value.getBoundingClientRect() : null;
        if (!rect || !n) return;
        pan.value = {
          x: rect.width / 2 - (n.x + (n.width || DEFAULT_W) / 2) * zoom.value,
          y: rect.height / 2 - (n.y + NODE_H / 2) * zoom.value,
        };
      }

      // ---------- 指针交互 ----------
      function onNodePointerDown(e, n) {
        if (connecting.value) return;   // 连线模式下点节点是"选目标"，不启动拖拽
        selectNode(n);
        drag = { type: 'node', id: n.id, sx: e.clientX, sy: e.clientY, nx: n.x, ny: n.y };
      }
      function onNodeClick(n) {
        if (!connecting.value) return;
        if (connecting.value.source !== n.id) addEdge(connecting.value.source, n.id);
        cancelConnect();
      }
      function onCanvasPointerDown(e) {
        if (connecting.value) { cancelConnect(); return; }
        selection.value = null;
        drag = { type: 'pan', sx: e.clientX, sy: e.clientY, px: pan.value.x, py: pan.value.y };
        panning.value = true;
      }
      function onCanvasDblClick(e) {
        if (connecting.value) return;
        if (e.target && e.target.closest && e.target.closest('.ag-node')) return;
        const p = toWorld(e);
        addNode('service', p.x - DEFAULT_W / 2, p.y - NODE_H / 2);
      }
      function onPaletteDrag(e, t) {
        if (e.dataTransfer) {
          e.dataTransfer.setData('text/ag-type', t.type);
          e.dataTransfer.setData('text/plain', t.type); // 部分浏览器限制自定义 MIME
          e.dataTransfer.effectAllowed = 'copy';
        }
      }
      function onPaletteDrop(e) {
        const dt = e.dataTransfer;
        const t = dt && (dt.getData('text/ag-type') || dt.getData('text/plain'));
        if (!t) return;
        const p = toWorld(e);
        addNode(typeOf(t).type, p.x - DEFAULT_W / 2, p.y - NODE_H / 2);
      }
      function onGlobalPointerMove(e) {
        if (drag) {
          if (drag.type === 'node') {
            const n = findNode(drag.id);
            if (n) {
              const maxX = WORLD_W - (n.width || DEFAULT_W);
              n.x = Math.round(Math.min(maxX, Math.max(0, drag.nx + (e.clientX - drag.sx) / zoom.value)) / 10) * 10;
              n.y = Math.round(Math.min(WORLD_H - NODE_H, Math.max(0, drag.ny + (e.clientY - drag.sy) / zoom.value)) / 10) * 10;
            }
          } else if (drag.type === 'pan') {
            pan.value = { x: drag.px + (e.clientX - drag.sx), y: drag.py + (e.clientY - drag.sy) };
          }
          return;
        }
        if (connecting.value) linkEnd.value = toWorld(e);
      }
      function onGlobalPointerUp() {
        if (drag && drag.type === 'node') {
          const n = findNode(drag.id);
          if (n && (n.x !== drag.nx || n.y !== drag.ny)) commit();
        }
        drag = null;
        panning.value = false;
      }
      function onGlobalKeyDown(e) {
        const t = e.target;
        const tag = t && t.tagName ? String(t.tagName).toLowerCase() : '';
        const typing = tag === 'input' || tag === 'textarea' || tag === 'select' || (t && t.isContentEditable);
        if (e.key === 'Escape') { cancelConnect(); selection.value = null; return; }
        if (typing) return;
        const mod = e.ctrlKey || e.metaKey;
        const k = String(e.key || '').toLowerCase();
        if (mod && k === 'z') { e.preventDefault(); e.shiftKey ? redo() : undo(); return; }
        if (mod && k === 'y') { e.preventDefault(); redo(); return; }
        if (mod && k === 's') { e.preventDefault(); save(); return; }
        if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); deleteSelection(); }
      }

      onMounted(() => {
        load();
        resetHistory();
        dirty.value = false;
        window.addEventListener('pointermove', onGlobalPointerMove);
        window.addEventListener('pointerup', onGlobalPointerUp);
        window.addEventListener('keydown', onGlobalKeyDown);
        nextTick(() => fitView());
      });
      onUnmounted(() => {
        window.removeEventListener('pointermove', onGlobalPointerMove);
        window.removeEventListener('pointerup', onGlobalPointerUp);
        window.removeEventListener('keydown', onGlobalKeyDown);
      });

      return {
        diagram, nodeTypes, selection, selectedNode, selectedEdge, selectionLabel,
        dirty, canUndo, canRedo, zoomPercent, zoom, pan, panning, connecting,
        canvasEl, fileInput, worldW, worldH,
        canvasStyle, worldStyle, nodeStyle, edgeGeometry, linkPreview,
        typeOf, labelOf, noop,
        commit, undo, redo, save, exportJson, triggerImport, importJson,
        selectNode, selectEdge, selectEdgeById, addNodeAtCenter, duplicateNode,
        deleteNode, deleteEdge, deleteSelection, clearCanvas, resetDemo,
        focusNode, startConnect, zoomBy, fitView, onWheel,
        onNodePointerDown, onNodeClick, onCanvasPointerDown, onCanvasDblClick,
        onPaletteDrag, onPaletteDrop,
      };
    },
  });
})();
