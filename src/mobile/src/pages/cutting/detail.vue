<template>
  <BrandNavBar title="裁床单详情" />
  <view class="page">
    <view v-if="loading && !detail" class="empty">加载中…</view>

    <template v-else-if="detail">
      <!-- 摘要 -->
      <view class="card">
        <view class="row between">
          <text class="title">{{ detail.cutting_no }}</text>
          <view class="row gap8">
            <text class="tag" :class="statusTagClass(detail.status)">{{ statusLabel(detail.status) }}</text>
            <text v-if="canWrite" class="mini-link" @click="formOpen = true">编辑</text>
            <text v-if="canWrite && detail.status !== 'published'" class="mini-link danger" @click="removeSheet">删除</text>
          </view>
        </view>
        <view class="kv"><text class="k">客户</text><text class="v">{{ detail.customer_name || "—" }}</text></view>
        <view class="kv"><text class="k">开裁日期</text><text class="v">{{ formatDate(detail.cutting_date) }}</text></view>
        <view class="kv"><text class="k">总件数</text><text class="v"><text class="num">{{ detail.total_qty }}</text> 件（明细合计 {{ detail.detail_sum }}）</text></view>
        <view v-if="detail.remark" class="kv"><text class="k">备注</text><text class="v">{{ detail.remark }}</text></view>
      </view>

      <!-- 床次行：点按展开扎号明细；可维护床次与明细 -->
      <view class="row between" style="margin: 8rpx 4rpx 16rpx">
        <text class="section-title" style="margin: 0">床次（{{ detail.beds.length }} 床）· 点按展开扎号明细</text>
        <text v-if="canWrite" class="mini-link" @click="openBedEdit(null)">＋添加床次</text>
      </view>
      <view v-for="bed in detail.beds" :key="bed.id" class="card">
        <view class="row between" @click="toggleBed(bed)">
          <view class="row gap8">
            <text class="title" style="font-size: 28rpx">床次 {{ bed.bed_no || "—" }}</text>
            <text class="tag" :class="bed.status === 'published' ? 'tag-green' : bed.status === 'saved' ? 'tag-blue' : 'tag-orange'">{{ statusLabel(bed.status) }}</text>
          </view>
          <text class="muted">{{ expanded[bed.id] ? "▲" : "▼" }}</text>
        </view>
        <text class="muted">{{ bed.style_no }} {{ bed.style_name }} · {{ bed.color || "—" }}</text>
        <view class="kv"><text class="k">裁片数</text><text class="v"><text class="num">{{ bed.cut_qty }}</text> 件{{ bed.fabric_layers ? ` · 拉布 ${bed.fabric_layers} 层` : "" }}{{ bed.marker_no ? ` · 唛架 ${bed.marker_no}` : "" }}</text></view>
        <view v-if="bed.bundle_range" class="kv"><text class="k">扎号段</text><text class="v">{{ bed.bundle_range }}</text></view>
        <view v-if="sizeRatioText(bed.size_ratio)" class="kv"><text class="k">码数明细</text><text class="v">{{ sizeRatioText(bed.size_ratio) }}</text></view>
        <view class="kv"><text class="k">扎号明细</text><text class="v">{{ bed.detail_count }} 条</text></view>
        <view v-if="canWrite && bed.status !== 'published' && bed.status !== 'locked'" class="card-actions">
          <text class="mini-link" @click="openDetailMaintain(bed)">维护明细</text>
          <text class="mini-link" @click="openBedEdit(bed)">编辑</text>
          <text v-if="!bed.detail_count" class="mini-link danger" @click="removeBed(bed)">删除</text>
        </view>

        <!-- 展开：扎号明细 -->
        <view v-if="expanded[bed.id]" class="detail-box">
          <view v-if="bedLoading[bed.id]" class="muted">明细加载中…</view>
          <view v-else-if="!(bedRows[bed.id] || []).length" class="muted">该床次暂无扎号明细</view>
          <view v-for="row in bedRows[bed.id] || []" :key="row.id" class="detail-row" :class="{ locked: row.locked }">
            <view class="row between">
              <text class="row-title">扎号 {{ row.bundle_no }} · {{ row.size || "—" }} 码</text>
              <text class="row-qty">{{ row.piece_qty }} 件</text>
            </view>
            <text class="muted" v-if="partsText(row.parts)">部位 {{ partsText(row.parts) }}</text>
            <view class="row gap8">
              <text v-if="row.ticket_public_code" class="ticket-tag" @click="openTicket(row)">菲票 {{ row.ticket_public_code }}</text>
              <text class="muted" v-if="row.locked">已锁定（已报工/质检/入库）</text>
            </view>
          </view>
        </view>
      </view>

      <!-- 床次编辑（新增/修改） -->
      <view v-if="bedSheet" class="sheet-mask" @click="bedSheet = false">
        <view class="sheet" @click.stop>
          <view class="title" style="margin-bottom: 24rpx">{{ bedEditingId ? "编辑床次" : "添加床次" }}</view>
          <view class="row gap8">
            <view class="field grow"><text class="field-label required">款号</text><input class="input" v-model.trim="bedForm.style_no" /></view>
            <view class="field grow"><text class="field-label">款式</text><input class="input" v-model.trim="bedForm.style_name" /></view>
          </view>
          <view class="row gap8">
            <view class="field grow"><text class="field-label required">颜色</text><input class="input" v-model.trim="bedForm.color" /></view>
            <view class="field grow"><text class="field-label required">床号</text><input class="input" v-model.trim="bedForm.bed_no" /></view>
          </view>
          <view class="row gap8">
            <view class="field grow"><text class="field-label required">裁片数</text><input class="input" v-model="bedForm.cut_qty" type="number" /></view>
            <view class="field grow"><text class="field-label">拉布层数</text><input class="input" v-model="bedForm.fabric_layers" type="number" /></view>
          </view>
          <view class="field"><text class="field-label">唛架编号</text><input class="input" v-model.trim="bedForm.marker_no" placeholder="可选" /></view>
          <view class="field"><text class="field-label">备注</text><input class="input" v-model.trim="bedForm.remark" placeholder="可选" /></view>
          <view v-if="bedError" class="error-text">{{ bedError }}</view>
          <button class="btn btn-solid btn-block" :disabled="bedSaving" @click="saveBed">{{ bedSaving ? "保存中…" : "保存" }}</button>
        </view>
      </view>

      <!-- 扎号明细维护（正式保存：扎号唯一+件数校验由服务端强制） -->
      <view v-if="dmSheet" class="sheet-mask" @click="dmSheet = false">
        <view class="sheet" @click.stop>
          <view class="row between" style="margin-bottom: 20rpx">
            <text class="title">扎号明细 · 床次 {{ dmBed?.bed_no || "" }}</text>
            <text class="mini-link" @click="generateRows">按上级生成</text>
          </view>
          <view v-for="(row, i) in dmRows" :key="i" class="line-card">
            <view class="row between" style="margin-bottom: 8rpx">
              <text class="muted">第 {{ i + 1 }} 行</text>
              <text class="remove" @click="dmRows.splice(i, 1)">删除</text>
            </view>
            <view class="row gap8">
              <view class="field grow"><text class="field-label required">码数</text><input class="input" v-model.trim="row.size" placeholder="如 XXL" /></view>
              <view class="field grow"><text class="field-label required">扎号</text><input class="input" v-model.trim="row.bundle_no" type="number" /></view>
              <view class="field grow"><text class="field-label required">件数</text><input class="input" v-model="row.piece_qty" type="number" /></view>
            </view>
            <view class="field">
              <text class="field-label">部位（可选可填，分号分隔）</text>
              <view class="row gap8">
                <input class="input grow" v-model.trim="row.parts_text" placeholder="如 前幅；袖子；内衬，可手填" />
                <text class="mini-btn" @click="openPartsPick(i)">选择</text>
              </view>
            </view>
          </view>
          <button class="btn btn-outline btn-block" @click="addDmRow">＋ 添加行</button>
          <view v-if="dmError" class="error-text">{{ dmError }}</view>
          <button class="btn btn-solid btn-block" :disabled="dmSaving" @click="saveDmRows">{{ dmSaving ? "保存中…" : "正式保存明细" }}</button>
          <view class="hint-text">正式保存后扎号锁定，已报工/质检/入库的扎号不可再改。</view>
        </view>
      </view>

      <!-- 菲票查看：二维码 + 摘要 -->
      <view v-if="ticketView" class="sheet-mask" @click="ticketView = null">
        <view class="sheet ticket-sheet" @click.stop>
          <view class="title" style="margin-bottom: 16rpx">菲票 · {{ selectedTicketCode || ticketView.ticket_public_code }}</view>
          <image v-if="ticketQr" :src="ticketQr" class="ticket-qr" mode="aspectFit" />
          <view v-else class="empty" style="padding: 40rpx 0">二维码生成中…</view>
          <view class="kv"><text class="k">扎号</text><text class="v">{{ ticketView.bundle_no }} · {{ ticketView.size || "—" }} 码 · {{ ticketView.piece_qty }} 件</text></view>
          <view v-if="ticketParts.length" class="ticket-parts">
            <text class="k">部位</text>
            <view class="part-chips">
              <text v-for="part in ticketParts" :key="ticketPartKey(part)" class="part-chip" :class="{ on: selectedTicketPartID === ticketPartKey(part) }" @click="selectTicketPart(part)">{{ part.part_name }}</text>
            </view>
          </view>
          <view v-else-if="partsText(ticketView.parts)" class="kv"><text class="k">部位</text><text class="v">{{ partsText(ticketView.parts) }}</text></view>
          <button class="btn btn-outline btn-block" @click="ticketView = null">关闭</button>
        </view>
      </view>
      <!-- 菲票二维码由 utils/qrcode 以 SVG data URI 生成，无需离屏画布 -->

      <!-- 部位勾选：与手填并存，模板外自定义部位保留 -->
      <view v-if="partsSheet" class="sheet-mask" @click="partsSheet = false">
        <view class="sheet" @click.stop>
          <view class="title" style="margin-bottom: 20rpx">选择部位</view>
          <view class="part-chips">
            <text v-for="p in partOptions" :key="p" class="part-chip" :class="{ on: partsChecked.includes(p) }" @click="togglePart(p)">{{ p }}</text>
          </view>
          <view class="hint-text">已在输入框中的自定义部位会保留；确认后按勾选结果以分号合并。</view>
          <button class="btn btn-solid btn-block" @click="confirmParts">确定</button>
        </view>
      </view>

      <CuttingSheetForm :open="formOpen" :sheet-id="sheetID || undefined" @close="formOpen = false" @saved="onFormSaved" />
    </template>
  </view>
