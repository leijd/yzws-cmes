<template>
  <view class="topo-wrap">
    <movable-area class="topo-area" scale-area>
      <movable-view
        class="topo-view"
        direction="all"
        :disabled="panLocked"
        :scale="true"
        :scale-min="ZOOM_MIN"
        :scale-max="ZOOM_MAX"
        :scale-value="zoom"
        :animation="false"
        :style="{ width: contentW + 'px', height: contentH + 'px' }"
        @scale="onScale"
      >
        <view class="topo-inner" :style="{ width: contentW + 'px', height: contentH + 'px' }">
          <canvas
            canvas-id="topoEdges"
            id="topoEdges"
            class="topo-canvas"
            :style="{ width: contentW + 'px', height: contentH + 'px' }"
          />
          <!-- 透明命中层：位于连线上方、节点下方，负责连线点选与空白点击 -->
          <view class="topo-hit" @click="onAreaTap" />
          <view
            v-for="n in viewNodes"
            :key="n.key"
            class="topo-node"
            :class="{
              selected: selectedKey === n.key,
              linking: linkSourceKey === n.key,
              parallel: n.parallel,
            }"
            :style="{ left: n.x - minX + 'px', top: n.y - minY + 'px' }"
            @touchstart.stop="onNodeTouchStart(n, $event)"
            @touchmove.stop="onNodeTouchMove(n, $event)"
            @touchend.stop="onNodeTouchEnd(n, $event)"
            @longpress.stop="onNodeLongPress(n)"
          >
            <text class="node-code">{{ n.code || "　" }}</text>
            <text class="node-name">{{ n.name }}</text>
            <text class="node-meta">{{ n.meta || "　" }}</text>
            <view v-if="n.parallel" class="node-flag" />
            <text v-if="n.critical" class="node-star">★</text>
          </view>
        </view>
      </movable-view>
    </movable-area>
    <view class="topo-zoom">
      <text class="zoom-btn" @click="zoomBy(-0.1)">－</text>
      <text class="zoom-label">{{ Math.round(zoom * 100) }}%</text>
      <text class="zoom-btn" @click="zoomBy(0.1)">＋</text>
      <text class="zoom-btn" @click="zoomFit">适应</text>
      <text class="zoom-btn rotate" :class="{ active: rotation !== 0 }" @click="rotateView">⟳{{ rotation ? rotation + "°" : "" }}</text>
    </view>
  </view>
</template>

<script setup lang="ts">
import { computed, getCurrentInstance, nextTick, ref, watch } from "vue";
import {
  isBidirectionalSecondary,
  sampleCurve,
  topoEdgeGeometry,
  type Point,
  type TopoBox,
} from "../../utils/topoEdge";

/** 拓扑画布节点（视图模型）：id 用于连线端点匹配，x/y 为图形坐标（会写回后端） */
export interface TopoNodeData {
  key: string;
  id: string;
  x: number;
  y: number;
  code?: string;
  name: string;
  meta?: string;
  parallel?: boolean;
  critical?: boolean;
}

const props = withDefaults(
  defineProps<{
    nodes: TopoNodeData[];
    edges: { from: string; to: string }[];
    selectedKey?: string;
    linkSourceKey?: string;
    readonly?: boolean;
  }>(),
  { selectedKey: "", linkSourceKey: "", readonly: false }
);

const emit = defineEmits<{
  (e: "nodeTap", key: string): void;
  (e: "nodeLongPress", key: string): void;
  (e: "nodeMove", key: string, x: number, y: number): void;
  (e: "edgeTap", index: number): void;
  (e: "canvasTap"): void;
}>();

const NODE_W = 180;
const NODE_H = 72;
const ZOOM_MIN = 0.4;
const ZOOM_MAX = 2;

const zoom = ref(1);
const currentScale = ref(1);
const panLocked = ref(false);

/* ---- 视图旋转：仅显示层映射（0/90/180/270 顺时针），不改写节点保存坐标 ---- */
const rotation = ref(0);
function fwd(x: number, y: number): Point {
  if (rotation.value === 90) return { x: y, y: -x };
  if (rotation.value === 180) return { x: -x, y: -y };
  if (rotation.value === 270) return { x: -y, y: x };
  return { x, y };
}
function inv(x: number, y: number): Point {
  if (rotation.value === 90) return { x: -y, y: x };
  if (rotation.value === 180) return { x: -x, y: -y };
  if (rotation.value === 270) return { x: y, y: -x };
  return { x, y };
}
const viewNodes = computed(() => props.nodes.map((n) => ({ ...n, ...fwd(n.x, n.y) })));
function rotateView() {
  rotation.value = (rotation.value + 90) % 360;
  nextTick(() => {
    drawEdges();
    zoomFit();
  });
}

/* ---- 连线几何与画布范围 ---- */
const boxes = computed<TopoBox[]>(() =>
  viewNodes.value.map((n) => ({ id: n.id, x: n.x, y: n.y, width: NODE_W, height: NODE_H }))
);
const edgeGeoms = computed(() =>
  props.edges.map((e) => ({
    edge: e,
    geom: topoEdgeGeometry(e, boxes.value, props.edges),
    color: isBidirectionalSecondary(e, props.edges) ? "#f59e0b" : "#2563eb",
  }))
);
const edgeSamples = computed(() => edgeGeoms.value.map((g) => sampleCurve(g.geom.curve, 24)));

