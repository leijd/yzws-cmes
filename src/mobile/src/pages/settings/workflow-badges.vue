<template>
  <BrandNavBar title="待办配置" />
  <view class="page">
    <view v-if="loading" class="empty">加载中…</view>
    <template v-else>
      <view class="card">
        <view class="row between">
          <view class="col grow">
            <text class="title">{{ currentFlow?.name || "生产管理待办流" }}</text>
            <text class="muted">{{ currentFlow?.code || "" }} · {{ currentFlow?.status === "active" ? "启用" : "停用" }} · 上一步完成后相关角色在对应菜单看到待办气泡</text>
          </view>
        </view>
        <view v-if="flows.length > 1" class="field" style="margin-top: 16rpx">
          <text class="field-label">流程</text>
          <picker :range="flowNames" :value="flowIndex" @change="onFlowChange">
            <view class="picker-box">{{ currentFlow?.name || "选择流程" }}</view>
          </picker>
        </view>
      </view>

      <view v-if="!canWrite" class="notice">当前账号没有「settings:write」权限，只能查看不能编辑。</view>
      <view v-if="linkMode" class="notice link-notice">连线模式：先点起点环节，再依次点多个目标环节建立并行连线（允许回路，如返工）；再次点起点或点「退出连线」结束。</view>

      <view class="toolbar">
        <button class="btn btn-outline btn-sm" :disabled="!canWrite || !currentFlowID" @click="openPicker">＋ 添加环节</button>
        <button class="btn btn-outline btn-sm" :disabled="!canWrite || !nodes.length" @click="autoLayout">自动布局</button>
        <button class="btn btn-sm" :class="linkMode ? 'btn-solid' : 'btn-outline'" :disabled="!canWrite" @click="toggleLinkMode">{{ linkMode ? "退出连线" : "连线" }}</button>
        <button class="btn btn-solid btn-sm" :disabled="!canWrite || saving" @click="save">{{ saving ? "保存中…" : "保存配置" }}</button>
      </view>

      <view class="canvas-card">
        <TopoCanvas
          :nodes="canvasNodes"
          :edges="topoEdges"
          :selected-key="selectedKey"
          :link-source-key="linkSourceKey"
          :readonly="!canWrite"
          @node-tap="onNodeTap"
          @node-long-press="onNodeLongPress"
          @node-move="onNodeMove"
          @edge-tap="onEdgeTap"
          @canvas-tap="onCanvasTap"
        />
        <view v-if="!nodes.length" class="empty">暂无环节，点击「＋ 添加环节」从生产管理菜单中选择</view>
      </view>
      <view class="row between" style="margin-top: 12rpx">
        <text class="muted">共 {{ nodes.length }} 个环节 · {{ topoEdges.length }} 条连线</text>
        <text class="muted">点按查看属性 · 长按更多操作 · 双指缩放拖动 · ⟳ 旋转视图</text>
      </view>
    </template>

    <!-- 添加环节 -->
    <view v-if="pickerOpen" class="sheet-mask" @click="pickerOpen = false">
      <view class="sheet" @click.stop>
        <view class="row between" style="margin-bottom: 16rpx">
          <text class="title">添加流程环节（可多选）</text>
          <text class="muted">已选 {{ pickerSelected.length }}</text>
        </view>
        <input class="input" v-model="pickerKeyword" placeholder="检索菜单名称或路径" style="margin-bottom: 16rpx" />
        <scroll-view scroll-y style="max-height: 50vh">
          <view
            v-for="m in pickerItems"
            :key="m.path"
            class="pick-item"
            :class="{ active: pickerSelected.includes(m.path) }"
            @click="togglePick(m.path)"
          >
            <text class="pick-name">{{ m.label }}</text>
            <text class="muted">{{ m.path }}</text>
          </view>
          <view v-if="!pickerItems.length" class="empty">没有可添加的菜单项</view>
        </scroll-view>
        <button class="btn btn-solid btn-block" style="margin-top: 16rpx" :disabled="!pickerSelected.length" @click="confirmPicker">添加所选（{{ pickerSelected.length }}）</button>
      </view>
    </view>

    <!-- 环节属性 -->
    <view v-if="inspectorOpen && currentNode" class="sheet-mask" @click="closeInspector">
      <view class="sheet" @click.stop>
        <view class="row between" style="margin-bottom: 16rpx">
          <text class="title">环节属性 · {{ nodeLabel(currentNode) }}</text>
          <text class="muted" @click="closeInspector">关闭</text>
        </view>
        <view class="field">
          <text class="field-label">菜单</text>
          <view class="picker-box">{{ nodeLabel(currentNode) }}（{{ currentNode.step.menu_path }}）</view>
        </view>
        <view class="field">
          <text class="field-label">权限码</text>
          <input class="input" v-model.trim="currentNode.step.permission_code" :disabled="!canWrite" placeholder="inventory:receipt" />
        </view>
        <view class="field">
          <text class="field-label">相关角色编码（逗号分隔）</text>
          <input class="input" :value="rolesText(currentNode)" :disabled="!canWrite" placeholder="warehouse,group_leader" @input="setRoles(currentNode!, $event)" />
        </view>
        <view class="field">
          <text class="field-label">触发事件</text>
          <input class="input" v-model.trim="currentNode.step.trigger_event" :disabled="!canWrite" placeholder="project.confirmed" />
        </view>
        <view class="row gap8" style="margin: 8rpx 0 16rpx">
          <view class="chk" @click="canWrite && (currentNode!.step.enabled = !currentNode!.step.enabled)">
            <text class="chk-box" :class="{ on: currentNode.step.enabled }">{{ currentNode.step.enabled ? "✓" : "" }}</text>
            <text>启用</text>
          </view>
          <text class="muted">计数：{{ countRuleText(currentNode) }}</text>
        </view>

        <view class="section-title">后续环节（可多选，勾选多个即并行）</view>
        <scroll-view scroll-y style="max-height: 30vh">
          <view
            v-for="other in nodes.filter((x) => x.key !== currentNode!.key)"
            :key="other.key"
            class="next-item"
            @click="toggleNextStep(currentNode!, other)"
          >
            <text class="chk-box" :class="{ on: hasEdge(currentNode!.step.id, other.step.id) }">{{ hasEdge(currentNode!.step.id, other.step.id) ? "✓" : "" }}</text>
            <text class="next-name">{{ nodeLabel(other) }}</text>
            <text class="muted">{{ other.step.menu_path }}</text>
          </view>
          <view v-if="nodes.length <= 1" class="empty">暂无其他环节</view>
        </scroll-view>
        <text class="muted" style="display: block; margin: 8rpx 0 16rpx">并行/汇合由连线自动识别；允许回路（如返工）。</text>
        <button v-if="canWrite" class="btn btn-danger btn-block" @click="removeCurrentNode">删除该环节</button>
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
import { computeLayers } from "../../utils/topoEdge";
import { productionMenuItems, type ProductionMenuItem } from "../../utils/productionMenu";