</template>

<script setup lang="ts">
import { ref, reactive, computed, nextTick } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { qrSvgDataUri } from "../../utils/qrcode";
import { request } from "../../utils/request";
import { auth } from "../../store/auth";
import CuttingSheetForm from "../../components/CuttingSheetForm/CuttingSheetForm.vue";

interface Bed {
  id: string; bed_no: string; status: string; style_no: string; style_name: string;
  color: string; cut_qty: number; fabric_layers: number; marker_no: string;
  bundle_range: string; size_ratio: unknown; detail_count: number;
  work_order_id?: string; project_id?: string; customer_id?: string;
  cutter_id?: string; reviewer_id?: string; remark?: string; sort_no?: number;
}
interface TicketPartOption {
  id: string; part_code: string; part_name: string; ticket_id: string; public_code: string; qty?: number;
}
interface DetailRow {
  id: string; bundle_no: string; size: string; piece_qty: number;
  parts: unknown; locked: boolean; ticket_id: string; ticket_public_code?: string;
  bed_no?: string; color?: string; bundle_id?: string; ticket_parts?: TicketPartOption[];
}
interface SheetDetail {
  id: string; cutting_no: string; status: string; customer_name: string;
  cutting_date: number; total_qty: number; detail_sum: number; remark: string;
  beds: Bed[]; version?: number; project_id?: string;
}

