<template>
  <view v-if="open" class="sheet-mask" @click="onClose">
    <view class="sheet" @click.stop>
      <view class="sheet-title">{{ sheetId ? "编辑裁床单" : "新建裁床单" }}</view>

      <view v-if="!sheetId" class="field">
        <text class="field-label">裁床单号（留空自动生成）</text>
        <input class="input" v-model.trim="form.cutting_no" placeholder="可选" />
      </view>

      <view class="field">
        <text class="field-label required">业务场景</text>
        <view class="row gap8">
          <picker class="grow" :range="sceneTypeLabels" :value="sceneTypeIndex" @change="onSceneTypeChange">
            <view class="picker-box">{{ sceneTypeLabels[sceneTypeIndex] || "选择场景" }}</view>
          </picker>
          <picker class="grow" :range="sceneSubLabels" :value="sceneSubIndex" @change="sceneSubIndex = $event.detail.value">
            <view class="picker-box">{{ sceneSubLabels[sceneSubIndex] || "选择子类型" }}</view>
          </picker>
        </view>
      </view>

      <view v-if="!sheetId" class="field">
        <text class="field-label required">订单</text>
        <picker :range="projectLabels" :value="projectIndex" @change="onProjectChange">
          <view class="picker-box">{{ projectLabels[projectIndex] || "选择订单" }}</view>
        </picker>
      </view>

      <view class="field">
        <text class="field-label required">客户</text>
        <picker :range="customerLabels" :value="customerIndex" @change="customerIndex = $event.detail.value">
          <view class="picker-box">{{ customerLabels[customerIndex] || "选择客户" }}</view>
        </picker>
      </view>

      <view v-if="!sheetId" class="field">
        <text class="field-label">开裁日期（默认今天）</text>
        <picker mode="date" :value="form.cutting_date" @change="form.cutting_date = $event.detail.value">
          <view class="picker-box">{{ form.cutting_date || "选择日期" }}</view>
        </picker>
      </view>

      <view class="field">
        <text class="field-label">备注</text>
        <input class="input" v-model.trim="form.remark" placeholder="可选" />
      </view>
      <view v-if="sheetId" class="field">
        <text class="field-label">床次与扎号明细</text>
        <view class="picker-box goto-detail" @click="goDetail">维护床次行与扎号明细 ›</view>
        <text class="goto-hint">在床次区可添加/编辑床次、生成并保存扎号明细</text>
      </view>

      <view v-if="error" class="error-text">{{ error }}</view>
      <button class="btn btn-solid btn-block" :disabled="saving" @click="save">{{ saving ? "保存中…" : "保存" }}</button>
      <button class="btn btn-outline btn-block" @click="onClose">取消</button>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, reactive, computed, watch } from "vue";
import { request } from "../../utils/request";

const props = defineProps<{ open: boolean; sheetId?: string }>();
const emit = defineEmits<{ (e: "close"): void; (e: "saved", id: string): void }>();

interface Scene { scene_type: string; name?: string; subs?: { scene_sub: string; name?: string }[] }
interface Project { id: string; project_code: string; style_no?: string; product_name?: string; customer_name?: string; customer_id?: string }
interface Customer { id: string; name: string }

const form = reactive({ cutting_no: "", scene_type: "A", scene_sub: "A1", project_id: "", customer_id: "", cutting_date: "", remark: "" });
const scenes = ref<Scene[]>([]);
const projects = ref<Project[]>([]);
const customers = ref<Customer[]>([]);
const sceneTypeIndex = ref(0);
const sceneSubIndex = ref(0);
const projectIndex = ref(0);
const customerIndex = ref(0);
const saving = ref(false);
const error = ref("");
let editVersion = 0;

const sceneTypeLabels = computed(() => scenes.value.map((s) => s.name ? `${s.scene_type} ${s.name}` : s.scene_type));
const currentScene = computed(() => scenes.value[sceneTypeIndex.value] || null);
const sceneSubLabels = computed(() => (currentScene.value?.subs || []).map((sub) => sub.name ? `${sub.scene_sub} ${sub.name}` : sub.scene_sub));
const projectLabels = computed(() => projects.value.map((p) => `${p.project_code} · ${p.style_no || p.product_name || ""}${p.customer_name ? " · " + p.customer_name : ""}`));
const customerLabels = computed(() => customers.value.map((c) => c.name));

function todayISO() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}
function onClose() {
  emit("close");
}
/* 编辑态：直达详情页维护床次与扎号明细 */
function goDetail() {
  emit("close");
  uni.navigateTo({ url: `/pages/cutting/detail?id=${props.sheetId}` });
}
function onSceneTypeChange(e: { detail: { value: number } }) {
  sceneTypeIndex.value = e.detail.value;
  sceneSubIndex.value = 0;
  form.scene_type = scenes.value[sceneTypeIndex.value]?.scene_type || "A";
  form.scene_sub = scenes.value[sceneTypeIndex.value]?.subs?.[0]?.scene_sub || "";
}
function onProjectChange(e: { detail: { value: number } }) {
  projectIndex.value = e.detail.value;
  const project = projects.value[projectIndex.value];
  form.project_id = project?.id || "";
  const matched = customers.value.findIndex((c) => c.id && c.id === project?.customer_id);
  if (matched >= 0) customerIndex.value = matched;
}

async function loadOptions() {
  try {
    const [sc, pj, cu] = await Promise.all([
      request<{ items: Scene[] }>("/scenes", { silent: true }),
      request<{ items: Project[] }>("/projects", { silent: true }),
      request<{ items: Customer[] }>("/customers", { silent: true }),
    ]);
    scenes.value = sc.items || [];
    projects.value = pj.items || [];
    customers.value = cu.items || [];
  } catch {
    /* 选项加载失败在保存时兜底提示 */
  }
}

