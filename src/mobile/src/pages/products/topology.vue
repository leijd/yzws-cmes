<template>
  <BrandNavBar title="工序拓扑图" />
  <view class="page">
    <view v-if="loading" class="empty">加载中…</view>
    <template v-else-if="product">
      <view class="card">
        <view class="row between">
          <view class="col grow">
            <text class="title">{{ product.name }}</text>
            <text class="muted">{{ product.style_no || "—" }} · v{{ product.version }}<template v-if="configurerName"> · 最近配置：{{ configurerName }}</template></text>
          </view>
        </view>
      </view>

      <view v-if="!canWrite" class="notice">当前账号没有「产品工序写入」权限，只能查看不能编辑。</view>
      <view v-if="defsError" class="notice warn-notice">{{ defsError }}</view>
      <view v-if="linkMode" class="notice link-notice">连线模式：先点起点工序，再依次点多个目标工序建立并行连线；再次点起点或点「退出连线」结束。</view>

      <view class="toolbar">
        <button class="btn btn-outline btn-sm" :disabled="!canWrite" @click="openPicker">＋ 添加工序</button>
        <button class="btn btn-outline btn-sm" :disabled="!canWrite || !nodes.length" @click="autoLayout">自动布局</button>
        <button class="btn btn-sm" :class="linkMode ? 'btn-solid' : 'btn-outline'" :disabled="!canWrite" @click="toggleLinkMode">{{ linkMode ? "退出连线" : "连线" }}</button>
        <button class="btn btn-solid btn-sm" :disabled="!canWrite || saving" @click="save">{{ saving ? "保存中…" : "保存拓扑" }}</button>
      </view>

      <view class="canvas-card">
        <TopoCanvas
          ref="canvasRef"
          :nodes="canvasNodes"
          :edges="edges"
          :selected-key="selectedKey"
          :link-source-key="linkSourceKey"
          :readonly="!canWrite"
          @node-tap="onNodeTap"
          @node-long-press="onNodeLongPress"
          @node-move="onNodeMove"
          @edge-tap="onEdgeTap"
          @canvas-tap="onCanvasTap"
        />
        <view v-if="!nodes.length" class="empty">暂无工序，点击「＋ 添加工序」开始配置</view>
      </view>
      <view class="row between" style="margin-top: 12rpx">
        <text class="muted">共 {{ nodes.length }} 道工序 · {{ edges.length }} 条连线</text>
        <text class="muted">点按查看属性 · 长按更多操作 · 双指缩放拖动 · ⟳ 旋转视图</text>
      </view>
    </template>

    <!-- 添加工序选择 -->
    <view v-if="pickerOpen" class="sheet-mask" @click="pickerOpen = false">
      <view class="sheet" @click.stop>
        <view class="row between" style="margin-bottom: 16rpx">
          <text class="title">添加工序（可多选）</text>
          <text class="muted">已选 {{ pickerSelected.length }}</text>
        </view>
        <input class="input" v-model="pickerKeyword" placeholder="检索工序编码或名称" style="margin-bottom: 16rpx" />
        <scroll-view scroll-y style="max-height: 50vh">
          <view
            v-for="p in pickerItems"
            :key="p.id"
            class="pick-item"
            :class="{ active: pickerSelected.includes(p.id) }"
            @click="togglePick(p.id)"
          >
            <text class="pick-name">{{ p.process_code }} {{ p.name }}</text>
            <text class="muted">工价 {{ p.default_unit_price }} · 配比 {{ p.default_report_ratio }}</text>
          </view>
          <view v-if="!pickerItems.length" class="empty">{{ defsError || (processDefs.length ? "全部工序已添加到拓扑中" : "没有可添加的工序") }}</view>
        </scroll-view>
        <button class="btn btn-solid btn-block" style="margin-top: 16rpx" :disabled="!pickerSelected.length" @click="confirmPicker">添加所选（{{ pickerSelected.length }}）</button>
      </view>
    </view>

    <!-- 工序属性 -->
    <view v-if="inspectorOpen && currentNode" class="sheet-mask" @click="closeInspector">
      <view class="sheet" @click.stop>
        <view class="row between" style="margin-bottom: 16rpx">
          <text class="title">工序属性 · {{ currentNode.name }}</text>
          <text class="muted" @click="closeInspector">关闭</text>
        </view>
        <view class="field">
          <text class="field-label required">工序</text>
          <picker :range="processDefNames" :value="processDefIndex(currentNode)" @change="onProcessChange" :disabled="!canWrite">
            <view class="picker-box">{{ currentNode.code }} {{ currentNode.name }}</view>
          </picker>
        </view>
        <view class="row gap8">
          <view class="field grow">
            <text class="field-label required">工价</text>
            <input class="input" v-model="currentNode.unit_price" :disabled="!canWrite" placeholder="0.00" />
          </view>
          <view class="field grow">
            <text class="field-label required">报工配比</text>
            <input class="input" v-model="currentNode.report_ratio" :disabled="!canWrite" placeholder="1" />
          </view>
        </view>
        <view class="field">
          <text class="field-label">标准工时（秒）</text>
          <input class="input" v-model="currentNode.standard_work_seconds" type="number" :disabled="!canWrite" placeholder="0" />
        </view>
        <view class="row gap8" style="margin: 8rpx 0 16rpx">
          <view class="chk" @click="canWrite && (currentNode!.is_critical = !currentNode!.is_critical)">
            <text class="chk-box" :class="{ on: currentNode.is_critical }">{{ currentNode.is_critical ? "✓" : "" }}</text>
            <text>关键工序</text>
          </view>
          <view class="chk" @click="canWrite && (currentNode!.is_required = !currentNode!.is_required)">
            <text class="chk-box" :class="{ on: currentNode.is_required }">{{ currentNode.is_required ? "✓" : "" }}</text>
            <text>必做</text>
          </view>
        </view>
        <button v-if="canWrite" class="btn btn-danger btn-block" @click="removeCurrentNode">删除该工序</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import BrandNavBar from "../../components/BrandNavBar/BrandNavBar.vue";