const sheetID = ref("");
const detail = ref<SheetDetail | null>(null);
const loading = ref(false);
const formOpen = ref(false);
const canWrite = computed(() => auth.hasPerm("cutting:write"));
const expanded = reactive<Record<string, boolean>>({});
const bedLoading = reactive<Record<string, boolean>>({});
const bedRows = reactive<Record<string, DetailRow[]>>({});

function onFormSaved() {
  formOpen.value = false;
  void load();
}

async function removeSheet() {
  if (!detail.value) return;
  /* 删除需两次确认（流转安全要求） */
  const first = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "删除裁床单",
      content: `确认删除 ${detail.value!.cutting_no}？其床次行与扎号明细将一并删除。`,
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!first) return;
  const second = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "再次确认",
      content: "删除后不可恢复，且会移除相关草稿与明细记录。确定继续删除？",
      confirmText: "确定删除",
      confirmColor: "#d92d20",
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!second) return;
  try {
    await request(`/cutting-sheets/${sheetID.value}`, { method: "DELETE" });
    uni.showToast({ title: "已删除", icon: "success" });
    setTimeout(() => uni.navigateBack(), 500);
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "删除失败", icon: "none" });
  }
}

function statusLabel(s: string) {
  return { draft: "草稿", saved: "已保存", published: "已发布", locked: "已锁定" }[s] || s || "—";
}
function statusTagClass(s: string) {
  return s === "published" ? "tag-green" : s === "saved" ? "tag-blue" : "tag-orange";
}
function formatDate(micros: number) {
  if (!micros) return "—";
  const d = new Date(Math.floor(micros / 1000));
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}
function sizeRatioText(ratio: unknown): string {
  if (!Array.isArray(ratio) || !ratio.length) return "";
  return ratio
    .map((item: any) => (typeof item === "string" ? item : `${item.size ?? item.code ?? "?"}×${item.qty ?? item.count ?? "?"}`))
    .join("、");
}
function partsText(parts: unknown): string {
  if (!Array.isArray(parts) || !parts.length) return "";
  return parts
    .map((item: any) => (typeof item === "string" ? item : item.part_name ?? item.name ?? item.code ?? ""))
    .filter(Boolean)
    .join("、");
}

