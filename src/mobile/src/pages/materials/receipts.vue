<template>
  <BrandNavBar title="物料入库" />
  <view class="page">
    <view class="row between" style="margin-bottom: 20rpx">
      <view class="title">物料入库</view>
      <button class="btn btn-solid btn-sm" @click="openCreate">＋ 新建入库单</button>
    </view>

    <view v-if="loading && !items.length" class="empty">加载中…</view>
    <view v-else-if="!items.length" class="empty">暂无入库单</view>

    <view v-for="r in items" :key="r.id" class="card">
      <view class="row between">
        <view class="col grow">
          <view class="row gap8">
            <text class="title" style="font-size: 28rpx">{{ r.receipt_no }}</text>
            <text class="tag" :class="statusCls(r.status)">{{ statusText(r.status) }}{{ r.custody ? "·代管" : "" }}</text>
          </view>
          <text class="muted">{{ r.customer_name || r.project_code || "—" }} · {{ r.style_no || r.product_code || "" }} {{ r.product_name || "" }}</text>
        </view>
      </view>
      <view class="row between" style="margin-top: 14rpx">
        <text class="muted">来料 {{ fmtQty(r.received_total) }} · 合格 {{ fmtQty(r.pass_total) }} · 金额 {{ fmtMoney(r.amount_total) }}</text>
        <text class="muted">{{ r.supplier_name || "未指定供应商" }}</text>
      </view>
      <view class="actions">
        <button class="btn btn-outline btn-sm" @click="openDetail(r)">明细</button>
        <button v-if="r.status === 'draft'" class="btn btn-solid btn-sm" @click="submit(r)">提交入库</button>
        <button v-if="r.status === 'draft'" class="btn btn-danger btn-sm" @click="remove(r)">删除</button>
        <button v-if="r.status === 'submitted'" class="btn btn-danger btn-sm" @click="reverse(r)">冲销</button>
      </view>
    </view>

    <!-- 明细弹层 -->
    <view v-if="detailSheet" class="sheet-mask" @click="detailSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">入库明细 · {{ detail?.header?.receipt_no }}</view>
        <view v-if="detailLoading" class="empty">加载中…</view>
        <template v-else-if="detail">
          <view class="detail-summary">
            <view v-for="row in detailSummaryRows" :key="row.label" class="summary-row">
              <text class="summary-label">{{ row.label }}</text>
              <text class="summary-value">{{ row.value || "—" }}</text>
            </view>
          </view>
          <view class="section-title" style="margin: 20rpx 0 12rpx">入库明细</view>
          <view v-for="l in detail.lines" :key="l.id" class="list-row" style="align-items: flex-start">
            <view class="grow">
              <text class="title" style="font-size: 28rpx">{{ l.material_name || l.material_id }}</text>
              <text class="muted">{{ l.material_code || l.material_id }} · {{ l.specification || "无规格" }} · {{ l.unit }}</text>
              <text class="muted">来料 {{ fmtQty(l.received_qty) }} · 合格 {{ fmtQty(l.pass_qty) }} · 实收 {{ fmtQty(l.accepted_qty) }} · 单价 {{ fmtMoney(l.unit_price) }}</text>
              <text v-if="l.iqc_result" class="muted">IQC：{{ iqcText(l.iqc_result) }}{{ l.inspector_name ? `（${l.inspector_name}）` : "" }}</text>
            </view>
            <button v-if="!l.iqc_result" class="btn btn-outline btn-sm" @click="openIqc(l)">IQC</button>
          </view>
        </template>
      </view>
    </view>

    <!-- IQC 弹层 -->
    <view v-if="iqcSheet" class="sheet-mask" @click="iqcSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">来料检验 IQC</view>
        <view class="chips">
          <view v-for="r in iqcResults" :key="r.value" class="chip" :class="{ on: iqcResult === r.value }" @click="iqcResult = r.value">{{ r.label }}</view>
        </view>
        <view class="field">
          <text class="field-label">缺陷描述（不通过/让步时填写）</text>
          <input class="input" v-model.trim="iqcDefect" placeholder="可选" />
        </view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveIqc">{{ saving ? "提交中…" : "提交检验结果" }}</button>
      </view>
    </view>

    <!-- 新建入库单 -->
    <view v-if="createSheet" class="sheet-mask" @click="createSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">新建入库单</view>
        <view class="field">
          <text class="field-label">入库单号</text>
          <input class="input" v-model.trim="form.receipt_no" placeholder="留空自动生成" />
        </view>
        <view class="field">
          <text class="field-label">项目号</text>
          <picker :range="projectLabels" :value="projectIndex" @change="onProjectChange">
            <view class="picker-box">{{ projectLabels[projectIndex] || "选择订单项目（可选）" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">客户</text>
          <picker :range="customerLabels" :value="customerIndex" @change="customerIndex = $event.detail.value">
            <view class="picker-box">{{ customerLabels[customerIndex] || "选择客户（可选）" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">产品名称</text>
          <input class="input" v-model.trim="form.product_name" placeholder="产品名称" />
        </view>
        <view class="field">
          <text class="field-label">产品款号</text>
          <input class="input" v-model.trim="form.style_no" placeholder="款号" />
        </view>
        <view class="field">
          <text class="field-label">款式</text>
          <input class="input" v-model.trim="form.style_name" placeholder="款式名称" />
        </view>
        <view class="field">
          <text class="field-label required">仓库</text>
          <view class="row gap8">
            <picker class="grow" :range="warehouseNames" :value="warehouseIndex" @change="warehouseIndex = $event.detail.value">
              <view class="picker-box">{{ warehouseNames[warehouseIndex] || "选择仓库" }}</view>
            </picker>
            <text class="mini-btn" @click="openQuickCreate('warehouse')">＋新增</text>
          </view>
        </view>
        <view class="field">
          <text class="field-label required">供应商</text>
          <view class="row gap8">
            <picker class="grow" :range="supplierNames" :value="supplierIndex" @change="supplierIndex = $event.detail.value">
              <view class="picker-box">{{ supplierNames[supplierIndex] || "选择供应商" }}</view>
            </picker>
            <text class="mini-btn" @click="openQuickCreate('supplier')">＋新增</text>
          </view>
        </view>

        <view class="divider"></view>
        <view class="row between" style="margin-bottom: 12rpx">
          <text class="section-title" style="margin: 0">入库明细</text>
          <view class="row gap8">
            <button class="btn btn-outline btn-sm" @click="openRecentMaterials">供应商最近物料</button>
            <button class="btn btn-outline btn-sm" @click="addLine">＋ 添加行</button>
          </view>
        </view>
        <view v-for="(line, i) in form.lines" :key="i" class="line-card">
          <view class="row between" style="margin-bottom: 8rpx">
            <text class="muted">第 {{ i + 1 }} 行</text>
            <text v-if="form.lines.length > 1" class="remove" @click="form.lines.splice(i, 1)">删除</text>
          </view>
          <view class="field">
            <text class="field-label required">物料</text>
            <view class="row gap8">
              <input class="input grow" v-model.trim="line.material_id" placeholder="物料编码/名称，可手填" />
              <text class="mini-btn" @click="openMaterialPick(i)">选择</text>
            </view>
            <text v-if="line.material_name" class="muted">{{ line.material_name }}{{ line.specification ? " · " + line.specification : "" }}{{ line.unit ? " · " + line.unit : "" }}</text>
          </view>
          <view class="row gap8">
            <view class="field grow">
              <text class="field-label required">来料数</text>
              <input class="input" v-model="line.received_qty" type="digit" />
            </view>
            <view class="field grow">
              <text class="field-label">不合格数</text>
              <input class="input" v-model="line.reject_qty" type="digit" placeholder="0" />
            </view>
          </view>
          <view class="row gap8">
            <view class="field grow">
              <text class="field-label">合格数</text>
              <view class="computed-box">{{ linePass(line) }}</view>
            </view>
            <view class="field grow">
              <text class="field-label">实收数</text>
              <view class="row gap8">
                <input class="input grow" v-model="line.accepted_qty" type="digit" placeholder="默认同合格" />
                <text class="accept-all" @click="line.accepted_qty = line.received_qty">全收</text>
              </view>
            </view>
          </view>
          <view class="row gap8">
            <view class="field grow">
              <text class="field-label">颜色/色号</text>
              <input class="input" v-model.trim="line.color_no" placeholder="可选" />
            </view>
            <view class="field grow">
              <text class="field-label">缸号</text>
              <input class="input" v-model.trim="line.batch_no" placeholder="可选" />
            </view>
          </view>
          <view class="row gap8">
            <view class="field grow">
              <text class="field-label">单价</text>
              <input class="input" v-model="line.unit_price" type="digit" placeholder="0" />
            </view>
            <view class="field grow">
              <text class="field-label">床号</text>
              <input class="input" v-model.trim="line.bed_no" placeholder="可选" />
            </view>
          </view>
          <view class="field">
            <text class="field-label">备注（差异说明）</text>
            <input class="input" v-model.trim="line.remark" placeholder="实收小于合格时必填" />
          </view>
        </view>
        <view v-if="formError" class="error-text">{{ formError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveCreate">{{ saving ? "保存中…" : "保存入库单" }}</button>
      </view>
    </view>

    <!-- 物料选择（按物料类型分组） -->
    <view v-if="materialSheet" class="sheet-mask" @click="materialSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 20rpx">选择物料</view>
        <input class="input" v-model.trim="materialKeyword" placeholder="搜索物料名称/编码" />
        <scroll-view scroll-y style="max-height: 55vh; margin-top: 16rpx">
          <view v-for="group in materialGroups" :key="group.type" style="margin-bottom: 16rpx">
            <text class="group-title">{{ group.type }}</text>
            <view v-for="m in group.items" :key="m.id" class="pick-row" @click="pickMaterial(m)">
              <text class="grow">{{ m.name }}<text class="muted" v-if="m.specification">（{{ m.specification }}{{ m.unit ? " · " + m.unit : "" }}）</text></text>
              <text class="muted">{{ m.code }}</text>
            </view>
          </view>
          <view v-if="!materialGroups.length" class="empty">没有匹配的物料</view>
        </scroll-view>
      </view>
    </view>

    <!-- 供应商最近物料（多选生成多行明细） -->
    <view v-if="recentSheet" class="sheet-mask" @click="recentSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 20rpx">供应商最近物料</view>
        <scroll-view scroll-y style="max-height: 55vh">
          <label v-for="m in recentMaterials" :key="m.material_id" class="pick-row">
            <checkbox :checked="recentSelected.includes(m.material_id)" @click="toggleRecent(m.material_id)" />
            <text class="grow">{{ m.name }}<text class="muted" v-if="m.specification">（{{ m.specification }}{{ m.unit ? " · " + m.unit : "" }}）</text></text>
          </label>
          <view v-if="!recentMaterials.length" class="empty">该供应商暂无最近物料</view>
        </scroll-view>
        <button class="btn btn-solid btn-block" :disabled="!recentSelected.length" @click="addRecentLines">添加所选（{{ recentSelected.length }}）生成明细</button>
      </view>
    </view>

    <!-- 仓库/供应商快捷新增 -->
    <view v-if="qcSheet" class="sheet-mask" @click="qcSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 20rpx">新增{{ qcType === "warehouse" ? "仓库" : "供应商" }}</view>
        <view class="field">
          <text class="field-label required">名称</text>
          <input class="input" v-model.trim="qcName" :placeholder="qcType === 'warehouse' ? '如 A厂成品仓' : '如 理想集团衣料部'" />
        </view>
        <view v-if="qcError" class="error-text">{{ qcError }}</view>
        <button class="btn btn-solid btn-block" :disabled="qcSaving" @click="saveQuickCreate">{{ qcSaving ? "保存中…" : "保存并选用" }}</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { fmtDate } from "../../utils/format";

interface ReceiptItem {
  id: string; receipt_no: string; receipt_date: number; status: string; version: number;
  project_id: string; project_code: string; product_code: string; product_name: string;
  customer_name?: string; style_no?: string; style_name?: string;
  supplier_name?: string; warehouse_name?: string; receiver_name?: string;
  line_count: number; received_total: string; pass_total: string; amount_total: string;
  custody?: boolean;
}

interface ReceiptLine {
  id: string; material_id: string; material_code: string; material_name: string;
  specification?: string; unit: string; bed_no?: string; received_qty: string; pass_qty: string;
  accepted_qty: string; unit_price: string; iqc_result?: string; inspector_name?: string;
}

interface ReceiptDetail {
  header: Record<string, unknown>;
  lines: ReceiptLine[];
}

interface LineForm {
  material_id: string;
  material_name?: string;
  specification?: string;
  unit?: string;
  received_qty: string;
  reject_qty: string;
  accepted_qty: string;
  unit_price: string;
  bed_no: string;
  color_no?: string;
  batch_no?: string;
  remark?: string;
}
function emptyLine(): LineForm {
  return { material_id: "", received_qty: "", reject_qty: "0", accepted_qty: "", unit_price: "", bed_no: "", color_no: "", batch_no: "", remark: "" };
}

const items = ref<ReceiptItem[]>([]);
const loading = ref(false);
const saving = ref(false);

const customers = ref<{ id: string; name: string }[]>([]);
const customerLabels = computed(() => customers.value.map((c) => c.name));
const customerIndex = ref(0);
const warehouses = ref<{ id: string; name: string }[]>([]);
const warehouseNames = computed(() => warehouses.value.map((w) => w.name));
const warehouseIndex = ref(0);
const suppliers = ref<{ id: string; name: string }[]>([]);
const supplierNames = computed(() => suppliers.value.map((s) => s.name));
const supplierIndex = ref(0);

const createSheet = ref(false);
const formError = ref("");
const form = ref({ receipt_no: "", project_id: "", customer_id: "", product_name: "", style_no: "", style_name: "", lines: [] as LineForm[] });
const projects = ref<{ id: string; project_code: string; customer_id: string; style_no?: string; style_name?: string; product_name?: string }[]>([]);
const projectLabels = computed(() => projects.value.map((p) => p.project_code));
const projectIndex = ref(0);

const detailSheet = ref(false);
const detailLoading = ref(false);
const detail = ref<ReceiptDetail | null>(null);
const detailSummaryRows = computed(() => {
  const h: any = detail.value?.header || {};
  return [
    { label: "客户", value: h.customer_name },
    { label: "产品名称", value: h.product_name },
    { label: "款号", value: h.style_no || h.product_code },
    { label: "状态", value: h.custody ? `${statusText(h.status)}·代管` : statusText(h.status) },
    { label: "项目", value: h.project_code },
    { label: "仓库", value: h.warehouse_name },
    { label: "供应商", value: h.supplier_name },
    { label: "款式", value: h.style_name },
  ];
});

const iqcSheet = ref(false);
const iqcTarget = ref<ReceiptLine | null>(null);
const iqcResult = ref("pass");
const iqcDefect = ref("");
const iqcResults = [
  { label: "通过", value: "pass" },
  { label: "不通过", value: "fail" },
  { label: "让步接收", value: "concession" },
];

function statusText(s: string) {
  const map: Record<string, string> = { draft: "草稿", submitted: "已入库", reversed: "已冲销" };
  return map[s] || s || "--";
}
function statusCls(s: string) {
  return s === "submitted" ? "tag-green" : s === "reversed" ? "tag-gray" : "tag-orange";
}
function iqcText(s: string) {
  return s === "pass" ? "通过" : s === "fail" ? "不通过" : s === "concession" ? "让步接收" : s;
}

/* ===== 物料选择（按物料类型分组） ===== */
interface MaterialOption { id: string; code: string; name: string; specification?: string; unit?: string; material_type?: string }
const materials = ref<MaterialOption[]>([]);
const materialSheet = ref(false);
const materialKeyword = ref("");
const pickLineIndex = ref(0);
const materialGroups = computed(() => {
  const kw = materialKeyword.value.trim().toLowerCase();
  const filtered = materials.value.filter((m) => !kw || m.name.toLowerCase().includes(kw) || (m.code || "").toLowerCase().includes(kw));
  const groups: { type: string; items: MaterialOption[] }[] = [];
  for (const m of filtered) {
    const type = m.material_type || "其他";
    let g = groups.find((x) => x.type === type);
    if (!g) { g = { type, items: [] }; groups.push(g); }
    g.items.push(m);
  }
  return groups;
});
async function ensureMaterials() {
  if (materials.value.length) return;
  try {
    const res = await request<{ items: MaterialOption[] }>("/materials", { silent: true });
    materials.value = res.items || [];
  } catch { materials.value = []; }
}
async function openMaterialPick(index: number) {
  pickLineIndex.value = index;
  materialKeyword.value = "";
  await ensureMaterials();
  materialSheet.value = true;
}
function pickMaterial(m: MaterialOption) {
  const line = form.value.lines[pickLineIndex.value];
  if (line) {
    line.material_id = m.id || m.name;
    line.material_name = m.name;
    line.specification = m.specification || "";
    line.unit = m.unit || "";
  }
  materialSheet.value = false;
}

/* ===== 供应商最近物料（多选一次生成多行明细，与网页端一致） ===== */
interface RecentMaterial { material_id: string; name: string; specification?: string; unit?: string }
const recentSheet = ref(false);
const recentMaterials = ref<RecentMaterial[]>([]);
const recentSelected = ref<string[]>([]);
async function openRecentMaterials() {
  const supplier = suppliers.value[supplierIndex.value];
  if (!supplier) { uni.showToast({ title: "请先选择供应商", icon: "none" }); return; }
  recentSelected.value = [];
  try {
    const res = await request<{ items: RecentMaterial[] }>(`/material-receipts/materials?supplier_id=${supplier.id}`, { silent: true });
    recentMaterials.value = res.items || [];
    recentSheet.value = true;
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  }
}
function toggleRecent(id: string) {
  const i = recentSelected.value.indexOf(id);
  if (i >= 0) recentSelected.value.splice(i, 1);
  else recentSelected.value.push(id);
}
function addRecentLines() {
  for (const m of recentMaterials.value) {
    if (!recentSelected.value.includes(m.material_id)) continue;
    form.value.lines.push({ ...emptyLine(), material_id: m.material_id, material_name: m.name, specification: m.specification || "", unit: m.unit || "" });
  }
  recentSheet.value = false;
}

/* ===== 仓库/供应商快捷新增（编码自动生成，创建后自动选用） ===== */
const qcSheet = ref(false);
const qcType = ref<"warehouse" | "supplier">("warehouse");
const qcName = ref("");
const qcError = ref("");
const qcSaving = ref(false);
function openQuickCreate(type: "warehouse" | "supplier") {
  qcType.value = type;
  qcName.value = "";
  qcError.value = "";
  qcSheet.value = true;
}
async function saveQuickCreate() {
  if (!qcName.value.trim()) { qcError.value = "请填写名称"; return; }
  qcSaving.value = true;
  qcError.value = "";
  try {
    const stamp = String(Date.now()).slice(-8);
    if (qcType.value === "warehouse") {
      const res = await request<{ id: string; name: string }>("/warehouses", {
        method: "POST",
        data: { code: "WH" + stamp, name: qcName.value.trim(), warehouse_type: "raw" },
      });
      await loadOptions();
      warehouseIndex.value = Math.max(0, warehouses.value.findIndex((w) => w.id === res.id));
    } else {
      const res = await request<{ id: string; name: string }>("/suppliers", {
        method: "POST",
        data: { code: "SUP" + stamp, name: qcName.value.trim() },
      });
      await loadOptions();
      supplierIndex.value = Math.max(0, suppliers.value.findIndex((s) => s.id === res.id));
    }
    qcSheet.value = false;
    uni.showToast({ title: "已新增并选用", icon: "success" });
  } catch (e) {
    qcError.value = (e as Error).message || "新增失败";
  } finally {
    qcSaving.value = false;
  }
}
function fmtQty(v: any) {
  if (v === "" || v === null || v === undefined) return "";
  const n = Number(v);
  return Number.isFinite(n) ? String(Math.round(n)) : String(v);
}
function fmtMoney(v: any) {
  if (v === "" || v === null || v === undefined) return "";
  const n = Number(v);
  return Number.isFinite(n) ? String(Number(n.toFixed(2))) : String(v);
}
function linePass(line: LineForm) {
  const value = Number(line.received_qty || 0) - Number(line.reject_qty || 0);
  return value > 0 ? value : 0;
}

async function load() {
  loading.value = true;
  try {
    const res = await request<{ items: ReceiptItem[] }>("/material-receipts", { silent: true });
    items.value = res.items || [];
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}

async function loadOptions() {
  try {
    const [p, pr, w, s, m] = await Promise.all([
      request<{ items: { id: string; name: string }[] }>("/customers", { silent: true }),
      request<{ items: { id: string; project_code: string; customer_id: string; style_no?: string; style_name?: string; product_name?: string }[] }>("/projects", { silent: true }),
      request<{ items: { id: string; name: string }[] }>("/warehouses", { silent: true }),
      request<{ items: { id: string; name: string }[] }>("/suppliers", { silent: true }),
      request<{ items: { id: string; name: string; unit?: string; code?: string; specification?: string; material_type?: string }[] }>("/materials", { silent: true }),
    ]);
    customers.value = p.items || [];
    projects.value = pr.items || [];
    warehouses.value = w.items || [];
    suppliers.value = s.items || [];
    materials.value = (m.items || []) as MaterialOption[];
  } catch {
    /* 选项加载失败 */
  }
}

function addLine() {
  form.value.lines.push(emptyLine());
}

function openCreate() {
  form.value = { receipt_no: "", project_id: "", customer_id: "", product_name: "", style_no: "", style_name: "", lines: [emptyLine()] };
  projectIndex.value = 0; customerIndex.value = 0;
  warehouseIndex.value = 0;
  supplierIndex.value = 0;
  formError.value = "";
  createSheet.value = true;
}

function onProjectChange(event: any) {
  projectIndex.value = Number(event.detail.value);
  const project = projects.value[projectIndex.value];
  if (!project) return;
  if (!form.value.customer_id) form.value.customer_id = project.customer_id || "";
  form.value.style_no = project.style_no || form.value.style_no;
  form.value.style_name = project.style_name || form.value.style_name;
  form.value.product_name = form.value.product_name || project.product_name || "";
}

async function saveCreate() {
  formError.value = "";
  const f = form.value;
  const project = projects.value[projectIndex.value];
  const customer = customers.value[customerIndex.value];
  const warehouse = warehouses.value[warehouseIndex.value];
  const supplier = suppliers.value[supplierIndex.value];
  if (!warehouse || !supplier) { formError.value = "请选择仓库与供应商"; return; }
  if (!f.lines.length) { formError.value = "请至少添加一行明细"; return; }
  const lines = f.lines.map((l) => {
    const passQty = String(linePass(l));
    return {
      material_id: l.material_id,
      received_qty: l.received_qty,
      pass_qty: passQty,
      concession_qty: "0",
      pending_qty: "0",
      accepted_qty: l.accepted_qty || passQty,
      unit_price: l.unit_price || "0",
      bed_no: l.bed_no || undefined,
      color_no: l.color_no || undefined,
      batch_no: l.batch_no || undefined,
      remark: l.remark || undefined,
    };
  });
  for (const [i, l] of lines.entries()) {
    if (!l.material_id) { formError.value = `第 ${i + 1} 行请填写物料`; return; }
    if (!Number(l.received_qty) || Number(l.received_qty) <= 0) { formError.value = `第 ${i + 1} 行来料数必须大于 0`; return; }
  }
  /* 允许实收合计为 0：临时入库/代保管只记录来料与检验信息，不写库存（与网页端一致） */
  saving.value = true;
  try {
    await request("/material-receipts", {
      method: "POST",
      data: {
        receipt_no: f.receipt_no,
        project_id: project?.id || "",
        customer_id: customer?.id || "",
        product_name: f.product_name,
        style_no: f.style_no,
        style_name: f.style_name,
        warehouse_id: warehouse.id,
        supplier_id: supplier.id,
        lines,
      },
      idempotency: true,
    });
    uni.showToast({ title: "入库单已创建", icon: "none" });
    createSheet.value = false;
    load();
  } catch (e) {
    formError.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}

async function openDetail(r: ReceiptItem) {
  detailSheet.value = true;
  detailLoading.value = true;
  try {
    const res = await request<ReceiptDetail>(`/material-receipts/${r.id}`, { silent: true });
    detail.value = res;
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    detailLoading.value = false;
  }
}

function openIqc(l: ReceiptLine) {
  iqcTarget.value = l;
  iqcResult.value = "pass";
  iqcDefect.value = "";
  iqcSheet.value = true;
}

async function saveIqc() {
  const l = iqcTarget.value;
  if (!l) return;
  saving.value = true;
  try {
    await request(`/material-receipt-lines/${l.id}/iqc`, {
      method: "POST",
      data: {
        result: iqcResult.value,
        defect_description: iqcDefect.value || undefined,
      },
    });
    uni.showToast({ title: "检验结果已提交", icon: "none" });
    iqcSheet.value = false;
    if (detail.value) openDetail({ id: detail.value.header.id as string } as ReceiptItem);
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "提交失败", icon: "none" });
  } finally {
    saving.value = false;
  }
}

function submit(r: ReceiptItem) {
  uni.showModal({
    title: "提交入库",
    content: `确定提交入库单「${r.receipt_no}」吗？提交后计入库存。`,
    success: async (res) => {
      if (!res.confirm) return;
      try {
        await request(`/material-receipts/${r.id}/submit`, { method: "POST", data: { version: r.version } });
        uni.showToast({ title: "已提交", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "提交失败", icon: "none" });
      }
    },
  });
}

function remove(r: ReceiptItem) {
  uni.showModal({
    title: "删除入库单",
    content: "仅草稿入库单可删除，确定删除吗？",
    success: async (res) => {
      if (!res.confirm) return;
      try {
        await request(`/material-receipts/${r.id}`, { method: "DELETE" });
        uni.showToast({ title: "已删除", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "删除失败", icon: "none" });
      }
    },
  });
}

function reverse(r: ReceiptItem) {
  uni.showModal({
    title: "冲销入库单",
    content: `确定冲销「${r.receipt_no}」吗？将反向扣减库存。`,
    success: async (res) => {
      if (!res.confirm) return;
      const reason = await new Promise<string>((resolve) => {
        uni.showModal({
          title: "冲销原因",
          editable: true,
          placeholderText: "请填写冲销原因",
          success: (r2) => resolve(r2.confirm ? r2.content || "" : ""),
        });
      });
      if (!reason) return;
      try {
        await request(`/material-receipts/${r.id}/reverse`, { method: "POST", data: { version: r.version, reason } });
        uni.showToast({ title: "已冲销", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "冲销失败", icon: "none" });
      }
    },
  });
}

onLoad(() => {
  load();
  loadOptions();
});
</script>

<style scoped>
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 90vh; overflow-y: auto; box-sizing: border-box; }
.error-text { color: #d92d20; font-size: 24rpx; margin-top: 12rpx; }
.line-card { background: #f8fafc; border-radius: 12rpx; padding: 20rpx; margin-bottom: 16rpx; }
.remove { color: #b91c1c; font-size: 24rpx; }
.accept-all { flex: none; color: #2b6cb0; font-size: 24rpx; padding: 10rpx 18rpx; border: 1rpx solid #bfdbfe; border-radius: 10rpx; background: #eff6ff; }
.mini-btn { flex: none; color: #2b6cb0; font-size: 24rpx; padding: 12rpx 20rpx; border: 1rpx solid #bfdbfe; border-radius: 10rpx; background: #eff6ff; }
.group-title { display: block; font-size: 24rpx; font-weight: 600; color: #475569; padding: 10rpx 0; }
.pick-row { display: flex; align-items: center; gap: 16rpx; padding: 18rpx 8rpx; border-bottom: 1rpx solid #f1f5f9; font-size: 27rpx; color: #2d3748; }
.computed-box { min-height: 80rpx; line-height: 80rpx; padding: 0 24rpx; border: 1px solid #e2e8f0; border-radius: 12rpx; background: #f8fafc; color: #1e293b; font-size: 28rpx; box-sizing: border-box; }
.detail-summary { background: #f8fafc; border-radius: 12rpx; padding: 16rpx 20rpx; }
.summary-row { display: flex; padding: 6rpx 0; font-size: 24rpx; }
.summary-label { width: 150rpx; color: #64748b; flex-shrink: 0; }
.summary-value { color: #1e293b; word-break: break-all; }
</style>