interface Flow {
  id: string;
  code: string;
  name: string;
  status: string;
  sort_no: number;
}
interface Step {
  id: string;
  flow_id: string;
  step_code: string;
  name: string;
  menu_path: string;
  permission_code: string;
  recipient_role_codes: string[];
  count_kind: string;
  trigger_event: string;
  enabled: boolean;
  sort_no: number;
  node_x: number;
  node_y: number;
}
interface Edge {
  id: string;
  flow_id: string;
  from_step_id: string;
  to_step_id: string;
}
interface TopoNode {
  key: string;
  step: Step;
}

const NODE_W = 180;
const NODE_H = 72;

const canWrite = computed(() => auth.hasPerm("settings:write"));

const loading = ref(false);
const saving = ref(false);
const flows = ref<Flow[]>([]);
const steps = ref<Step[]>([]);
const edges = ref<Edge[]>([]);
const currentFlowID = ref("");

const nodes = ref<TopoNode[]>([]);
const topoEdges = ref<{ from: string; to: string }[]>([]);
const selectedKey = ref("");
const linkSourceKey = ref("");
const linkMode = ref(false);
const inspectorOpen = ref(false);

let keySeq = 0;
let stepSeq = 0;
function newKey() {
  return `n-${Date.now()}-${++keySeq}`;
}
function newStepId() {
  return `wbs-${Date.now()}-${++stepSeq}-${Math.random().toString(36).slice(2, 6)}`;
}

