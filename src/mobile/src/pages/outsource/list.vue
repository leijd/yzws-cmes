<template>
  <BrandNavBar title="外协管理" />
  <view class="page">
    <view class="chips">
      <view v-for="t in tabs" :key="t.value" class="chip" :class="{ on: tab === t.value }" @click="switchTab(t.value)">{{ t.label }}</view>
    </view>
    <view v-if="loading" class="empty">加载中…</view>
    <template v-else>
      <template v-if="tab === 'orders'">
        <view v-if="!orders.length" class="empty">暂无委外单</view>
        <view v-for="o in orders" :key="o.id" class="card">
          <view class="row between">
            <view class="col grow">
              <view class="row gap8">
                <text class="title" style="font-size: 28rpx">{{ o.order_no }}</text>
                <text class="tag tag-blue">{{ orderStatusText(o.status) }}</text>
              </view>
              <text class="muted">{{ o.partner_name }} · {{ scopeText(o.scope_type) }} · {{ pricingText(o.pricing_type) }}</text>
            </view>
          </view>
          <view class="row between" style="margin-top: 12rpx">
            <text class="muted">委外 {{ o.total_qty }} · 回货 {{ o.returned_qty }}</text>
            <text class="muted">约定 {{ o.agreed_due_date || "—" }}</text>
          </view>
          <view class="actions" v-if="canWrite && o.status === 'draft'">
            <button class="btn btn-solid btn-sm" @click="orderAction(o, 'issue')">发出委外单</button>
          </view>
        </view>
      </template>

      <template v-else-if="tab === 'partners'">
        <view v-if="!partners.length" class="empty">暂无厂商档案</view>
        <view v-for="p in partners" :key="p.id" class="card">
          <view class="row between">
            <view class="col grow">
              <view class="row gap8">
                <text class="title" style="font-size: 28rpx">{{ p.name }}</text>
                <text class="tag" :class="p.status === 'active' ? 'tag-green' : 'tag-gray'">{{ p.status === "active" ? "启用" : p.status }}</text>
              </view>
              <text class="muted">{{ p.code }} · {{ p.contact_name || "—" }} {{ p.contact_phone || "" }}</text>
            </view>
          </view>
        </view>
      </template>

      <template v-else-if="tab === 'collabs'">
        <view v-if="!collabs.length" class="empty">暂无协作授权</view>
        <view v-for="c in collabs" :key="c.id" class="card">
          <view class="row between">
            <view class="col grow">
              <view class="row gap8">
                <text class="title" style="font-size: 28rpx">{{ c.peer_tenant_code }}</text>
                <text class="tag tag-orange">{{ collabStatusText(c.status) }}</text>
              </view>
              <text class="muted">我方角色：{{ c.my_role === "consignor" ? "委外方" : "受托方" }} · {{ c.scope_note || "—" }}</text>
            </view>
          </view>
          <view class="actions" v-if="canWrite && c.status === 'pending'">
            <button class="btn btn-solid btn-sm" @click="collabAction(c, 'accept')">接受</button>
          </view>
        </view>
      </template>

      <template v-else-if="tab === 'assigned'">
        <view v-if="!assigned.length" class="empty">暂无受托任务</view>
        <view v-for="a in assigned" :key="a.id" class="card">
          <view class="row between">
            <view class="col grow">
              <text class="title" style="font-size: 28rpx">{{ a.order_no }}</text>
              <text class="muted">{{ a.customer_name || "—" }} · 数量 {{ a.total_qty }} · {{ a.scope_note || "—" }}</text>
            </view>
          </view>
        </view>
      </template>

      <template v-else>
        <view v-if="!settlements.length" class="empty">暂无结算单</view>
        <view v-for="s in settlements" :key="s.id" class="card">
          <view class="row between">
            <view class="col grow">
              <view class="row gap8">
                <text class="title" style="font-size: 28rpx">{{ s.settlement_no }}</text>
                <text class="tag tag-blue">{{ settleStatusText(s.status) }}</text>
              </view>
              <text class="muted">{{ s.order_no || s.outsourcing_order_no || "—" }} · {{ s.direction === "payable" ? "应付" : "应收" }}</text>
            </view>
            <text class="num" style="font-size: 34rpx">{{ Number(s.amount || 0) }}</text>
          </view>
          <view class="actions" v-if="canSettle">
            <button v-if="s.status === 'draft'" class="btn btn-solid btn-sm" @click="settleAction(s, 'confirm')">确认</button>
            <button v-else-if="s.status === 'confirmed'" class="btn btn-outline btn-sm" @click="settleAction(s, 'invoice')">开票</button>
            <button v-else-if="s.status === 'invoiced'" class="btn btn-outline btn-sm" @click="settleAction(s, 'pay')">收付款</button>
          </view>
        </view>
      </template>
    </template>
  </view>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { onLoad } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { auth } from "../../store/auth";