async function loadEdit() {
  if (!props.sheetId) return;
  try {
    const detail: any = await request(`/cutting-sheets/${props.sheetId}`, { silent: true });
    form.scene_type = detail.scene_type || "A";
    form.scene_sub = detail.scene_sub || "";
    form.customer_id = detail.customer_id || "";
    form.remark = detail.remark || "";
    editVersion = detail.version || 0;
    const ti = scenes.value.findIndex((s) => s.scene_type === form.scene_type);
    sceneTypeIndex.value = ti >= 0 ? ti : 0;
    const subs = scenes.value[sceneTypeIndex.value]?.subs || [];
    const si = subs.findIndex((sub) => sub.scene_sub === form.scene_sub);
    sceneSubIndex.value = si >= 0 ? si : 0;
    const ci = customers.value.findIndex((c) => c.id === form.customer_id);
    customerIndex.value = ci >= 0 ? ci : 0;
  } catch (e) {
    error.value = (e as Error).message || "载裁床单失败";
  }
}

watch(
  () => props.open,
  async (open) => {
    if (!open) return;
    error.value = "";
    form.cutting_no = "";
    form.project_id = "";
    form.cutting_date = todayISO();
    form.remark = "";
    projectIndex.value = 0;
    customerIndex.value = 0;
    sceneTypeIndex.value = 0;
    sceneSubIndex.value = 0;
    form.scene_type = "A";
    form.scene_sub = "";
    await loadOptions();
    if (props.sheetId) await loadEdit();
  }
);

/* 编辑保存需回传床次行（后端整表替换语义），从详情原样映射避免误删 */
function mapBeds(detail: any) {
  return (detail.beds || []).map((b: any) => ({
    id: b.id,
    work_order_id: b.work_order_id || "",
    project_id: b.project_id || "",
    style_no: b.style_no || "",
    style_name: b.style_name || "",
    customer_id: b.customer_id || "",
    color: b.color || "",
    bed_no: b.bed_no || "",
    marker_no: b.marker_no || "",
    fabric_layers: Number(b.fabric_layers || 0),
    cut_qty: Number(b.cut_qty || 0),
    bundle_range: b.bundle_range || "",
    size_ratio: b.size_ratio ?? [],
    cutter_id: b.cutter_id || "",
    reviewer_id: b.reviewer_id || "",
    remark: b.remark || "",
    sort_no: Number(b.sort_no || 0),
  }));
}

async function save() {
  error.value = "";
  const customer = customers.value[customerIndex.value];
  const sceneSub = (currentScene.value?.subs || [])[sceneSubIndex.value];
  if (props.sheetId) {
    saving.value = true;
    try {
      const detail: any = await request(`/cutting-sheets/${props.sheetId}`, { silent: true });
      await request(`/cutting-sheets/${props.sheetId}`, {
        method: "PATCH",
        data: {
          version: detail.version ?? editVersion,
          scene_type: form.scene_type,
          scene_sub: sceneSub?.scene_sub || form.scene_sub,
          customer_id: customer?.id || "",
          remark: form.remark,
          beds: mapBeds(detail),
        },
      });
      uni.showToast({ title: "已保存", icon: "success" });
      emit("saved", props.sheetId);
    } catch (e) {
      error.value = (e as Error).message || "保存失败";
    } finally {
      saving.value = false;
    }
    return;
  }
  const project = projects.value[projectIndex.value];
  if (!project) { error.value = "请选择订单"; return; }
  if (!sceneSub) { error.value = "请选择业务场景子类型"; return; }
  saving.value = true;
  try {
    const res = await request<{ id: string }>("/cutting-sheets", {
      method: "POST",
      data: {
        cutting_no: form.cutting_no || undefined,
        scene_type: form.scene_type,
        scene_sub: sceneSub.scene_sub,
        project_id: project.id,
        customer_id: customer?.id || "",
        cutting_date: new Date(form.cutting_date || Date.now()).getTime() * 1000,
        remark: form.remark,
        beds: [],
      },
    });
    uni.showToast({ title: "裁床单已创建", icon: "success" });
    emit("saved", res.id);
  } catch (e) {
    error.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}
</script>

<style scoped>
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 86vh; overflow-y: auto; box-sizing: border-box; }
.sheet-title { font-size: 32rpx; font-weight: 600; color: #1e293b; margin-bottom: 24rpx; }
.field { margin-bottom: 20rpx; }
.field-label { display: block; font-size: 24rpx; color: #475569; margin-bottom: 8rpx; }
.field-label.required::after { content: " *"; color: #d92d20; }
.input { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 16rpx 20rpx; font-size: 28rpx; }
.picker-box { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 16rpx 20rpx; font-size: 28rpx; color: #2d3748; }
.row { display: flex; align-items: center; }
.gap8 { gap: 16rpx; }
.grow { flex: 1; }
.error-text { color: #d92d20; font-size: 24rpx; margin: 12rpx 0; }
.btn { border-radius: 12rpx; padding: 18rpx 0; font-size: 30rpx; margin-top: 12rpx; }
.btn-solid { background: #2563eb; color: #fff; }
.btn-outline { background: #fff; color: #1d4ed8; border: 1rpx solid #2563eb; }
.btn-block { width: 100%; }
.goto-detail { color: #2563eb; }
.goto-hint { display: block; font-size: 22rpx; color: #94a3b8; margin-top: 6rpx; }
</style>