const countKinds: [string, string][] = [
  ["none", ""],
  ["material_issue_pending_confirm", "待确认领料（material_issue）"],
  ["project_confirmed_pending_receipt", "已确认订单待入库（project）"],
  ["project_confirmed_pending_cutting", "已确认订单待裁床（cutting_sheet）"],
  ["project_confirmed_pending_process", "已确认订单待配置工序（product_process）"],
  ["material_receipt_draft", "待提交入库单（material_receipt）"],
  ["report_pending_review", "待审核报工（work_report）"],
];
function countRuleText(n: TopoNode): string {
  if (!n.step.count_kind || n.step.count_kind === "none") return "自动计数";
  return countKinds.find((k) => k[0] === n.step.count_kind)?.[1] || n.step.count_kind;
}

const flowNames = computed(() => flows.value.map((f) => f.name));
const flowIndex = computed(() => Math.max(0, flows.value.findIndex((f) => f.id === currentFlowID.value)));
const currentFlow = computed(() => flows.value.find((f) => f.id === currentFlowID.value) || null);
const currentNode = computed(() => nodes.value.find((n) => n.key === selectedKey.value) || null);

function menuByPath(path: string): ProductionMenuItem | undefined {
  return productionMenuItems.find((m) => m.path === path);
}
function nodeLabel(n: TopoNode | null | undefined) {
  if (!n) return "—";
  return n.step.name || menuByPath(n.step.menu_path)?.label || n.step.step_code || "环节";
}
function isParallel(n: TopoNode) {
  const out = topoEdges.value.filter((e) => e.from === n.step.id).length;
  const inc = topoEdges.value.filter((e) => e.to === n.step.id).length;
  return out > 1 || inc > 1;
}
const canvasNodes = computed<TopoNodeData[]>(() =>
  nodes.value.map((n) => ({
    key: n.key,
    id: n.step.id,
    x: n.step.node_x,
    y: n.step.node_y,
    code: n.step.menu_path || "未关联菜单",
    name: nodeLabel(n),
    meta: `${n.step.permission_code || "—"} · ${countRuleText(n)}`,
    parallel: isParallel(n),
  }))
);