async function toggleBed(bed: Bed) {
  if (expanded[bed.id]) {
    expanded[bed.id] = false;
    return;
  }
  expanded[bed.id] = true;
  if (bedRows[bed.id]) return;
  bedLoading[bed.id] = true;
  try {
    const res = await request<{ rows: DetailRow[] }>(`/cutting-sheets/${sheetID.value}/details?bed_id=${bed.id}`, { silent: true });
    bedRows[bed.id] = res.rows || [];
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "明细加载失败", icon: "none" });
    expanded[bed.id] = false;
  } finally {
    bedLoading[bed.id] = false;
  }
}

/* ===== 床次维护：新增/编辑走整表保存（后端整表替换语义），删除需两次确认 ===== */
const bedSheet = ref(false);
const bedEditingId = ref("");
const bedSaving = ref(false);
const bedError = ref("");
const bedForm = reactive({ style_no: "", style_name: "", color: "", bed_no: "", cut_qty: "0", fabric_layers: "0", marker_no: "", remark: "" });

async function openBedEdit(bed: Bed | null) {
  bedEditingId.value = bed?.id || "";
  Object.assign(bedForm, {
    style_no: bed?.style_no || "", style_name: bed?.style_name || "", color: bed?.color || "",
    bed_no: bed?.bed_no || "", cut_qty: String(bed?.cut_qty ?? 0), fabric_layers: String(bed?.fabric_layers ?? 0),
    marker_no: bed?.marker_no || "", remark: bed?.remark || "",
  });
  bedError.value = "";
  bedSheet.value = true;
  /* 新增床次：款号/款式按本裁床单的订单号自动带出，无需手填（编辑时保留原值） */
  if (!bed && detail.value?.project_id && !bedForm.style_no) {
    try {
      const res = await request<{ items: any[] }>("/projects", { silent: true });
      const project = (res.items || []).find((p) => p.id === detail.value!.project_id);
      bedForm.style_no = bedForm.style_no || project?.style_no || "";
      bedForm.style_name = bedForm.style_name || project?.style_name || project?.product_name || "";
    } catch { /* 订单信息取不到时保持手填 */ }
  }
}

/* bedInput 全字段映射：未编辑的床次原样回传，避免整表替换误删 */
function bedToInput(b: Bed) {
  return {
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
  };
}