const canWrite = computed(() => auth.hasPerm("outsource:write"));
const canSettle = computed(() => auth.hasPerm("outsource:settle"));

const tabs = [
  { label: "委外单", value: "orders" },
  { label: "厂商档案", value: "partners" },
  { label: "协作授权", value: "collabs" },
  { label: "受托加工", value: "assigned" },
  { label: "结算", value: "settlements" },
];
const tab = ref("orders");
const loading = ref(false);
const orders = ref<any[]>([]);
const partners = ref<any[]>([]);
const collabs = ref<any[]>([]);
const assigned = ref<any[]>([]);
const settlements = ref<any[]>([]);

function switchTab(value: string) {
  tab.value = value;
  load();
}

async function load() {
  loading.value = true;
  try {
    if (tab.value === "orders") orders.value = (await request<{ items: any[] }>("/outsource/orders", { silent: true })).items || [];
    else if (tab.value === "partners") partners.value = (await request<{ items: any[] }>("/outsource/partners", { silent: true })).items || [];
    else if (tab.value === "collabs") collabs.value = (await request<{ items: any[] }>("/outsource/collaborations", { silent: true })).items || [];
    else if (tab.value === "assigned") assigned.value = (await request<{ items: any[] }>("/outsource/assigned", { silent: true })).items || [];
    else settlements.value = (await request<{ items: any[] }>("/outsource/settlements", { silent: true })).items || [];
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}

async function orderAction(item: any, action: string) {
  try {
    await request(`/outsource/orders/${item.id}/${action}`, { method: "POST", data: {} });
    uni.showToast({ title: "已发出", icon: "success" });
    load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "操作失败", icon: "none" });
  }
}
async function collabAction(item: any, action: string) {
  try {
    await request(`/outsource/collaborations/${item.id}/${action}`, { method: "POST", data: {} });
    uni.showToast({ title: "操作成功", icon: "success" });
    load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "操作失败", icon: "none" });
  }
}
async function settleAction(item: any, action: string) {
  uni.showModal({
    title: "确认操作",
    content: `确认${{ confirm: "确认结算单", invoice: "登记开票", pay: "登记收付款" }[action] || action} ${item.settlement_no}？`,
    success: async (res) => {
      if (!res.confirm) return;
      try {
        await request(`/outsource/settlements/${item.id}/${action}`, { method: "POST", data: {} });
        uni.showToast({ title: "操作成功", icon: "success" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "操作失败", icon: "none" });
      }
    },
  });
}

function orderStatusText(s: string) {
  return { draft: "草稿", issued: "已发出", in_transit: "在途", processing: "加工中", partially_returned: "部分回货", completed: "已完成", settled: "已结算", cancelled: "已取消" }[s] || s || "—";
}
function collabStatusText(s: string) {
  return { pending: "待确认", active: "生效中", suspended: "已暂停", terminated: "已终止" }[s] || s || "—";
}
function settleStatusText(s: string) {
  return { draft: "草稿", confirmed: "已确认", invoiced: "已开票", paid: "已收付" }[s] || s || "—";
}
function scopeText(s: string) {
  return { order: "整单", style: "款号", processes: "工序" }[s] || s || "—";
}
function pricingText(s: string) {
  return s === "piece" ? "计件" : s === "lump" ? "包价" : s || "—";
}

onLoad(load);
</script>

<style scoped>
.chips { display: flex; gap: 14rpx; flex-wrap: wrap; margin-bottom: 20rpx; }
.chip { padding: 10rpx 22rpx; border-radius: 999rpx; background: #fff; color: #64748b; font-size: 24rpx; }
.chip.on { background: #2563eb; color: #fff; }
</style>