const minX = computed(() =>
  Math.round(Math.min(0, ...viewNodes.value.map((n) => n.x), ...edgeGeoms.value.map((g) => g.geom.minX)) - 40)
);
const minY = computed(() =>
  Math.round(Math.min(0, ...viewNodes.value.map((n) => n.y), ...edgeGeoms.value.map((g) => g.geom.minY)) - 40)
);
const contentW = computed(() =>
  Math.max(
    1,
    Math.round(
      Math.max(NODE_W, ...viewNodes.value.map((n) => n.x + NODE_W), ...edgeGeoms.value.map((g) => g.geom.maxX)) +
        120 -
        minX.value
    )
  )
);
const contentH = computed(() =>
  Math.max(
    1,
    Math.round(
      Math.max(NODE_H, ...viewNodes.value.map((n) => n.y + NODE_H), ...edgeGeoms.value.map((g) => g.geom.maxY)) +
        120 -
        minY.value
    )
  )
);

/* ---- canvas 连线绘制 ---- */
const instance = getCurrentInstance();
function drawEdges() {
  const ctx = uni.createCanvasContext("topoEdges", instance?.proxy as never);
  ctx.clearRect(0, 0, contentW.value, contentH.value);
  const ox = -minX.value;
  const oy = -minY.value;
  for (const g of edgeGeoms.value) {
    const { p0, p1, p2, p3 } = g.geom.curve;
    ctx.beginPath();
    ctx.setStrokeStyle(g.color);
    ctx.setLineWidth(2);
    ctx.moveTo(p0.x + ox, p0.y + oy);
    ctx.bezierCurveTo(p1.x + ox, p1.y + oy, p2.x + ox, p2.y + oy, p3.x + ox, p3.y + oy);
    ctx.stroke();
    /* 箭头：按末端切线角画实心三角 */
    const a = g.geom.angle;
    const size = 9;
    const left = { x: p3.x - size * Math.cos(a - 0.42), y: p3.y - size * Math.sin(a - 0.42) };
    const right = { x: p3.x - size * Math.cos(a + 0.42), y: p3.y - size * Math.sin(a + 0.42) };
    ctx.beginPath();
    ctx.setFillStyle(g.color);
    ctx.moveTo(p3.x + ox, p3.y + oy);
    ctx.lineTo(left.x + ox, left.y + oy);
    ctx.lineTo(right.x + ox, right.y + oy);
    ctx.closePath();
    ctx.fill();
  }
  ctx.draw();
}

watch(
  () => [props.nodes, props.edges],
  () => nextTick(drawEdges),
  { deep: true }
);
watch([contentW, contentH], () => nextTick(drawEdges));

/* ---- 缩放 ---- */
function onScale(e: { detail: { scale: number } }) {
  currentScale.value = e.detail.scale;
  zoom.value = e.detail.scale;
}
function zoomBy(delta: number) {
  zoom.value = Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, +(zoom.value + delta).toFixed(2)));
  currentScale.value = zoom.value;
}
function zoomFit() {
  uni
    .createSelectorQuery()
    .in(instance?.proxy as never)
    .select(".topo-area")
    .boundingClientRect((rect) => {
      const r = rect as { width: number; height: number } | null;
      if (!r || !props.nodes.length) {
        zoom.value = 1;
        currentScale.value = 1;
        return;
      }
      const z = Math.min((r.width - 20) / contentW.value, (r.height - 20) / contentH.value);
      zoom.value = Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, +z.toFixed(2)));
      currentScale.value = zoom.value;
    })
    .exec();
}
defineExpose({ zoomFit });
nextTick(() => {
  drawEdges();
  zoomFit();
});

/* ---- 节点触摸：点按 / 拖动 / 长按 ---- */
interface DragState {
  key: string;
  startX: number;
  startY: number;
  ox: number;
  oy: number;
  moved: boolean;
  longPressed: boolean;
}
let drag: DragState | null = null;

function touchPoint(e: { touches?: { clientX: number; clientY: number }[]; changedTouches?: { clientX: number; clientY: number }[] }) {
  const t = (e.touches && e.touches[0]) || (e.changedTouches && e.changedTouches[0]);
  return t ? { x: t.clientX, y: t.clientY } : null;
}