async function saveBed() {
  if (!bedForm.style_no.trim() || !bedForm.color.trim() || !bedForm.bed_no.trim()) { bedError.value = "款号、颜色、床次必填"; return; }
  if (!(Number(bedForm.cut_qty) > 0)) { bedError.value = "裁片数必须大于 0"; return; }
  bedSaving.value = true;
  bedError.value = "";
  try {
    const current = await request<SheetDetail>(`/cutting-sheets/${sheetID.value}`, { silent: true });
    const beds = (current.beds || []).map(bedToInput);
    const payloadBed = {
      id: bedEditingId.value,
      work_order_id: "", project_id: "",
      style_no: bedForm.style_no.trim(), style_name: bedForm.style_name.trim(),
      customer_id: "", color: bedForm.color.trim(), bed_no: bedForm.bed_no.trim(),
      marker_no: bedForm.marker_no.trim(), fabric_layers: Number(bedForm.fabric_layers || 0),
      cut_qty: Number(bedForm.cut_qty || 0), bundle_range: "", size_ratio: [],
      cutter_id: "", reviewer_id: "", remark: bedForm.remark.trim(), sort_no: 0,
    };
    if (bedEditingId.value) {
      const idx = beds.findIndex((b) => b.id === bedEditingId.value);
      if (idx >= 0) beds[idx] = { ...beds[idx], ...payloadBed };
    } else {
      beds.push(payloadBed);
    }
    await request(`/cutting-sheets/${sheetID.value}`, {
      method: "PATCH",
      data: { version: current.version || 0, beds },
    });
    uni.showToast({ title: "已保存", icon: "success" });
    bedSheet.value = false;
    delete bedRows[bedEditingId.value];
    void load();
  } catch (e) {
    bedError.value = (e as Error).message || "保存失败";
  } finally {
    bedSaving.value = false;
  }
}

async function removeBed(bed: Bed) {
  if (bed.detail_count > 0) { uni.showToast({ title: "该床次已有扎号明细，不能删除", icon: "none" }); return; }
  const ok = await new Promise<boolean>((resolve) => {
    uni.showModal({ title: "删除床次", content: `确认删除床次 ${bed.bed_no}？`, success: (r) => resolve(!!r.confirm) });
  });
  if (!ok) return;
  try {
    const current = await request<SheetDetail>(`/cutting-sheets/${sheetID.value}`, { silent: true });
    const beds = (current.beds || []).filter((b) => b.id !== bed.id).map(bedToInput);
    await request(`/cutting-sheets/${sheetID.value}`, {
      method: "PATCH",
      data: { version: current.version || 0, beds },
    });
    uni.showToast({ title: "已删除", icon: "success" });
    void load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "删除失败", icon: "none" });
  }
}

/* ===== 扎号明细维护：读取正式明细 → 可生成/增删改 → 正式保存（服务端事务校验） ===== */
interface DmRow { id: string; size: string; bundle_no: string; piece_qty: string; parts_text: string }
const dmSheet = ref(false);
const dmBed = ref<Bed | null>(null);
const dmRows = ref<DmRow[]>([]);
const dmSaving = ref(false);
const dmError = ref("");