import TopoCanvas, { type TopoNodeData } from "../../components/TopoCanvas/TopoCanvas.vue";
import { request } from "../../utils/request";
import { auth } from "../../store/auth";
import { computeLayers, hasCycle } from "../../utils/topoEdge";

interface Product {
  id: string;
  style_no?: string;
  name: string;
  version: number;
}
interface RouteItem {
  id: string;
  process_id: string;
  process_code: string;
  name: string;
  sequence_no: number;
  unit_price: string;
  report_ratio: string;
  standard_work_seconds: number;
  is_critical: boolean;
  is_required: boolean;
  remark?: string | null;
  node_x: number;
  node_y: number;
}
interface ProcessDef {
  id: string;
  process_code: string;
  name: string;
  default_unit_price: string;
  default_report_ratio: string;
  standard_work_seconds?: number;
}
interface TopoNode {
  key: string;
  id: string;
  process_id: string;
  name: string;
  code: string;
  unit_price: string;
  report_ratio: string;
  standard_work_seconds: string;
  is_critical: boolean;
  is_required: boolean;
  remark: string | null;
  node_x: number;
  node_y: number;
}

const NODE_W = 180;
const NODE_H = 72;

const canWrite = computed(() => auth.hasPerm("product:write"));

const productId = ref("");
const loading = ref(false);
const saving = ref(false);
const product = ref<Product | null>(null);
const configurerName = ref("");
const processDefs = ref<ProcessDef[]>([]);
const defsError = ref("");
const nodes = ref<TopoNode[]>([]);
const edges = ref<{ from: string; to: string }[]>([]);

const selectedKey = ref("");
const linkSourceKey = ref("");
const linkMode = ref(false);
const inspectorOpen = ref(false);

let keySeq = 0;
function newKey() {
  return `n-${Date.now()}-${++keySeq}`;
}

const processDefNames = computed(() => processDefs.value.map((d) => `${d.process_code} ${d.name}`));
const currentNode = computed(() => nodes.value.find((n) => n.key === selectedKey.value) || null);

const canvasNodes = computed<TopoNodeData[]>(() =>
  nodes.value.map((n) => ({
    key: n.key,
    id: n.process_id,
    x: n.node_x,
    y: n.node_y,
    code: n.code,
    name: n.name,
    meta: `件数比 ${n.report_ratio} · ¥${n.unit_price}`,
    parallel: isParallel(n),
    critical: n.is_critical,
  }))
);