async function load() {
  loading.value = true;
  try {
    const res = await request<{ flows: Flow[]; steps: Step[]; edges: Edge[] }>("/workflow-badge-config", {
      silent: true,
    });
    flows.value = res.flows || [];
    steps.value = res.steps || [];
    edges.value = res.edges || [];
    if (!flows.value.some((f) => f.id === currentFlowID.value)) {
      currentFlowID.value = flows.value.find((f) => f.status === "active")?.id || flows.value[0]?.id || "";
    }
    syncTopo();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}
function syncTopo() {
  selectedKey.value = "";
  linkSourceKey.value = "";
  inspectorOpen.value = false;
  nodes.value = steps.value
    .filter((s) => s.flow_id === currentFlowID.value)
    .map((s) => ({ key: newKey(), step: s }));
  topoEdges.value = edges.value
    .filter((e) => e.flow_id === currentFlowID.value)
    .map((e) => ({ from: e.from_step_id, to: e.to_step_id }));
  if (nodes.value.length && nodes.value.every((n) => !n.step.node_x && !n.step.node_y)) autoLayout();
}
function onFlowChange(e: { detail: { value: number | string } }) {
  const f = flows.value[Number(e.detail.value)];
  if (!f) return;
  currentFlowID.value = f.id;
  syncTopo();
}

/* ---- 添加环节 ---- */
const pickerOpen = ref(false);
const pickerKeyword = ref("");
const pickerSelected = ref<string[]>([]);
const pickerItems = computed(() => {
  const kw = pickerKeyword.value.trim().toLowerCase();
  const used = new Set(nodes.value.map((n) => n.step.menu_path));
  return productionMenuItems.filter(
    (m) => !used.has(m.path) && (!kw || m.label.toLowerCase().includes(kw) || m.path.toLowerCase().includes(kw))
  );
});
function openPicker() {
  if (!currentFlowID.value) {
    uni.showToast({ title: "暂无可用流程", icon: "none" });
    return;
  }
  pickerKeyword.value = "";
  pickerSelected.value = [];
  pickerOpen.value = true;
}
function togglePick(path: string) {
  const i = pickerSelected.value.indexOf(path);
  if (i >= 0) pickerSelected.value.splice(i, 1);
  else pickerSelected.value.push(path);
}
function confirmPicker() {
  const startX = nodes.value.length ? Math.min(...nodes.value.map((n) => n.step.node_x)) : 40;
  const startY = nodes.value.length ? Math.max(...nodes.value.map((n) => n.step.node_y)) + NODE_H + 30 : 40;
  pickerSelected.value.forEach((path, i) => {
    const m = menuByPath(path);
    if (!m) return;
    const step: Step = {
      id: newStepId(),
      flow_id: currentFlowID.value,
      step_code: path,
      name: m.label,
      menu_path: m.path,
      permission_code: (m.permission || "").split(",")[0] || "",
      recipient_role_codes: [],
      count_kind: "none",
      trigger_event: "",
      enabled: true,
      sort_no: steps.value.length + 1,
      node_x: startX,
      node_y: startY + i * (NODE_H + 24),
    };
    nodes.value.push({ key: newKey(), step });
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
  const actions = canWrite.value ? ["查看/编辑属性", "设为连线起点", "删除该环节"] : ["查看/编辑属性"];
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
  n.step.node_x = x;
  n.step.node_y = y;
}
function onEdgeTap(index: number) {
  const e = topoEdges.value[index];
  if (!e) return;
  const from = nodeLabel(nodes.value.find((n) => n.step.id === e.from) || null);
  const to = nodeLabel(nodes.value.find((n) => n.step.id === e.to) || null);
  if (!canWrite.value) {
    uni.showToast({ title: `${from} → ${to}`, icon: "none" });
    return;
  }
  uni.showActionSheet({
    itemList: [`删除连线 ${from} → ${to}`],
    success: (res) => {
      if (res.tapIndex === 0) topoEdges.value.splice(index, 1);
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
    uni.showToast({ title: `起点：${nodeLabel(to)}，请点目标环节`, icon: "none" });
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
  if (from.step.id === to.step.id) {
    uni.showToast({ title: "不能连接自身", icon: "none" });
    return;
  }
  if (hasEdge(from.step.id, to.step.id)) {
    uni.showToast({ title: "该连线已存在", icon: "none" });
    return;
  }
  topoEdges.value.push({ from: from.step.id, to: to.step.id });
  uni.showToast({ title: `已连接 ${nodeLabel(from)} → ${nodeLabel(to)}`, icon: "none" });
}

/* ---- 属性面板 ---- */
function closeInspector() {
  inspectorOpen.value = false;
}
function rolesText(n: TopoNode) {
  return (n.step.recipient_role_codes || []).join(",");
}
function setRoles(n: TopoNode, e: unknown) {
  const value = (e as { detail: { value: string } }).detail.value;
  n.step.recipient_role_codes = value
    .split(",")
    .map((v) => v.trim())
    .filter(Boolean);
}
function hasEdge(from: string, to: string) {
  return topoEdges.value.some((e) => e.from === from && e.to === to);
}
function toggleNextStep(fromNode: TopoNode, toNode: TopoNode) {
  if (!canWrite.value) {
    uni.showToast({ title: "没有配置写入权限", icon: "none" });
    return;
  }
  const from = fromNode.step.id;
  const to = toNode.step.id;
  if (hasEdge(from, to)) {
    topoEdges.value = topoEdges.value.filter((e) => !(e.from === from && e.to === to));
  } else {
    topoEdges.value.push({ from, to });
  }
}
function removeCurrentNode() {
  const n = currentNode.value;
  if (!n) return;
  nodes.value = nodes.value.filter((x) => x.key !== n.key);
  topoEdges.value = topoEdges.value.filter((e) => e.from !== n.step.id && e.to !== n.step.id);
  inspectorOpen.value = false;
  if (linkSourceKey.value === n.key) linkSourceKey.value = "";
}

/* ---- 自动布局：Kahn 分层；环中节点统一放末列，与网页端一致 ---- */
function autoLayout() {
  const ids = nodes.value.map((n) => n.step.id);
  const layer = computeLayers(ids, topoEdges.value);
  nodes.value.forEach((n) => {
    n.step.node_x = 40 + (layer[n.step.id] || 0) * (NODE_W + 90);
  });
  const byLayer: Record<number, TopoNode[]> = {};
  nodes.value.forEach((n) => {
    const l = layer[n.step.id] || 0;
    (byLayer[l] ||= []).push(n);
  });
  Object.values(byLayer).forEach((group) =>
    group.forEach((n, i) => {
      n.step.node_y = 40 + i * (NODE_H + 30);
    })
  );
}

/* ---- 保存：把拓扑写回三表（全量）；允许循环拓扑 ---- */
async function save() {
  saving.value = true;
  try {
    flows.value.forEach((f) => {
      if (!f.id) f.id = `wbf-${Date.now()}-${f.code}`;
    });
    if (currentFlowID.value && !flows.value.some((f) => f.id === currentFlowID.value)) {
      currentFlowID.value = flows.value[0]?.id || "";
    }
    const topoStepIDs = new Set(nodes.value.map((n) => n.step.id));
    const currentStepIDs = new Set(steps.value.filter((s) => s.flow_id === currentFlowID.value).map((s) => s.id));
    const removed = [...currentStepIDs].filter((id) => !topoStepIDs.has(id));
    nodes.value.forEach((n, i) => {
      if (!n.step.id) n.step.id = newStepId();
      n.step.flow_id = currentFlowID.value;
      n.step.sort_no = i + 1;
      n.step.node_x = Math.round(n.step.node_x);
      n.step.node_y = Math.round(n.step.node_y);
      const idx = steps.value.findIndex((s) => s.id === n.step.id);
      if (idx >= 0) steps.value[idx] = n.step;
      else steps.value.push(n.step);
    });
    if (removed.length) steps.value = steps.value.filter((s) => !removed.includes(s.id));
    edges.value = edges.value.filter((e) => e.flow_id !== currentFlowID.value);
    topoEdges.value.forEach((e) =>
      edges.value.push({ id: "", flow_id: currentFlowID.value, from_step_id: e.from, to_step_id: e.to })
    );
    await request("/workflow-badge-config", {
      method: "PUT",
      data: { flows: flows.value, steps: steps.value, edges: edges.value },
    });
    uni.showToast({ title: "流程拓扑已保存", icon: "none" });
    await load();
  } catch (e) {
    uni.showModal({ title: "保存失败", content: (e as Error).message, showCancel: false });
  } finally {
    saving.value = false;
  }
}

onLoad(() => {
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
  flex: none;
}
.chk-box.on {
  background: #2563eb;
  border-color: #2563eb;
}
.section-title {
  font-size: 24rpx;
  font-weight: 700;
  color: #41537e;
  margin: 8rpx 0 12rpx;
}
.next-item {
  display: flex;
  align-items: center;
  gap: 12rpx;
  padding: 12rpx 4rpx;
  border-bottom: 1px solid #f2f4f7;
}
.next-name {
  flex: 1;
  font-size: 26rpx;
  color: #17255f;
}
</style>