async function openDetailMaintain(bed: Bed) {
  dmBed.value = bed;
  dmError.value = "";
  dmSaving.value = false;
  dmSheet.value = true;
  try {
    const res = await request<{ rows: DetailRow[] }>(`/cutting-sheets/${sheetID.value}/details?bed_id=${bed.id}`, { silent: true });
    dmRows.value = (res.rows || []).map((r) => ({ id: r.id, size: r.size || "", bundle_no: r.bundle_no || "", piece_qty: String(r.piece_qty ?? ""), parts_text: partsText(r.parts) }));
  } catch {
    dmRows.value = [];
  }
  /* 没有正式明细时预置首行：扎号默认 1 */
  if (!dmRows.value.length) addDmRow();
}
async function generateRows() {
  if (!dmBed.value) return;
  try {
    const res = await request<{ rows: any[] }>(`/cutting-sheets/${sheetID.value}/details/generate`, {
      method: "POST",
      data: { bed_id: dmBed.value.id },
    });
    dmRows.value = (res.rows || []).map((r) => ({ id: r.id || "", size: r.size || "", bundle_no: r.bundle_no || "", piece_qty: String(r.piece_qty ?? ""), parts_text: partsText(r.parts) }));
    if (!dmRows.value.length) addDmRow();
    uni.showToast({ title: `已生成 ${dmRows.value.length} 行`, icon: "none" });
  } catch (e) {
    dmError.value = (e as Error).message || "生成失败";
  }
}
/* 添加行：扎号按上一行顺序自动填写（上一行+1，首行默认 1），码数沿用上一行，均可手改 */
function addDmRow() {
  const last = dmRows.value[dmRows.value.length - 1];
  const lastNo = Number(last?.bundle_no);
  const next = last && last.bundle_no !== "" && Number.isInteger(lastNo) ? String(lastNo + 1) : "1";
  dmRows.value.push({ id: "", size: last?.size || "", bundle_no: next, piece_qty: "", parts_text: "" });
}
/* 保存前校验：重复扎号 + 全数字时扎号必须连续（服务端仍强制最终校验） */
function validateDmRows(): string {
  const seen = new Set<string>();
  const nums: number[] = [];
  let allNumeric = true;
  for (const [i, r] of dmRows.value.entries()) {
    if (!r.size.trim() || !r.bundle_no.trim() || !(Number(r.piece_qty) > 0)) return `第 ${i + 1} 行码数、扎号、件数必填且件数大于 0`;
    const bn = r.bundle_no.trim();
    if (seen.has(bn)) return `扎号重复：${bn}`;
    seen.add(bn);
    const n = Number(bn);
    if (bn !== "" && Number.isInteger(n)) nums.push(n);
    else allNumeric = false;
  }
  if (allNumeric && nums.length > 1) {
    const sorted = [...nums].sort((a, b) => a - b);
    for (let i = 1; i < sorted.length; i++) {
      if (sorted[i] !== sorted[i - 1] + 1) return `扎号不连续：${sorted[i - 1]} 之后是 ${sorted[i]}，请检查缺号`;
    }
  }
  return "";
}
/* 部位：可选可填（常用部位多选勾选 + 手填模板外名称），分号分隔 */
const partOptions = ["前幅", "后幅", "袖子", "袖英", "门筒", "下摆", "领子", "口袋"];
const partsSheet = ref(false);
const partsRowIndex = ref(0);
const partsChecked = ref<string[]>([]);
function splitPartsText(t: string): string[] {
  return t.split(/[、;；,，]/).map((s) => s.trim()).filter(Boolean);
}
function openPartsPick(index: number) {
  partsRowIndex.value = index;
  const current = splitPartsText(dmRows.value[index].parts_text);
  partsChecked.value = partOptions.filter((p) => current.includes(p));
  partsSheet.value = true;
}
function togglePart(name: string) {
  const i = partsChecked.value.indexOf(name);
  if (i >= 0) partsChecked.value.splice(i, 1);
  else partsChecked.value.push(name);
}
function confirmParts() {
  const row = dmRows.value[partsRowIndex.value];
  if (row) {
    const custom = splitPartsText(row.parts_text).filter((p) => !partOptions.includes(p));
    row.parts_text = [...custom, ...partOptions.filter((p) => partsChecked.value.includes(p))].join("；");
  }
  partsSheet.value = false;
}

/* ===== 菲票查看：点击黄底菲票号，弹出二维码（与网页端打印菲票一致）与摘要 ===== */
const ticketView = ref<DetailRow | null>(null);
const ticketQr = ref("");
const ticketParts = ref<TicketPartOption[]>([]);
const selectedTicketPartID = ref("");
function ticketPartKey(part: TicketPartOption) {
  return part.ticket_id || part.id || part.part_code;
}
const selectedTicketPart = computed(() => ticketParts.value.find((p) => ticketPartKey(p) === selectedTicketPartID.value) || null);
const selectedTicketCode = computed(() => selectedTicketPart.value?.public_code || "");
function ticketPayload(row: DetailRow) {
  const partName = selectedTicketPart.value?.part_name || splitPartsText(partsText(row.parts))[0] || "";
  const base = [detail.value?.cutting_no || "", row.bed_no || "", row.bundle_no || "", row.size || "", row.color || ""].join("|");
  return partName ? `${base}|${partName}` : base;
}
/* 二维码改由 utils/qrcode 以 SVG data URI 生成：纯数据计算，
 * 规避 App 端离屏 canvas 渲染不完整/截获时序问题，且自带静区。 */