function isParallel(n: TopoNode) {
  const out = edges.value.filter((e) => e.from === n.process_id).length;
  const inc = edges.value.filter((e) => e.to === n.process_id).length;
  return out > 1 || inc > 1;
}

async function load() {
  loading.value = true;
  try {
    const [p, routeData] = await Promise.all([
      request<Product>(`/products/${productId.value}`, { silent: true }),
      request<{ items: RouteItem[]; edges?: { from: string; to: string }[]; configurer_name?: string | null }>(
        `/products/${productId.value}/processes`,
        { silent: true }
      ),
    ]);
    product.value = p;
    configurerName.value = routeData.configurer_name || "";
    nodes.value = (routeData.items || []).map((it) => ({
      key: newKey(),
      id: it.id,
      process_id: it.process_id,
      name: it.name,
      code: it.process_code,
      unit_price: it.unit_price,
      report_ratio: it.report_ratio,
      standard_work_seconds: String(it.standard_work_seconds || 0),
      is_critical: !!it.is_critical,
      is_required: it.is_required !== false,
      remark: it.remark || null,
      node_x: it.node_x || 0,
      node_y: it.node_y || 0,
    }));
    edges.value = (routeData.edges || []).map((e) => ({ from: e.from, to: e.to }));
    if (nodes.value.length && nodes.value.every((n) => !n.node_x && !n.node_y)) autoLayout();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
  loadProcessDefs();
}

/* 工序库单独加载：失败/为空时给出可见原因（与网页端“暂无工序库读取权限”提示一致），
 * 不拖累产品与拓扑数据展示 */
async function loadProcessDefs() {
  defsError.value = "";
  try {
    const defs = await request<{ items: ProcessDef[] }>("/process-definitions", { silent: true });
    processDefs.value = defs.items || [];
    if (!processDefs.value.length) defsError.value = "工序库为空，或当前账号没有工序库读取权限";
  } catch (e) {
    processDefs.value = [];
    defsError.value = `工序库加载失败：${(e as Error).message || "未知错误"}`;
  }
}

/* ---- 添加工序 ---- */
const pickerOpen = ref(false);
const pickerKeyword = ref("");
const pickerSelected = ref<string[]>([]);
const pickerItems = computed(() => {
  const kw = pickerKeyword.value.trim().toLowerCase();
  const used = new Set(nodes.value.map((n) => n.process_id));
  return processDefs.value.filter(
    (d) =>
      !used.has(d.id) &&
      (!kw || d.name.toLowerCase().includes(kw) || d.process_code.toLowerCase().includes(kw))
  );
});
function openPicker() {
  pickerKeyword.value = "";
  pickerSelected.value = [];
  pickerOpen.value = true;
}
function togglePick(id: string) {
  const i = pickerSelected.value.indexOf(id);
  if (i >= 0) pickerSelected.value.splice(i, 1);
  else pickerSelected.value.push(id);
}
function confirmPicker() {
  const layer = nodes.value.length ? Math.max(...nodes.value.map((n) => n.node_y)) + NODE_H + 40 : 40;
  pickerSelected.value.forEach((pid, i) => {
    const def = processDefs.value.find((d) => d.id === pid);
    if (!def) return;
    nodes.value.push({
      key: newKey(),
      id: "",
      process_id: def.id,
      name: def.name,
      code: def.process_code,
      unit_price: def.default_unit_price,
      report_ratio: def.default_report_ratio,
      standard_work_seconds: String(def.standard_work_seconds || 0),
      is_critical: false,
      is_required: true,
      remark: null,
      node_x: 60 + (i % 2) * (NODE_W + 36),
      node_y: layer + Math.floor(i / 2) * (NODE_H + 30),
    });
  });
  pickerOpen.value = false;
}

/* ---- 节点 / 连线交互 ---- */
function onNodeTap(key: string) {
  if (linkMode.value) {
    handleLinkTap(key);
    return;
  }
  selectedKey.value = key;
  inspectorOpen.value = true;
}
function onNodeLongPress(key: string) {
  selectedKey.value = key;
  const actions = canWrite.value ? ["查看/编辑属性", "设为连线起点", "删除该工序"] : ["查看/编辑属性"];
  uni.showActionSheet({
    itemList: actions,
    success: (res) => {
      if (res.tapIndex === 0) inspectorOpen.value = true;
      else if (res.tapIndex === 1 && canWrite.value) {
        linkMode.value = true;
        linkSourceKey.value = key;
      } else if (res.tapIndex === 2 && canWrite.value) removeCurrentNode();
    },
  });
}
function onNodeMove(key: string, x: number, y: number) {
  const n = nodes.value.find((item) => item.key === key);
  if (!n) return;
  n.node_x = x;
  n.node_y = y;
}
function onEdgeTap(index: number) {
  const e = edges.value[index];
  if (!e) return;
  const from = nodes.value.find((n) => n.process_id === e.from)?.name || e.from;
  const to = nodes.value.find((n) => n.process_id === e.to)?.name || e.to;
  if (!canWrite.value) {
    uni.showToast({ title: `${from} → ${to}`, icon: "none" });
    return;
  }
  uni.showActionSheet({
    itemList: [`删除连线 ${from} → ${to}`],
    success: (res) => {
      if (res.tapIndex === 0) edges.value.splice(index, 1);
    },
  });
}
function onCanvasTap() {
  if (linkSourceKey.value) linkSourceKey.value = "";
  else inspectorOpen.value = false;
}

/* ---- 连线模式 ---- */
function toggleLinkMode() {
  linkMode.value = !linkMode.value;
  linkSourceKey.value = "";
}
function handleLinkTap(key: string) {
  const to = nodes.value.find((n) => n.key === key);
  if (!to) return;
  if (!linkSourceKey.value) {
    linkSourceKey.value = key;
    uni.showToast({ title: `起点：${to.name}，请点目标工序`, icon: "none" });
    return;
  }
  if (linkSourceKey.value === key) {
    linkSourceKey.value = "";
    uni.showToast({ title: "已取消起点", icon: "none" });
    return;
  }
  const from = nodes.value.find((n) => n.key === linkSourceKey.value);
  if (!from) {
    linkSourceKey.value = key;
    return;
  }
  if (from.process_id === to.process_id) {
    uni.showToast({ title: "不能连接自身", icon: "none" });
    return;
  }
  const exists = edges.value.some((e) => e.from === from.process_id && e.to === to.process_id);
  if (exists) {
    uni.showToast({ title: "该连线已存在", icon: "none" });
    return;
  }
  edges.value.push({ from: from.process_id, to: to.process_id });
  uni.showToast({ title: `已连接 ${from.name} → ${to.name}`, icon: "none" });
}

/* ---- 属性面板 ---- */
function closeInspector() {
  inspectorOpen.value = false;
}
function processDefIndex(n: TopoNode) {
  return Math.max(0, processDefs.value.findIndex((d) => d.id === n.process_id));
}
function onProcessChange(e: { detail: { value: number | string } }) {
  const n = currentNode.value;
  if (!n) return;
  const def = processDefs.value[Number(e.detail.value)];
  if (!def || def.id === n.process_id) return;
  const old = n.process_id;
  n.process_id = def.id;
  n.name = def.name;
  n.code = def.process_code;
  n.unit_price = def.default_unit_price;
  n.report_ratio = def.default_report_ratio;
  n.standard_work_seconds = String(def.standard_work_seconds || 0);
  edges.value.forEach((e) => {
    if (e.from === old) e.from = n.process_id;
    if (e.to === old) e.to = n.process_id;
  });
}
function removeCurrentNode() {
  const n = currentNode.value;
  if (!n) return;
  nodes.value = nodes.value.filter((x) => x.key !== n.key);
  edges.value = edges.value.filter((e) => e.from !== n.process_id && e.to !== n.process_id);
  inspectorOpen.value = false;
  if (linkSourceKey.value === n.key) linkSourceKey.value = "";
}

/* ---- 自动布局：Kahn 分层，与网页端一致 ---- */
function autoLayout() {
  const ids = nodes.value.map((n) => n.process_id);
  const layer = computeLayers(ids, edges.value);
  nodes.value.forEach((n) => {
    n.node_x = 40 + (layer[n.process_id] || 0) * (NODE_W + 90);
  });
  const byLayer: Record<number, TopoNode[]> = {};
  nodes.value.forEach((n) => {
    const l = layer[n.process_id] || 0;
    (byLayer[l] ||= []).push(n);
  });
  Object.values(byLayer).forEach((group) =>
    group.forEach((n, i) => {
      n.node_y = 40 + i * (NODE_H + 30);
    })
  );
}

/* ---- 保存 ---- */
async function save() {
  if (!product.value) return;
  const valid = new Set(nodes.value.map((n) => n.process_id));
  const before = edges.value.length;
  edges.value = edges.value.filter((e) => valid.has(e.from) && valid.has(e.to));
  if (before !== edges.value.length) {
    uni.showToast({ title: `已清理 ${before - edges.value.length} 条无效连线`, icon: "none" });
  }
  if (hasCycle(nodes.value.map((n) => n.process_id), edges.value)) {
    uni.showModal({ title: "无法保存", content: "工序拓扑存在循环依赖，请检查连线", showCancel: false });
    return;
  }
  const items = nodes.value.map((n, i) => ({
    id: n.id,
    process_id: n.process_id,
    sequence_no: i + 1,
    unit_price: String(n.unit_price || "0"),
    report_ratio: String(n.report_ratio || "1"),
    standard_work_seconds: Number(n.standard_work_seconds || 0),
    is_parallel: isParallel(n),
    is_critical: !!n.is_critical,
    is_required: n.is_required !== false,
    remark: n.remark || null,
    node_x: Math.round(n.node_x),
    node_y: Math.round(n.node_y),
  }));
  for (const [i, it] of items.entries()) {
    if (!it.process_id) {
      uni.showToast({ title: `第 ${i + 1} 道工序无效`, icon: "none" });
      return;
    }
  }
  saving.value = true;
  try {
    await request(`/products/${productId.value}/processes`, {
      method: "PUT",
      data: { version: product.value.version, items, edges: edges.value },
    });
    uni.showToast({ title: "拓扑已保存为新版本", icon: "none" });
    await load();
  } catch (e) {
    uni.showModal({ title: "保存失败", content: (e as Error).message, showCancel: false });
  } finally {
    saving.value = false;
  }
}

onLoad((query) => {
  productId.value = ((query as Record<string, string>) || {}).id || "";
  load();
});
</script>

<style scoped>
.notice {
  background: #eff6ff;
  color: #1d4ed8;
  font-size: 24rpx;
  border-radius: 12rpx;
  padding: 16rpx 20rpx;
  margin-bottom: 16rpx;
}
.link-notice {
  background: #ecfdf3;
  color: #027a48;
}
.warn-notice {
  background: #fffaeb;
  color: #b54708;
}
.toolbar {
  display: flex;
  gap: 12rpx;
  flex-wrap: wrap;
  margin-bottom: 16rpx;
}
.canvas-card {
  position: relative;
  height: 62vh;
  border: 1px solid #e4e7ec;
  border-radius: 16rpx;
  overflow: hidden;
}
.sheet-mask {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.45);
  z-index: 50;
  display: flex;
  align-items: flex-end;
}
.sheet {
  background: #fff;
  border-radius: 24rpx 24rpx 0 0;
  padding: 32rpx;
  width: 100%;
  max-height: 90vh;
  overflow-y: auto;
  box-sizing: border-box;
}
.pick-item {
  border: 1px solid #e4e7ec;
  border-radius: 12rpx;
  padding: 16rpx 20rpx;
  margin-bottom: 12rpx;
  display: flex;
  flex-direction: column;
  gap: 4rpx;
}
.pick-item.active {
  border-color: #2563eb;
  background: #eff6ff;
}
.pick-name {
  font-size: 28rpx;
  font-weight: 600;
  color: #17255f;
}
.chk {
  display: flex;
  align-items: center;
  gap: 8rpx;
  font-size: 26rpx;
  color: #17255f;
}
.chk-box {
  width: 32rpx;
  height: 32rpx;
  border: 1px solid #98a2b3;
  border-radius: 6rpx;
  text-align: center;
  line-height: 32rpx;
  font-size: 24rpx;
  color: #fff;
}
.chk-box.on {
  background: #2563eb;
  border-color: #2563eb;
}
</style>