function onNodeTouchStart(n: TopoNodeData, e: unknown) {
  const p = touchPoint(e as never);
  if (!p) return;
  drag = { key: n.key, startX: p.x, startY: p.y, ox: n.x, oy: n.y, moved: false, longPressed: false };
  if (!props.readonly) panLocked.value = true;
}
function onNodeTouchMove(n: TopoNodeData, e: unknown) {
  if (!drag || drag.key !== n.key || props.readonly) return;
  const p = touchPoint(e as never);
  if (!p) return;
  const scale = currentScale.value || 1;
  const dx = (p.x - drag.startX) / scale;
  const dy = (p.y - drag.startY) / scale;
  if (!drag.moved && Math.hypot(dx, dy) < 6) return;
  drag.moved = true;
  /* 触摸坐标在旋转后的视图空间，写回前逆变换为节点的逻辑坐标（保存坐标不受旋转影响） */
  const logical = inv(drag.ox + dx, drag.oy + dy);
  emit("nodeMove", n.key, Math.max(0, Math.round(logical.x)), Math.max(0, Math.round(logical.y)));
}
function onNodeTouchEnd(n: TopoNodeData, _e?: unknown) {
  panLocked.value = false;
  if (!drag || drag.key !== n.key) return;
  const wasTap = !drag.moved && !drag.longPressed;
  drag = null;
  if (wasTap) emit("nodeTap", n.key);
}
function onNodeLongPress(n: TopoNodeData) {
  if (drag && drag.key === n.key) drag.longPressed = true;
  panLocked.value = false;
  emit("nodeLongPress", n.key);
}

/* ---- 连线命中检测：点到折线段距离 ---- */
function distToSegment(p: Point, a: Point, b: Point) {
  const abx = b.x - a.x,
    aby = b.y - a.y;
  const len2 = abx * abx + aby * aby;
  if (len2 < 1e-6) return Math.hypot(p.x - a.x, p.y - a.y);
  let t = ((p.x - a.x) * abx + (p.y - a.y) * aby) / len2;
  t = Math.max(0, Math.min(1, t));
  return Math.hypot(p.x - (a.x + t * abx), p.y - (a.y + t * aby));
}

function onAreaTap(e: unknown) {
  const detail = (e as { detail: { x: number; y: number } }).detail;
  uni
    .createSelectorQuery()
    .in(instance?.proxy as never)
    .select(".topo-inner")
    .boundingClientRect((rect) => {
      const r = rect as { left: number; top: number; width: number } | null;
      if (!r) return;
      const scale = r.width / contentW.value || 1;
      const gx = (detail.x - r.left) / scale + minX.value;
      const gy = (detail.y - r.top) / scale + minY.value;
      const p = { x: gx, y: gy };
      let best = -1;
      let bestDist = 16;
      edgeSamples.value.forEach((pts, i) => {
        for (let k = 1; k < pts.length; k++) {
          const d = distToSegment(p, pts[k - 1], pts[k]);
          if (d < bestDist) {
            bestDist = d;
            best = i;
          }
        }
      });
      if (best >= 0) emit("edgeTap", best);
      else emit("canvasTap");
    })
    .exec();
}
</script>

<style scoped>
.topo-wrap {
  position: relative;
  width: 100%;
  height: 100%;
  min-height: 400rpx;
}
.topo-area {
  width: 100%;
  height: 100%;
  background-color: #fbfdff;
  border-radius: 16rpx;
  overflow: hidden;
}
.topo-view {
  overflow: visible;
}
.topo-inner {
  position: relative;
  background-image: radial-gradient(#dbe4f5 1px, transparent 1px);
  background-size: 18px 18px;
}
.topo-canvas {
  position: absolute;
  left: 0;
  top: 0;
}
.topo-hit {
  position: absolute;
  left: 0;
  top: 0;
  right: 0;
  bottom: 0;
}
.topo-node {
  position: absolute;
  width: 180px;
  height: 72px;
  background: #fff;
  border: 1.5px solid #98a2b3;
  border-radius: 8px;
  box-sizing: border-box;
  padding: 8px 10px;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  box-shadow: 0 2px 4px rgba(16, 24, 40, 0.08);
}
.topo-node.parallel {
  border-color: #f79009;
  border-width: 2px;
}
.topo-node.selected {
  border-color: #2563eb;
  border-width: 2.5px;
}
.topo-node.linking {
  border-color: #12b76a;
  border-width: 2.5px;
  border-style: dashed;
}
.node-code {
  font-size: 12px;
  color: #667085;
  line-height: 1.2;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.node-name {
  font-size: 15px;
  font-weight: 700;
  color: #17255f;
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.node-meta {
  font-size: 12px;
  color: #475467;
  line-height: 1.2;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.node-flag {
  position: absolute;
  right: 7px;
  top: 7px;
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: #f79009;
}
.node-star {
  position: absolute;
  right: 20px;
  top: 4px;
  font-size: 13px;
  color: #f79009;
}
.topo-zoom {
  position: absolute;
  right: 16rpx;
  bottom: 16rpx;
  display: flex;
  align-items: center;
  gap: 4rpx;
  background: rgba(255, 255, 255, 0.92);
  border: 1px solid #e4e7ec;
  border-radius: 999rpx;
  padding: 6rpx 12rpx;
  box-shadow: 0 4rpx 16rpx rgba(16, 24, 40, 0.12);
}
.zoom-btn {
  font-size: 26rpx;
  color: #2563eb;
  padding: 6rpx 16rpx;
}
.zoom-label {
  font-size: 22rpx;
  color: #475467;
  min-width: 64rpx;
  text-align: center;
}
.zoom-btn.rotate.active {
  color: #fff;
  background: #2563eb;
  border-radius: 999rpx;
}
</style>