function drawQr(text: string): Promise<string> {
  try {
    const uri = qrSvgDataUri(text);
    if (!uri) return Promise.reject(new Error("二维码生成失败"));
    return Promise.resolve(uri);
  } catch (e) {
    return Promise.reject(e);
  }
}
async function renderTicketQr() {
  if (!ticketView.value) return;
  ticketQr.value = "";
  await nextTick();
  try {
    ticketQr.value = await drawQr(ticketPayload(ticketView.value));
  } catch {
    ticketQr.value = "";
  }
}
async function loadTicketParts(row: DetailRow): Promise<TicketPartOption[]> {
  const direct = (row.ticket_parts || []).filter((p) => p?.public_code);
  if (direct.length) return direct;
  let bundleID = row.bundle_id || "";
  if (!bundleID && row.ticket_id) {
    try {
      const ticket = await request<{ bundle_id?: string }>(`/tickets/${row.ticket_id}`, { silent: true });
      bundleID = ticket?.bundle_id || "";
    } catch { bundleID = ""; }
  }
  if (!bundleID) return [];
  try {
    const res = await request<{ items?: TicketPartOption[] }>(`/bundles/${bundleID}/parts`, { silent: true });
    return (res.items || []).filter((p) => p?.public_code);
  } catch { return []; }
}
async function selectTicketPart(part: TicketPartOption) {
  if (!ticketView.value) return;
  selectedTicketPartID.value = ticketPartKey(part);
  await renderTicketQr();
}
async function openTicket(row: DetailRow) {
  ticketView.value = row;
  ticketParts.value = await loadTicketParts(row);
  const first = ticketParts.value.find((p) => p.ticket_id === row.ticket_id) || ticketParts.value[0];
  selectedTicketPartID.value = first ? ticketPartKey(first) : "";
  await renderTicketQr();
}
async function saveDmRows() {
  if (!dmBed.value) return;
  if (!dmRows.value.length) { dmError.value = "请至少保留一行明细"; return; }
  const invalid = validateDmRows();
  if (invalid) { dmError.value = invalid; return; }
  dmSaving.value = true;
  dmError.value = "";
  try {
    await request(`/cutting-sheets/${sheetID.value}/details`, {
      method: "PUT",
      data: {
        bed_id: dmBed.value.id,
        rows: dmRows.value.map((r, i) => ({
          id: r.id || "",
          size: r.size.trim(),
          bundle_no: r.bundle_no.trim(),
          piece_qty: Number(r.piece_qty || 0),
          parts: r.parts_text ? r.parts_text.split(/[、;；,，]/).map((s) => s.trim()).filter(Boolean) : [],
          work_order_no: dmBed.value!.work_order_id || "",
          style_no: dmBed.value!.style_no || "",
          color: dmBed.value!.color || "",
          bed_no: dmBed.value!.bed_no || "",
          sort_no: i + 1,
        })),
      },
    });
    uni.showToast({ title: "明细已保存", icon: "success" });
    dmSheet.value = false;
    delete bedRows[dmBed.value.id];
    if (expanded[dmBed.value.id]) {
      expanded[dmBed.value.id] = false;
      void toggleBed(dmBed.value);
    }
    void load();
  } catch (e) {
    dmError.value = (e as Error).message || "保存失败";
  } finally {
    dmSaving.value = false;
  }
}

async function load() {
  loading.value = true;
  try {
    detail.value = await request<SheetDetail>(`/cutting-sheets/${sheetID.value}`, { silent: true });
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}

onLoad((options: any) => {
  sheetID.value = options?.id || "";
  if (sheetID.value) void load();
});
</script>

<style scoped>
.page { padding: 24rpx; background: #f5f7fa; min-height: 100vh; box-sizing: border-box; }
.card { background: #fff; border-radius: 16rpx; padding: 24rpx; margin-bottom: 20rpx; }
.row { display: flex; align-items: center; }
.between { justify-content: space-between; }
.gap8 { gap: 12rpx; }
.title { font-size: 30rpx; font-weight: 600; color: #1e293b; }
.muted { color: #718096; font-size: 24rpx; margin-top: 6rpx; }
.kv { display: flex; gap: 20rpx; padding: 8rpx 0; font-size: 25rpx; }
.ticket-parts { display: flex; gap: 20rpx; padding: 8rpx 0; font-size: 25rpx; text-align: left; }
.ticket-parts .part-chips { flex: 1; margin: 0; justify-content: flex-start; }
.k { color: #718096; width: 140rpx; flex: none; }
.v { color: #2d3748; flex: 1; }
.num { color: #2b6cb0; font-weight: 700; }
.section-title { font-size: 26rpx; font-weight: 600; color: #334155; margin: 8rpx 4rpx 16rpx; }
.empty { text-align: center; color: #94a3b8; padding: 80rpx 0; font-size: 26rpx; }
.tag { font-size: 20rpx; padding: 2rpx 12rpx; border-radius: 999rpx; }
.mini-link { color: #2b6cb0; font-size: 26rpx; }
.mini-link.danger { color: #d92d20; }
.tag-green { background: #dcfce7; color: #166534; }
.tag-blue { background: #dbeafe; color: #1d4ed8; }
.tag-orange { background: #fef3c7; color: #b45309; }
.detail-box { margin-top: 16rpx; border-top: 1rpx solid #e2e8f0; padding-top: 12rpx; }
.detail-row { padding: 14rpx 0; border-bottom: 1rpx dashed #e2e8f0; }
.detail-row.locked { opacity: .6; }
.row-title { font-size: 26rpx; color: #2d3748; font-weight: 600; }
.row-qty { font-size: 26rpx; color: #2b6cb0; font-weight: 700; }
.card-actions { display: flex; gap: 32rpx; margin-top: 14rpx; padding-top: 12rpx; border-top: 1rpx solid #f1f5f9; }
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 86vh; overflow-y: auto; box-sizing: border-box; }
.field { margin-bottom: 18rpx; }
.field-label { display: block; font-size: 24rpx; color: #475569; margin-bottom: 8rpx; }
.field-label.required::after { content: " *"; color: #d92d20; }
.input { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 14rpx 18rpx; font-size: 27rpx; }
.line-card { background: #f8fafc; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 18rpx; margin-bottom: 16rpx; }
.remove { color: #b91c1c; font-size: 24rpx; }
.error-text { color: #d92d20; font-size: 24rpx; margin: 12rpx 0; }
.hint-text { color: #718096; font-size: 22rpx; margin-top: 12rpx; }
.btn { border-radius: 12rpx; padding: 16rpx 0; font-size: 29rpx; margin-top: 12rpx; }
.btn-solid { background: #2b6cb0; color: #fff; }
.btn-outline { background: #fff; color: #475569; border: 1rpx solid #cbd5e0; }
.btn-block { width: 100%; }
.grow { flex: 1; }
.mini-btn { flex: none; color: #2b6cb0; font-size: 24rpx; padding: 12rpx 20rpx; border: 1rpx solid #bfdbfe; border-radius: 10rpx; background: #eff6ff; }
.part-chips { display: flex; flex-wrap: wrap; gap: 16rpx; margin: 8rpx 0 16rpx; }
.part-chip { padding: 12rpx 26rpx; border-radius: 999rpx; border: 1rpx solid #e2e8f0; background: #f8fafc; font-size: 26rpx; color: #475569; }
.part-chip.on { border-color: #2b6cb0; background: #ebf4ff; color: #2b6cb0; font-weight: 600; }
.ticket-tag { display: inline-block; margin-top: 6rpx; padding: 2rpx 16rpx; border-radius: 999rpx; background: #fef3c7; color: #b45309; font-size: 22rpx; }
.ticket-sheet { text-align: center; }
.ticket-qr { width: 420rpx; height: 420rpx; margin: 0 auto 16rpx; display: block; }
</style>
