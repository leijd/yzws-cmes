<template>
  <BrandNavBar :title="pageTitle" />
  <view class="page">
    <view class="chips">
      <view v-for="t in tabs" :key="t.value" class="chip" :class="{ on: tab === t.value }" @click="switchTab(t.value)">{{ t.label }}</view>
    </view>

    <!-- 尾检 -->
    <template v-if="tab === 'final'">
      <view class="row between" style="margin-bottom: 16rpx">
        <text class="section-title" style="margin: 0">总检记录</text>
        <button class="btn btn-solid btn-sm" @click="openFinalSheet()">＋ 新建总检</button>
      </view>
      <view v-if="loading && !finalItems.length" class="empty">加载中…</view>
      <view v-else-if="!finalItems.length" class="empty">暂无总检记录</view>
      <view v-for="f in finalItems" :key="f.id" class="card">
        <view class="row between">
          <view class="col grow">
            <view class="row gap8">
              <text class="title" style="font-size: 28rpx">{{ f.inspection_no }}</text>
              <text class="tag" :class="finalStatusCls(f.status)">{{ finalStatusText(f.status) }}</text>
              <text class="muted">裁床单 {{ f.cutting_no || "—" }}</text>
            </view>
            <text class="muted">检 {{ f.inspected_qty }} · 合格 {{ f.passed_qty }} · 返工 {{ f.rework_qty }} · 报废 {{ f.scrapped_qty }}</text>
            <text v-if="f.status === 'void_pending'" class="muted" style="color: #c2410c">作废待确认：{{ voidConfirmText(f) }}</text>
          </view>
        </view>
        <view class="actions" v-if="f.status === 'pending' || f.status === 'confirmed' || f.status === 'void_pending'">
          <button v-if="f.status === 'pending' || f.status === 'confirmed'" class="btn btn-outline btn-sm" @click="openEditFinal(f)">编辑</button>
          <button v-if="f.status === 'pending'" class="btn btn-solid btn-sm" @click="confirmFinal(f)">确认</button>
          <button v-if="f.status === 'pending' || f.status === 'confirmed'" class="btn btn-danger btn-sm" @click="voidFinal(f)">作废</button>
          <button v-if="f.status === 'void_pending' && f.can_void_confirm" class="btn btn-solid btn-sm" @click="confirmVoidFinal(f)">确认作废</button>
          <button v-if="f.status === 'void_pending'" class="btn btn-outline btn-sm" @click="cancelVoidFinal(f)">取消作废</button>
        </view>
      </view>
    </template>

    <!-- 成品入库 -->
    <template v-else-if="tab === 'receipts'">
      <view class="row between" style="margin-bottom: 16rpx">
        <text class="section-title" style="margin: 0">成品入库单</text>
        <button class="btn btn-solid btn-sm" @click="openReceiptCreate">＋ 新建入库单</button>
      </view>
      <view class="search-bar" style="margin-bottom: 16rpx">
        <input class="input" v-model.trim="receiptQuery.keyword" placeholder="单号 / 工单 / 款号 / 品名" @confirm="load" />
        <button class="btn btn-outline" style="width: 120rpx; height: 80rpx; line-height: 80rpx" @click="load">查询</button>
      </view>
      <view class="row gap8" style="margin-bottom: 16rpx">
        <picker mode="date" :value="receiptQuery.date_from" @change="receiptQuery.date_from = $event.detail.value; load()">
          <view class="picker-box">{{ receiptQuery.date_from || "开始日期" }}</view>
        </picker>
        <picker mode="date" :value="receiptQuery.date_to" @change="receiptQuery.date_to = $event.detail.value; load()">
          <view class="picker-box">{{ receiptQuery.date_to || "结束日期" }}</view>
        </picker>
        <text v-if="receiptQuery.date_from || receiptQuery.date_to" class="muted" @click="clearReceiptQuery">清除日期</text>
      </view>
      <view v-if="loading && !receipts.length" class="empty">加载中…</view>
      <view v-else-if="!receipts.length" class="empty">暂无入库单</view>
      <view v-for="r in receipts" :key="r.id" class="card">
        <view class="row between">
          <view class="col grow">
            <view class="row gap8">
              <text class="title" style="font-size: 28rpx">{{ r.receipt_no }}</text>
              <text class="tag" :class="receiptStatusCls(r.status)">{{ receiptStatusText(r.status) }}</text>
            </view>
            <text class="muted">{{ r.work_order_code || "—" }} · {{ r.warehouse_name || "—" }}</text>
            <text class="muted">{{ r.product_name || "—" }}{{ r.style_no ? " · " + r.style_no : "" }}</text>
          </view>
          <view class="col" style="align-items: flex-end">
            <text class="num" style="font-size: 34rpx">{{ r.qty ?? 0 }}</text>
            <text class="muted">件</text>
          </view>
        </view>
        <view class="actions">
          <button v-if="r.status === 'draft'" class="btn btn-outline btn-sm" @click="openEditReceipt(r)">编辑</button>
          <button v-if="r.status === 'draft'" class="btn btn-outline btn-sm" @click="receiptAction(r, 'submit')">提交</button>
          <button v-if="r.status === 'pending_quality'" class="btn btn-outline btn-sm" @click="receiptAction(r, 'confirm-quality')">质检确认</button>
          <button v-if="r.status === 'pending_review'" class="btn btn-solid btn-sm" @click="receiptAction(r, 'approve')">入库审批</button>
          <button v-if="r.status !== 'voided' && r.status !== 'reversed'" class="btn btn-danger btn-sm" @click="voidReceipt(r)">作废</button>
        </view>
      </view>
    </template>

    <!-- 出货（场景接口：发货单号/项目编号/客户 + 发货日期范围查询） -->
    <template v-else-if="tab === 'shipments'">
      <view class="row between" style="margin-bottom: 16rpx">
        <text class="section-title" style="margin: 0">出货单</text>
        <view class="row gap8">
          <button class="btn btn-outline btn-sm" @click="warehouseSheet = true">＋ 仓库</button>
          <button class="btn btn-solid btn-sm" @click="openShipmentCreate">＋ 新建出货单</button>
        </view>
      </view>
      <view class="search-bar" style="margin-bottom: 16rpx">
        <input class="input" v-model.trim="shipmentQuery.keyword" placeholder="发货单号 / 项目编号 / 客户" @confirm="load" />
        <button class="btn btn-outline" style="width: 120rpx; height: 80rpx; line-height: 80rpx" @click="load">查询</button>
      </view>
      <view class="row gap8" style="margin-bottom: 16rpx">
        <picker mode="date" :value="shipmentQuery.date_from" @change="shipmentQuery.date_from = $event.detail.value; load()">
          <view class="picker-box">{{ shipmentQuery.date_from || "开始日期" }}</view>
        </picker>
        <picker mode="date" :value="shipmentQuery.date_to" @change="shipmentQuery.date_to = $event.detail.value; load()">
          <view class="picker-box">{{ shipmentQuery.date_to || "结束日期" }}</view>
        </picker>
        <text v-if="shipmentQuery.date_from || shipmentQuery.date_to" class="muted" @click="clearShipmentQuery">清除日期</text>
      </view>
      <view v-if="loading && !shipments.length" class="empty">加载中…</view>
      <view v-else-if="!shipments.length" class="empty">暂无出货单</view>
      <view v-for="s in shipments" :key="s.id" class="card">
        <view class="row between">
          <view class="col grow">
            <view class="row gap8">
              <text class="title" style="font-size: 28rpx">{{ s.title_prefix }}{{ s.shipment_no }}</text>
              <text class="tag" :class="s.status === 'confirmed' ? 'tag-green' : 'tag-orange'">{{ s.status === "confirmed" ? "已确认" : "草稿" }}</text>
              <text v-if="s.delivery_type" class="tag tag-blue">{{ s.delivery_type }}</text>
            </view>
            <text class="muted">{{ s.project_code || "—" }} · {{ s.counterparty || "—" }}</text>
            <text class="muted">数量 {{ s.qty }} · {{ s.shipment_date ? fmtDate(s.shipment_date) : "—" }}</text>
          </view>
        </view>
        <view class="actions">
          <button v-if="s.status === 'draft'" class="btn btn-solid btn-sm" @click="confirmShipment(s)">确认出货</button>
          <button v-if="s.status === 'confirmed'" class="btn btn-outline btn-sm" @click="openReturn(s)">退货</button>
        </view>
      </view>
    </template>

    <!-- 退货记录 -->
    <template v-else-if="tab === 'returns'">
      <view class="row between" style="margin-bottom: 16rpx">
        <text class="section-title" style="margin: 0">退货记录</text>
      </view>
      <view v-if="loading && !returns.length" class="empty">加载中…</view>
      <view v-else-if="!returns.length" class="empty">暂无退货记录</view>
      <view v-for="r in returns" :key="r.return_no" class="card">
        <view class="row between">
          <view class="col grow">
            <view class="row gap8">
              <text class="title" style="font-size: 28rpx">{{ r.return_no }}</text>
              <text class="tag" :class="r.status === 'posted' ? 'tag-green' : 'tag-orange'">{{ r.status === "posted" ? "已入账" : r.status }}</text>
            </view>
            <text class="muted">出货单 {{ r.shipment_no }} · {{ r.bundle_no }} 扎 · {{ r.color }} {{ r.size }} · 数量 {{ r.qty }}</text>
          </view>
        </view>
        <text v-if="r.reason" class="muted" style="margin-top: 8rpx">原因：{{ r.reason }}</text>
      </view>
    </template>

    <!-- 扎包查询 -->
    <template v-else-if="tab === 'bundles'">
      <view class="search-bar">
        <input class="input" v-model.trim="bundleKeyword" placeholder="扎号 / 颜色 / 尺码 搜索" @confirm="filterBundles" />
        <button class="btn btn-outline" style="width: 160rpx; height: 80rpx; line-height: 80rpx" @click="filterBundles">查询</button>
      </view>
      <view v-if="loading && !bundles.length" class="empty">加载中…</view>
      <view v-else-if="!filteredBundles.length" class="empty">暂无扎包</view>
      <view v-for="b in filteredBundles" :key="b.id" class="card row between">
        <view class="grow">
          <view class="row gap8">
            <text class="title" style="font-size: 28rpx">{{ b.bundle_no }} 扎</text>
            <text class="tag tag-blue">{{ b.status }}</text>
          </view>
          <text class="muted">{{ b.color }} {{ b.size }} · 床号 {{ b.bed_no || "--" }}</text>
        </view>
        <text class="num" style="font-size: 34rpx">{{ b.current_qty }}</text>
      </view>
    </template>

    <!-- 库存汇总 / 出入库台账 -->
    <template v-else>
      <view class="chips" style="margin-bottom: 16rpx">
        <view v-for="m in invModes" :key="m.value" class="chip" :class="{ on: invMode === m.value }" @click="switchInvMode(m.value)">{{ m.label }}</view>
      </view>

      <template v-if="invMode === 'material'">
        <view v-if="loading && !inventory.length" class="empty">加载中…</view>
        <view v-else-if="!inventory.length" class="empty">暂无物料库存数据</view>
        <view v-if="alertCount" class="card" style="border: 1px solid #fecaca">
          <text class="title" style="color: #b91c1c; font-size: 28rpx">⚠ {{ alertCount }} 项库存预警（缺料/低库存）</text>
        </view>
        <view v-for="v in inventory" :key="v.material_id + v.warehouse_id" class="card">
          <view class="row between">
            <view class="grow">
              <text class="title" style="font-size: 28rpx">{{ v.material_name }}</text>
              <text class="muted">{{ v.material_code }} · {{ v.specification || "无规格" }} · {{ v.warehouse_name }}</text>
            </view>
            <view class="col" style="align-items: flex-end">
              <text class="num" style="font-size: 34rpx" :class="{ 'text-red': v.alert_status !== 'normal' }">{{ Number(v.qty) }}</text>
              <text class="muted">{{ v.unit }}</text>
            </view>
          </view>
          <view class="row between" style="margin-top: 12rpx">
            <text class="muted">安全库存 {{ v.safety_stock }}</text>
            <text class="tag" :class="v.alert_status === 'out_of_stock' ? 'tag-red' : v.alert_status === 'low' ? 'tag-orange' : 'tag-green'">
              {{ v.alert_status === "out_of_stock" ? "缺料" : v.alert_status === "low" ? "低库存" : "正常" }}
            </text>
          </view>
        </view>
      </template>

      <template v-else-if="invMode === 'finished'">
        <view v-if="loading && !finishedStock.length" class="empty">加载中…</view>
        <view v-else-if="!finishedStock.length" class="empty">暂无成品库存数据</view>
        <view v-for="v in finishedStock" :key="v.bundle_id + v.warehouse_id" class="card">
          <view class="row between">
            <view class="grow">
              <text class="title" style="font-size: 28rpx">{{ v.product_name || "—" }}</text>
              <text class="muted">{{ v.style_no || "—" }} · 扎 {{ v.bundle_no || "—" }} · {{ v.color || "—" }}/{{ v.size || "—" }}</text>
              <text class="muted">{{ v.warehouse_name }}</text>
            </view>
            <view class="col" style="align-items: flex-end">
              <text class="num" style="font-size: 34rpx">{{ v.qty }}</text>
              <text class="muted">件</text>
            </view>
          </view>
        </view>
      </template>

      <template v-else>
        <view class="search-bar" style="margin-bottom: 16rpx">
          <input class="input" v-model.trim="ledgerKeyword" placeholder="单号 / 物料 / 扎号 / 款号" @confirm="reloadLedger" />
          <button class="btn btn-outline" style="width: 120rpx; height: 80rpx; line-height: 80rpx" @click="reloadLedger">查询</button>
        </view>
        <view v-if="loading && !ledger.length" class="empty">加载中…</view>
        <view v-else-if="!ledger.length" class="empty">暂无出入库流水</view>
        <view v-for="v in ledger" :key="v.id" class="card">
          <view class="row between">
            <view class="grow">
              <view class="row gap8">
                <text class="tag tag-blue">{{ v.biz_type }}</text>
                <text class="muted">{{ fmtDateTime(v.occurred_at) }}</text>
              </view>
              <text class="title" style="font-size: 28rpx">
                {{ invMode === "material_ledger" ? (v.material_code ? v.material_code + " · " : "") + v.material_name : (v.product_name || "—") }}
              </text>
              <text class="muted">
                {{ invMode === "material_ledger" ? (v.specification || "无规格") : `${v.style_no || "—"} · 扎 ${v.bundle_no || "—"} · ${v.color || "—"}/${v.size || "—"}` }}
              </text>
              <text class="muted">{{ v.warehouse_name }}{{ v.doc_no ? " · " + v.doc_no : "" }}</text>
            </view>
            <text class="num" style="font-size: 34rpx" :class="{ 'text-red': Number(v.qty) < 0 }">{{ Number(v.qty) > 0 ? "+" : "" }}{{ Number(v.qty) }}</text>
          </view>
        </view>
        <button v-if="ledgerHasMore" class="btn btn-outline btn-block" style="margin-top: 16rpx" @click="loadMoreLedger">加载更多</button>
      </template>
    </template>

    <!-- 新建总检弹层 -->
    <view v-if="finalSheet" class="sheet-mask" @click="finalSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">{{ editingFinalId ? "编辑总检" : "新建总检" }}</view>
        <view class="field">
          <text class="field-label">尾检单号</text>
          <input class="input" v-model.trim="finalForm.inspection_no" placeholder="留空自动生成" />
        </view>
        <view class="field">
          <text class="field-label required">工单</text>
          <picker :range="workOrderLabels" :value="finalWoIndex" @change="onFinalWoChange">
            <view class="picker-box">{{ workOrderLabels[finalWoIndex] || "选择工单" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">扎</text>
          <picker :range="bundleLabelsOfWo" :value="finalBundleIndex" @change="onFinalBundleChange">
            <view class="picker-box">{{ bundleLabelsOfWo[finalBundleIndex] || "选择扎" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label required">实际件数（最后工序已审）</text>
          <input class="input" :value="finalDisplayQty" disabled />
        </view>
        <view class="field">
          <text class="field-label required">合格数（自动计算）</text>
          <input class="input" :value="finalPassedQty" disabled />
        </view>
        <view class="field">
          <view class="row between" style="margin-bottom: 12rpx">
            <text class="field-label" style="margin: 0">问题件登记（合格件不录入）</text>
            <button class="btn btn-outline btn-sm" @click="addPiece">＋ 添加问题件</button>
          </view>
          <scroll-view scroll-y class="defect-table">
            <view v-for="(row, i) in finalPieces" :key="i" class="piece-card">
              <view class="row between" style="gap: 12rpx">
                <input class="input piece-no" v-model.trim="row.piece_no" placeholder="问题件 N" />
                <picker :range="['返工', '报废']" :value="row.disposal === 'scrapped' ? 1 : 0" @change="row.disposal = Number($event.detail.value) === 1 ? 'scrapped' : 'rework'">
                  <view class="picker-box piece-disposal">{{ row.disposal === "scrapped" ? "报废" : "返工" }}</view>
                </picker>
                <text class="piece-del" @click="finalPieces.splice(i, 1)">删除</text>
              </view>
              <picker :range="processLabels" :value="processIndexOf(row)" @change="onPieceProcess(row, $event.detail.value)">
                <view class="picker-box" style="margin-top: 12rpx">{{ processLabelOf(row) || "问题工序（报废可空）" }}</view>
              </picker>
              <input class="input" style="margin-top: 12rpx" v-model.trim="row.reason" placeholder="返工原因（非必填，如 打折/浮线/破洞）" />
              <picker :range="employeeLabels" :value="employeeIndexOf(row.operator_employee_id)" @change="row.operator_employee_id = employees[Number($event.detail.value)]?.id || ''; row.operator_name = employees[Number($event.detail.value)]?.name || ''">
                <view class="picker-box" style="margin-top: 12rpx">{{ operatorLabelOf(row) || "原工序报工人（自动带出，可手选）" }}</view>
              </picker>
            </view>
            <view v-if="!finalPieces.length" class="text-muted">暂无问题件；同一件衣服多个部位返工时，添加多行、填同一个问题件号</view>
          </scroll-view>
          <view class="defect-total">返工件数 {{ reworkPieceCount }} · 报废件数 {{ scrapPieceCount }} · 合格 {{ finalPassedQty }}</view>
        </view>
        <view class="field">
          <text class="field-label">返工责任人（返修人）</text>
          <picker :range="employeeLabels" :value="employeeIndexOf(finalForm.rework_employee_id)" @change="finalForm.rework_employee_id = employees[Number($event.detail.value)]?.id || ''">
            <view class="picker-box">{{ employees.find((e) => e.id === finalForm.rework_employee_id)?.name || "非必填" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">总检人</text>
          <input class="input" :value="currentFinalInspector" disabled />
        </view>
        <view class="field">
          <text class="field-label">备注</text>
          <input class="input" v-model.trim="finalForm.remark" placeholder="可选" />
        </view>
        <view v-if="finalError" class="error-text">{{ finalError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveFinal">{{ saving ? "保存中…" : "保存" }}</button>
      </view>
    </view>
    <!-- 退货弹层 -->
    <view v-if="returnSheet" class="sheet-mask" @click="returnSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">出货退货 · {{ returnTarget?.shipment_no }}</view>
        <view v-if="returnLinesLoading" class="empty">加载中…</view>
        <template v-else>
          <view class="field">
            <text class="field-label required">出货扎</text>
            <picker :range="returnLineLabels" :value="returnLineIndex" @change="returnLineIndex = $event.detail.value">
              <view class="picker-box">{{ returnLineLabels[returnLineIndex] || "选择出货扎" }}</view>
            </picker>
          </view>
          <view class="field">
            <text class="field-label required">退货数量</text>
            <input class="input" v-model="returnQty" type="number" />
          </view>
          <view class="field">
            <text class="field-label required">退货原因</text>
            <input class="input" v-model.trim="returnReason" placeholder="如 客户验货不合格" />
          </view>
          <view v-if="returnError" class="error-text">{{ returnError }}</view>
          <button class="btn btn-solid btn-block" :disabled="saving" @click="submitReturn">{{ saving ? "提交中…" : "提交退货" }}</button>
        </template>
      </view>
    </view>

    <!-- 新建/编辑入库单 -->
    <view v-if="receiptSheet" class="sheet-mask" @click="receiptSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">{{ editingReceiptId ? "编辑成品入库单" : "新建成品入库单" }}</view>
        <view class="field">
          <text class="field-label">入库单号</text>
          <input class="input" v-model.trim="receiptForm.receipt_no" :disabled="!!editingReceiptId" placeholder="留空自动生成（RKD-日期-流水）" />
        </view>
        <view class="field">
          <text class="field-label required">仓库</text>
          <picker :range="warehouseNames" :value="pickerIndex(receiptWarehouseIndex)" @change="receiptWarehouseIndex = Number($event.detail.value)">
            <view class="picker-box">{{ receiptWarehouseIndex >= 0 ? warehouseNames[receiptWarehouseIndex] : "选择仓库" }}</view>
          </picker>
        </view>
        <view class="field">
          <text class="field-label">工单</text>
          <view class="picker-box">{{ receiptWorkOrderLabel || "选扎后自动带出" }}</view>
        </view>
        <view class="divider"></view>
        <view class="row between" style="margin-bottom: 12rpx">
          <text class="section-title" style="margin: 0">入库明细（选扎带出可入余额）</text>
        </view>
        <view class="row" style="gap: 12rpx; margin-bottom: 16rpx">
          <button class="btn btn-outline btn-sm" @click="scanReceiptBundle">扫菲码 / 裁床单</button>
          <button class="btn btn-outline btn-sm" @click="openStylePicker">按款号选扎</button>
        </view>
        <view v-for="(line, i) in receiptForm.lines" :key="line.bundle_id" class="line-card">
          <view class="row between" style="margin-bottom: 8rpx">
            <text class="muted">扎 {{ line.bundle_no }} · {{ line.color || "—" }}/{{ line.size || "—" }}</text>
            <text class="remove" @click="receiptForm.lines.splice(i, 1)">删除</text>
          </view>
          <text class="muted">{{ line.product_name || "—" }}{{ line.style_no ? " · " + line.style_no : "" }} · 总检 {{ line.inspection_no || "—" }}</text>
          <view class="row" style="gap: 16rpx; margin-top: 12rpx">
            <view class="field grow">
              <text class="field-label required">入库件数</text>
              <input class="input" v-model="line.qty" type="number" />
            </view>
            <view class="field grow">
              <text class="field-label">可入余额</text>
              <view class="picker-box">{{ line.available }}</view>
            </view>
          </view>
        </view>
        <view v-if="receiptForm.lines.length" class="muted" style="margin-bottom: 12rpx">合计 {{ receiptTotalQty }} 件</view>
        <view v-else class="muted" style="margin-bottom: 12rpx">暂无明细：请扫菲码或按款号选扎添加；件数默认为该扎总检合格可入余额</view>
        <view v-if="formError" class="error-text">{{ formError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveReceipt">{{ saving ? "保存中…" : editingReceiptId ? "保存修改" : "保存入库单" }}</button>
      </view>
    </view>

    <!-- 按款号选扎 -->
    <view v-if="styleSheet" class="sheet-mask" @click="styleSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">按款号选扎</view>
        <view class="search-bar" style="margin-bottom: 16rpx">
          <input class="input" v-model.trim="styleKeyword" placeholder="输入款号或款号名称" @confirm="searchStyles" />
          <button class="btn btn-outline" style="width: 120rpx; height: 80rpx; line-height: 80rpx" @click="searchStyles">搜索</button>
        </view>
        <view v-if="styleMessage" class="error-text">{{ styleMessage }}</view>
        <view v-if="!styleSelected && styleOptions.length">
          <view v-for="s in styleOptions" :key="s.style_no" class="option-row" :class="{ 'option-disabled': !s.in_production }" @click="pickStyle(s)">
            <text>{{ s.style_no }} · {{ s.style_name || s.product_name }}</text>
            <text v-if="!s.in_production" class="muted">（无生产中工单）</text>
          </view>
        </view>
        <view v-else-if="!styleSelected && styleSearched" class="muted">没有匹配的款号</view>
        <view v-if="styleSelected && !styleOrder">
          <text class="section-title" style="margin: 0 0 12rpx">选择订单 · {{ styleSelected.style_no }}</text>
          <view v-for="o in styleOrders" :key="o.work_order_id" class="option-row" @click="pickOrder(o)">
            <text>{{ o.label }}</text>
            <text class="muted">工单 {{ o.work_order_code }}</text>
          </view>
          <text v-if="!styleOrders.length" class="muted">该款号没有生产中的工单</text>
          <text class="muted" style="margin-top: 12rpx" @click="styleSelected = null">重选款号</text>
        </view>
        <view v-if="styleOrder">
          <text class="section-title" style="margin: 0 0 12rpx">选择扎号 · {{ styleOrder.label }}</text>
          <view v-for="b in styleBundles" :key="b.bundle_id" class="option-row" @click="pickBundle(b)">
            <text>扎 {{ b.bundle_no }} · {{ b.color || "—" }}/{{ b.size || "—" }} · {{ b.current_qty }} 件</text>
          </view>
          <text v-if="!styleBundles.length" class="muted">该工单暂无扎号</text>
          <text class="muted" style="margin-top: 12rpx" @click="styleOrder = null">重选订单</text>
        </view>
      </view>
    </view>

    <!-- 新建出货单 -->
    <view v-if="shipmentSheet" class="sheet-mask" @click="shipmentSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">新建出货单</view>
        <view class="field">
          <text class="field-label required">出货单号</text>
          <input class="input" v-model.trim="shipmentForm.shipment_no" placeholder="如 SH-0001" />
        </view>
        <view class="field">
          <text class="field-label required">项目</text>
          <picker :range="projectLabels" :value="projectIndex" @change="projectIndex = $event.detail.value">
            <view class="picker-box">{{ projectLabels[projectIndex] || "选择项目" }}</view>
          </picker>
        </view>
        <view class="divider"></view>
        <view class="row between" style="margin-bottom: 12rpx">
          <text class="section-title" style="margin: 0">出货明细</text>
          <button class="btn btn-outline btn-sm" @click="addShipmentLine">＋ 添加行</button>
        </view>
        <view v-for="(line, i) in shipmentForm.lines" :key="i" class="line-card">
          <view class="row between" style="margin-bottom: 8rpx">
            <text class="muted">第 {{ i + 1 }} 行</text>
            <text v-if="shipmentForm.lines.length > 1" class="remove" @click="shipmentForm.lines.splice(i, 1)">删除</text>
          </view>
          <view class="field">
            <text class="field-label required">工单</text>
            <picker :range="workOrderLabels" :value="line.woIndex" @change="line.woIndex = $event.detail.value">
              <view class="picker-box">{{ workOrderLabels[line.woIndex] || "选择工单" }}</view>
            </picker>
          </view>
          <view class="field">
            <text class="field-label required">扎</text>
            <picker :range="bundleLabelsFor(line.woIndex)" :value="line.bundleIndex" @change="line.bundleIndex = $event.detail.value">
              <view class="picker-box">{{ bundleLabelsFor(line.woIndex)[line.bundleIndex] || "选择扎" }}</view>
            </picker>
          </view>
          <view class="field">
            <text class="field-label required">数量</text>
            <input class="input" v-model="line.qty" type="number" />
          </view>
        </view>
        <view v-if="formError" class="error-text">{{ formError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveShipment">{{ saving ? "保存中…" : "保存出货单" }}</button>
      </view>
    </view>

    <!-- 新建仓库 -->
    <view v-if="warehouseSheet" class="sheet-mask" @click="warehouseSheet = false">
      <view class="sheet" @click.stop>
        <view class="title" style="margin-bottom: 24rpx">新建成品仓</view>
        <view class="field">
          <text class="field-label required">仓库编码</text>
          <input class="input" v-model.trim="warehouseForm.code" placeholder="如 WH-F01" />
        </view>
        <view class="field">
          <text class="field-label required">仓库名称</text>
          <input class="input" v-model.trim="warehouseForm.name" placeholder="如 成品仓 1 号" />
        </view>
        <view v-if="formError" class="error-text">{{ formError }}</view>
        <button class="btn btn-solid btn-block" :disabled="saving" @click="saveWarehouse">{{ saving ? "保存中…" : "保存仓库" }}</button>
      </view>
    </view>
  </view>
</template>

<script setup lang="ts">
import { ref, computed, watch } from "vue";
import { onLoad, onShow } from "@dcloudio/uni-app";
import { request } from "../../utils/request";
import { fmtDate, fmtDateTime } from "../../utils/format";

interface FinalItem {
  id: string; inspection_no: string; work_order_id: string; bundle_id: string; cutting_no?: string;
  inspected_qty: number; passed_qty: number; rework_qty: number; scrapped_qty: number;
  status: string; version: number;
  remark?: string; rework_employee_id?: string; pieces?: any[];
  void_reason?: string; void_requested_by?: string;
  void_confirms?: { confirm_type: string; employee_id: string; employee_name: string; status: string }[];
  can_void_confirm?: boolean;
}
interface ReceiptItem {
  id: string; receipt_no: string; status: string; version: number; qty: number;
  work_order_code?: string; warehouse_name?: string; product_name?: string; style_no?: string; style_name?: string; created_at?: number;
}
interface ShipmentItem {
  id: string; shipment_no: string; status: string; version: number; qty: number;
  project_code?: string; counterparty?: string; delivery_type?: string; title_prefix?: string; shipment_date?: number;
}
interface BundleItem { id: string; work_order_id: string; bundle_no: string; bed_no: string; color: string; size: string; current_qty: number; status: string }
interface InventoryItem {
  material_id: string; material_code: string; material_name: string; specification?: string; unit: string;
  safety_stock: string; warehouse_id: string; warehouse_name: string; qty: string; alert_status: string;
}
interface WorkOrderOption { id: string; work_order_code: string }

const tabs = [
  { label: "总检", value: "final" },
  { label: "成品入库", value: "receipts" },
  { label: "出货", value: "shipments" },
  { label: "退货记录", value: "returns" },
  { label: "扎包查询", value: "bundles" },
  { label: "库存汇总", value: "inventory" },
];
const tab = ref("final");
const pageTitle = computed(() => tab.value === "final" ? "总检" : tab.value === "receipts" ? "成品入库" : tab.value === "shipments" ? "发货" : "质检与库存");
const loading = ref(false);
const saving = ref(false);

/* 退货 */
interface ReturnItem {
  return_no: string; shipment_no: string; project_code: string; work_order_code: string;
  bundle_no: string; color: string; size: string; qty: number; reason?: string; status: string;
}
interface ShipmentLine { bundle_id: string; bundle_no: string; color: string; size: string; returnable_qty: number }
const returns = ref<ReturnItem[]>([]);
const returnSheet = ref(false);
const returnTarget = ref<ShipmentItem | null>(null);
const returnLines = ref<ShipmentLine[]>([]);
const returnLinesLoading = ref(false);
const returnLineIndex = ref(0);
const returnQty = ref("");
const returnReason = ref("");
const returnError = ref("");
const returnLineLabels = computed(() =>
  returnLines.value.map((l) => `${l.bundle_no} 扎 · ${l.color} ${l.size} · 可退 ${l.returnable_qty}`)
);

/* 选项数据 */
interface WarehouseOption { id: string; name: string }
interface ProjectOption { id: string; project_code: string }
const warehouses = ref<WarehouseOption[]>([]);
const warehouseNames = computed(() => warehouses.value.map((w) => w.name));
const projects = ref<ProjectOption[]>([]);
const projectLabels = computed(() => projects.value.map((p) => p.project_code));
const projectIndex = ref(0);

/* 新建/编辑入库：明细按扎录入，件数默认取该扎已确认总检单的可入余额 */
interface ReceiptLineForm {
  bundle_id: string; bundle_no: string; inspection_id: string; inspection_no: string;
  product_name: string; style_no: string; color: string; size: string; qty: string | number; available: number;
}
const receiptSheet = ref(false);
const editingReceiptId = ref("");
const receiptWarehouseIndex = ref(-1);
/* picker 的 value 必须是非负下标；-1 表示未选择，显示占位文案 */
function pickerIndex(index: number) {
  return index < 0 ? 0 : index;
}
const receiptForm = ref({ receipt_no: "", work_order_id: "", lines: [] as ReceiptLineForm[] });
const receiptQuery = ref({ keyword: "", date_from: "", date_to: "" });
const receiptTotalQty = computed(() => receiptForm.value.lines.reduce((sum, l) => sum + Number(l.qty || 0), 0));
const receiptWorkOrderLabel = computed(() => workOrders.value.find((w) => w.id === receiptForm.value.work_order_id)?.work_order_code || "");
/* 按款号选扎：款号 → 订单 → 扎号 */
const styleSheet = ref(false);
const styleKeyword = ref("");
const styleMessage = ref("");
const styleSearched = ref(false);
const styleOptions = ref<any[]>([]);
const styleSelected = ref<any>(null);
const styleOrders = ref<any[]>([]);
const styleOrder = ref<any>(null);
const styleBundles = ref<any[]>([]);

/* 新建出货 */
interface ShipmentLineForm { woIndex: number; bundleIndex: number; qty: string }
const shipmentSheet = ref(false);
const shipmentForm = ref({ shipment_no: "", lines: [{ woIndex: 0, bundleIndex: 0, qty: "" }] as ShipmentLineForm[] });

/* 新建仓库 */
const warehouseSheet = ref(false);
const warehouseForm = ref({ code: "", name: "" });

const formError = ref("");

const finalItems = ref<FinalItem[]>([]);
const receipts = ref<ReceiptItem[]>([]);
const shipments = ref<ShipmentItem[]>([]);
/* 出货查询：场景接口支持 关键字（发货单号/项目编号/客户）+ 发货日期范围 */
const shipmentQuery = ref({ keyword: "", date_from: "", date_to: "" });
const bundles = ref<BundleItem[]>([]);
const inventory = ref<InventoryItem[]>([]);
const alertCount = ref(0);
/* 库存四种视图：物料库存 / 成品库存 / 物料台账 / 成品台账 */
interface FinishedStockItem {
  bundle_id: string; bundle_no: string; color: string; size: string; warehouse_id: string;
  warehouse_name: string; qty: number; style_no: string; product_name: string;
}
interface LedgerItem {
  id: string; occurred_at: number; biz_type: string; qty: string; warehouse_name: string;
  material_code: string; material_name: string; specification: string; unit: string;
  bundle_no: string; color: string; size: string; style_no: string; product_name: string; doc_no: string;
}
const invModes = [
  { label: "物料库存", value: "material" },
  { label: "成品库存", value: "finished" },
  { label: "物料台账", value: "material_ledger" },
  { label: "成品台账", value: "finished_ledger" },
];
const invMode = ref("material");
const finishedStock = ref<FinishedStockItem[]>([]);
const ledger = ref<LedgerItem[]>([]);
const ledgerKeyword = ref("");
const ledgerPage = ref(1);
const ledgerHasMore = ref(false);

const workOrders = ref<WorkOrderOption[]>([]);
const workOrderLabels = computed(() => workOrders.value.map((w) => w.work_order_code));
const finalWoIndex = ref(0);
const finalBundleIndex = ref(0);
const bundleLabelsOfWo = computed(() =>
  bundles.value.filter((b) => b.work_order_id === workOrders.value[finalWoIndex.value]?.id).map((b) => `${b.bundle_no} 扎 · ${b.color} ${b.size} · ${b.current_qty} 件`)
);

const bundleKeyword = ref("");
const filteredBundles = computed(() => {
  if (!bundleKeyword.value) return bundles.value;
  const k = bundleKeyword.value.toLowerCase();
  return bundles.value.filter((b) => `${b.bundle_no}${b.color}${b.size}`.toLowerCase().includes(k));
});

const finalSheet = ref(false);
const finalError = ref("");
const finalForm = ref({ inspection_no: "", inspected_qty: "", passed_qty: "", rework_qty: "0", scrapped_qty: "0", rework_employee_id: "", remark: "" });
const finalActualQty = ref(0);
const finalDefectRows = ref<any[]>([]);
/* 问题件明细（总检表新设计）：一行一个部位问题，同一问题件号多行为同一件多部位；返工/报废件数按件号去重 */
const finalPieces = ref<any[]>([]);
const finalProcesses = ref<any[]>([]);
const processLabels = computed(() => finalProcesses.value.map((p) => `${p.sequence_no ? p.sequence_no + ". " : ""}${p.process_name}`));
const employees = ref<any[]>([]);
const employeeLabels = computed(() => employees.value.map((e) => `${e.employee_no || ""} ${e.name}`.trim()));
/* 件号归一化：去除所有空格（含全角），避免「问题件 1」与「问题件1」被误判为两件 */
const normPieceNo = (s: any) => String(s || "").trim().replace(/[\s　]+/g, "");
const reworkPieceCount = computed(() => new Set(finalPieces.value.filter((r) => r.disposal !== "scrapped" && normPieceNo(r.piece_no)).map((r) => normPieceNo(r.piece_no))).size);
const scrapPieceCount = computed(() => new Set(finalPieces.value.filter((r) => r.disposal === "scrapped" && normPieceNo(r.piece_no)).map((r) => normPieceNo(r.piece_no))).size);
/* 编辑中的总检单 id；为空表示新增 */
const editingFinalId = ref("");
/* 编辑时该扎其它总检单已占用的件数（剩余可检 = 实际件数 - 其它单占用） */
const finalOtherUsedQty = computed(() => {
  if (!editingFinalId.value) return 0;
  const bundle = currentBundle();
  if (!bundle) return 0;
  return finalItems.value
    .filter((i: any) => i.bundle_id === bundle.id && i.id !== editingFinalId.value && i.status !== "reversed")
    .reduce((sum: number, i: any) => sum + Number(i.inspected_qty || 0), 0);
});
const finalDisplayQty = computed(() => Math.max(0, Number(finalActualQty.value || 0) - finalOtherUsedQty.value));
const finalPassedQty = computed(() => Math.max(0, Number(finalDisplayQty.value || 0) - reworkPieceCount.value - scrapPieceCount.value));
const currentFinalInspector = ref("当前登录用户");
function currentBundle() {
  const wo = workOrders.value[finalWoIndex.value];
  return bundles.value.filter((b) => b.work_order_id === wo?.id)[finalBundleIndex.value];
}
async function loadFinalDefectRows(bundleId: string) {
  finalDefectRows.value = [];
  finalProcesses.value = [];
  try {
    const res = await request<{ items: any[] }>(`/process-inspections/reported-processes?bundle_id=${bundleId}`, { silent: true });
    finalProcesses.value = res.items || [];
  } catch {
    finalProcesses.value = [];
  }
}
async function loadFinalActualQty() {
  finalActualQty.value = 0;
  finalForm.value.inspected_qty = "";
  const bundle = currentBundle();
  if (!bundle) return;
  void loadFinalDefectRows(bundle.id);
  try {
    const res = await request<{ actual_qty: number }>(`/bundles/${bundle.id}/inspection-actual-qty`, { silent: true });
    finalActualQty.value = Number(res.actual_qty || 0);
    finalForm.value.inspected_qty = String(finalActualQty.value);
  } catch {
    finalActualQty.value = 0;
    finalForm.value.inspected_qty = "";
  }
}
watch([finalWoIndex, finalBundleIndex], () => void loadFinalActualQty());
function blankPiece() {
  const used = finalPieces.value.map((r) => {
    const m = /(\d+)\s*$/.exec(normPieceNo(r.piece_no));
    return m ? Number(m[1]) : 0;
  });
  const next = (used.length ? Math.max(...used) : 0) + 1;
  return { piece_no: `问题件${next}`, disposal: "rework", process_snapshot_id: "", reason: "", operator_employee_id: "", operator_name: "" };
}
function addPiece() {
  finalPieces.value.push(blankPiece());
}
function processIndexOf(row: any) {
  const idx = finalProcesses.value.findIndex((p) => p.process_snapshot_id === row.process_snapshot_id);
  return idx < 0 ? 0 : idx;
}
function processLabelOf(row: any) {
  const p = finalProcesses.value.find((x) => x.process_snapshot_id === row.process_snapshot_id);
  return p ? `${p.sequence_no ? p.sequence_no + ". " : ""}${p.process_name}` : "";
}
/* 选问题工序后按扎号+工序反查报工人自动带出；查不到留空可手选 */
async function onPieceProcess(row: any, index: number) {
  const p = finalProcesses.value[Number(index)];
  row.process_snapshot_id = p?.process_snapshot_id || "";
  row.operator_employee_id = "";
  row.operator_name = "";
  const bundle = currentBundle();
  if (!p || !bundle) return;
  try {
    const res = await request<{ employee_id: string; employee_name: string }>(`/bundles/${bundle.id}/process-operator?process_snapshot_id=${p.process_snapshot_id}`, { silent: true });
    if (res.employee_id) {
      row.operator_employee_id = res.employee_id;
      row.operator_name = res.employee_name || "";
      if (!employees.value.some((e) => e.id === res.employee_id)) {
        employees.value = [...employees.value, { id: res.employee_id, name: res.employee_name, employee_no: "" }];
      }
    }
  } catch { /* 查不到允许手选 */ }
}
function employeeIndexOf(id: string) {
  const idx = employees.value.findIndex((e) => e.id === id);
  return idx < 0 ? 0 : idx;
}
function operatorLabelOf(row: any) {
  const e = employees.value.find((x) => x.id === row.operator_employee_id);
  return e ? `${e.employee_no || ""} ${e.name}`.trim() : row.operator_name || "";
}
function onFinalWoChange(e: any) {
  finalWoIndex.value = Number(e.detail.value);
  finalBundleIndex.value = 0;
  finalPieces.value = [];
}
function onFinalBundleChange(e: any) {
  finalBundleIndex.value = Number(e.detail.value);
  finalPieces.value = [];
}
function openFinalSheet() {
  editingFinalId.value = "";
  finalForm.value = { inspection_no: "", inspected_qty: "", passed_qty: "", rework_qty: "0", scrapped_qty: "0", rework_employee_id: "", remark: "" };
  finalActualQty.value = 0;
  finalDefectRows.value = [];
  finalProcesses.value = [];
  finalPieces.value = [];
  finalWoIndex.value = 0;
  finalBundleIndex.value = 0;
  finalError.value = "";
  finalSheet.value = true;
}
/* 编辑待确认的总检单：回显单号/扎/返工责任人/备注/问题件明细 */
function openEditFinal(f: any) {
  editingFinalId.value = f.id;
  finalForm.value = { inspection_no: f.inspection_no || "", inspected_qty: "", passed_qty: "", rework_qty: "0", scrapped_qty: "0", rework_employee_id: f.rework_employee_id || "", remark: f.remark || "" };
  const woIdx = workOrders.value.findIndex((w) => w.id === f.work_order_id);
  finalWoIndex.value = woIdx < 0 ? 0 : woIdx;
  const wo = workOrders.value[finalWoIndex.value];
  const bIdx = bundles.value.filter((b) => b.work_order_id === wo?.id).findIndex((b) => b.id === f.bundle_id);
  finalBundleIndex.value = bIdx < 0 ? 0 : bIdx;
  finalPieces.value = (f.pieces || []).map((x: any) => ({ piece_no: x.piece_no, disposal: x.disposal || "rework", process_snapshot_id: x.process_snapshot_id || "", reason: x.reason || "", operator_employee_id: x.operator_employee_id || "", operator_name: x.operator_name || "" }));
  finalError.value = "";
  finalSheet.value = true;
}

function receiptStatusText(s: string) {
  const map: Record<string, string> = { draft: "草稿", pending_quality: "待质检", pending_review: "待审批", approved: "已入库", reversed: "已冲销", voided: "已作废" };
  return map[s] || s || "--";
}
function receiptStatusCls(s: string) {
  return s === "approved" ? "tag-green" : s === "reversed" || s === "voided" ? "tag-gray" : s === "draft" ? "tag-gray" : "tag-orange";
}

function switchTab(v: string) {
  tab.value = v;
  load();
}

async function load() {
  loading.value = true;
  try {
    if (tab.value === "final") {
      const res = await request<{ items: FinalItem[] }>("/final-inspections", { silent: true });
      finalItems.value = res.items || [];
    } else if (tab.value === "receipts") {
      const res = await request<{ items: ReceiptItem[] }>(`/finished-receipts${receiptQuerySuffix()}`, { silent: true });
      receipts.value = res.items || [];
    } else if (tab.value === "shipments") {
      const res = await request<{ items: ShipmentItem[] }>(`/scene/shipments${shipmentQuerySuffix()}`, { silent: true });
      shipments.value = res.items || [];
    } else if (tab.value === "returns") {
      const res = await request<{ items: ReturnItem[] }>("/shipment-returns", { silent: true });
      returns.value = res.items || [];
    } else if (tab.value === "bundles") {
      const res = await request<{ items: BundleItem[] }>("/bundles", { silent: true });
      bundles.value = res.items || [];
    } else {
      await loadInventory();
    }
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  } finally {
    loading.value = false;
  }
}

function filterBundles() { /* 触发 computed 重新计算 */ }

/* ===== 库存视图（与网页库存台账同一口径） ===== */

function switchInvMode(mode: string) {
  invMode.value = mode;
  load();
}
async function loadInventory() {
  if (invMode.value === "material" || invMode.value === "finished") {
    const res = await request<{ items: any[]; alert_count?: number }>(`/inventory/summary?inventory_type=${invMode.value}`, { silent: true });
    if (invMode.value === "material") {
      inventory.value = res.items || [];
      alertCount.value = res.alert_count || 0;
    } else {
      finishedStock.value = res.items || [];
    }
    return;
  }
  await loadLedger(1);
}
async function loadLedger(page: number) {
  const inventoryType = invMode.value === "material_ledger" ? "material" : "finished";
  const parts = [`inventory_type=${inventoryType}`, `page=${page}`, "page_size=50"];
  if (ledgerKeyword.value.trim()) parts.push(`keyword=${encodeURIComponent(ledgerKeyword.value.trim())}`);
  const res = await request<{ items: LedgerItem[]; has_more: boolean }>(`/inventory/ledger?${parts.join("&")}`, { silent: true });
  ledger.value = page <= 1 ? (res.items || []) : [...ledger.value, ...(res.items || [])];
  ledgerPage.value = page;
  ledgerHasMore.value = !!res.has_more;
}
async function reloadLedger() {
  try {
    await loadLedger(1);
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "查询失败", icon: "none" });
  }
}
async function loadMoreLedger() {
  try {
    await loadLedger(ledgerPage.value + 1);
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载失败", icon: "none" });
  }
}

/* 总检状态显示与作废二次确认 */
function finalStatusText(s: string) {
  return ({ pending: "待确认", confirmed: "已确认", void_pending: "作废待确认", voided: "已作废", reversed: "已冲销" } as Record<string, string>)[s] || s || "--";
}
function finalStatusCls(s: string) {
  return s === "confirmed" ? "tag-green" : s === "voided" || s === "reversed" ? "tag-gray" : s === "void_pending" ? "tag-red" : "tag-orange";
}
function voidConfirmText(f: FinalItem) {
  const pending = (f.void_confirms || []).filter((c) => c.status === "pending");
  if (!pending.length) return "—";
  return pending.map((c) => (c.confirm_type === "manager" ? "经理/厂长" : c.employee_name || "工人")).join("、");
}
/* 作废：待确认直接作废；已确认需二次确认（涉及工人逐一确认 / 经理厂长确认） */
function voidFinal(f: FinalItem) {
  uni.showModal({
    title: "作废总检单",
    editable: true,
    placeholderText: "请填写作废原因",
    content: "",
    success: async (res) => {
      if (!res.confirm) return;
      const reason = (res.content || "").trim();
      if (!reason) { uni.showToast({ title: "请填写作废原因", icon: "none" }); return; }
      try {
        const r = await request<{ status: string; need?: string; workers?: string[] }>(`/final-inspections/${f.id}/void`, { method: "POST", data: { reason } });
        if (r.status === "void_pending") {
          uni.showToast({ title: r.need === "workers" ? `待涉及工人（${(r.workers || []).length} 人）确认` : "待经理/厂长确认", icon: "none" });
        } else {
          uni.showToast({ title: "已作废", icon: "none" });
        }
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "作废失败", icon: "none" });
      }
    },
  });
}
function confirmVoidFinal(f: FinalItem) {
  uni.showModal({
    title: "确认作废",
    content: `确认作废总检单 ${f.inspection_no}？`,
    success: async (res) => {
      if (!res.confirm) return;
      try {
        const r = await request<{ status: string; remaining_confirms: number }>(`/final-inspections/${f.id}/void-confirm`, { method: "POST", data: {} });
        uni.showToast({ title: r.status === "voided" ? "已作废" : `已确认，待其余 ${r.remaining_confirms} 人确认`, icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "确认失败", icon: "none" });
      }
    },
  });
}
function cancelVoidFinal(f: FinalItem) {
  uni.showModal({
    title: "取消作废",
    content: "取消作废申请，恢复为已确认？",
    success: async (res) => {
      if (!res.confirm) return;
      try {
        await request(`/final-inspections/${f.id}/void-cancel`, { method: "POST", data: {} });
        uni.showToast({ title: "已取消作废申请", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "取消失败", icon: "none" });
      }
    },
  });
}

async function confirmFinal(f: FinalItem) {
  /* 流转到下一步（尾检生效，可进入入库/返工）：弹窗确认 */
  const ok = await new Promise<boolean>((resolve) => {
    uni.showModal({
      title: "确认尾检",
      content: `确认尾检 ${f.inspection_no}？\n检 ${f.inspected_qty} · 合格 ${f.passed_qty} · 返工 ${f.rework_qty} · 报废 ${f.scrapped_qty}；确认后生效。`,
      success: (r) => resolve(!!r.confirm),
    });
  });
  if (!ok) return;
  try {
    await request(`/final-inspections/${f.id}/confirm`, { method: "POST", data: { version: f.version } });
    uni.showToast({ title: "已确认", icon: "none" });
    load();
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "确认失败", icon: "none" });
  }
}

function receiptAction(r: ReceiptItem, act: "submit" | "confirm-quality" | "approve") {
  const textMap: Record<string, string> = { submit: "提交", "confirm-quality": "质检确认", approve: "入库审批" };
  uni.showModal({
    title: textMap[act],
    content: `确定${textMap[act]}入库单「${r.receipt_no}」吗？`,
    success: async (res) => {
      if (!res.confirm) return;
      try {
        await request(`/finished-receipts/${r.id}/${act}`, { method: "POST", data: { version: r.version } });
        uni.showToast({ title: "操作成功", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "操作失败", icon: "none" });
      }
    },
  });
}

function confirmShipment(s: ShipmentItem) {
  uni.showModal({
    title: "确认出货",
    content: `确定出货「${s.shipment_no}」吗？确认后扣减成品库存。`,
    success: async (res) => {
      if (!res.confirm) return;
      try {
        await request(`/shipments/${s.id}/confirm`, { method: "POST", data: { version: s.version } });
        uni.showToast({ title: "已确认", icon: "none" });
        load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "确认失败", icon: "none" });
      }
    },
  });
}

async function saveFinal() {
  finalError.value = "";
  const f = finalForm.value;
  const wo = workOrders.value[finalWoIndex.value];
  const bundle = currentBundle();
  if (!wo || !bundle) { finalError.value = "请选择工单与扎"; return; }
  const rows = finalPieces.value.filter((r) => normPieceNo(r.piece_no) || r.process_snapshot_id || String(r.reason || "").trim() || r.operator_employee_id);
  if (rows.some((r) => !normPieceNo(r.piece_no))) { finalError.value = "问题件号必填"; return; }
  const disposalMap = new Map<string, string>();
  for (const r of rows) {
    const no = normPieceNo(r.piece_no);
    const prev = disposalMap.get(no);
    if (prev && prev !== r.disposal) { finalError.value = `问题件 ${no} 的处置方式只能取其一（不能既返工又报废）`; return; }
    disposalMap.set(no, r.disposal);
  }
  if (finalDisplayQty.value <= 0) { finalError.value = "该扎没有审核后实际件数"; return; }
  if (reworkPieceCount.value + scrapPieceCount.value > finalDisplayQty.value) { finalError.value = "返工件数+报废件数不能大于实际件数"; return; }
  saving.value = true;
  try {
    const payload = {
      inspection_no: f.inspection_no,
      work_order_id: wo.id,
      bundle_id: bundle.id,
      inspected_qty: finalDisplayQty.value,
      passed_qty: finalPassedQty.value,
      rework_qty: reworkPieceCount.value,
      scrapped_qty: scrapPieceCount.value,
      rework_employee_id: f.rework_employee_id || undefined,
      pieces: rows.map((r) => ({
        piece_no: normPieceNo(r.piece_no),
        disposal: r.disposal,
        process_snapshot_id: r.process_snapshot_id || "",
        reason: String(r.reason || "").trim() || undefined,
        operator_employee_id: r.operator_employee_id || undefined,
      })),
      remark: f.remark || undefined,
    };
    if (editingFinalId.value) {
      await request(`/final-inspections/${editingFinalId.value}`, { method: "PATCH", data: payload });
      uni.showToast({ title: "总检单已更新", icon: "none" });
    } else {
      await request("/final-inspections", { method: "POST", data: payload, idempotency: true });
      uni.showToast({ title: "尾检已创建", icon: "none" });
    }
    finalSheet.value = false;
    editingFinalId.value = "";
    load();
  } catch (e) {
    finalError.value = (e as Error).message || "保存失败";
  } finally {
    saving.value = false;
  }
}

onLoad((query) => {
  const q = (query || {}) as Record<string, string>;
  if (["final", "receipts", "shipments"].includes(q.tab || "")) tab.value = q.tab || "final";
  load();
  Promise.all([
    request<{ items: WorkOrderOption[] }>("/work-orders", { silent: true }).then((r) => (workOrders.value = r.items || [])),
    request<{ items: BundleItem[] }>("/bundles", { silent: true }).then((r) => (bundles.value = r.items || [])),
    request<{ items: WarehouseOption[] }>("/warehouses", { silent: true }).then((r) => (warehouses.value = r.items || [])),
    request<{ items: ProjectOption[] }>("/projects", { silent: true }).then((r) => (projects.value = r.items || [])),
    request<{ items: FinalItem[] }>("/final-inspections", { silent: true }).then((r) => (finalItems.value = r.items || [])),
    request<{ items: any[] }>("/employees", { silent: true }).then((r) => (employees.value = r.items || [])).catch(() => {}),
  ]).catch(() => {});
});
/* ===== 退货 ===== */

async function openReturn(s: ShipmentItem) {
  returnTarget.value = s;
  returnSheet.value = true;
  returnLinesLoading.value = true;
  returnLineIndex.value = 0;
  returnQty.value = "";
  returnReason.value = "";
  returnError.value = "";
  try {
    const res = await request<{ lines: ShipmentLine[] }>(`/shipments/${s.id}`, { silent: true });
    returnLines.value = (res.lines || []).filter((l) => l.returnable_qty > 0);
  } catch (e) {
    returnError.value = (e as Error).message || "加载出货明细失败";
  } finally {
    returnLinesLoading.value = false;
  }
}

async function submitReturn() {
  returnError.value = "";
  const s = returnTarget.value;
  const line = returnLines.value[returnLineIndex.value];
  if (!s || !line) { returnError.value = "请选择出货扎"; return; }
  const qty = Number(returnQty.value);
  if (!qty || qty <= 0) { returnError.value = "请填写退货数量"; return; }
  if (qty > line.returnable_qty) {
    returnError.value = `退货数量不能超过可退余额 ${line.returnable_qty}`;
    return;
  }
  if (!returnReason.value) { returnError.value = "请填写退货原因"; return; }
  saving.value = true;
  try {
    await request(`/shipments/${s.id}/returns`, {
      method: "POST",
      data: { bundle_id: line.bundle_id, qty, reason: returnReason.value },
      idempotency: true,
    });
    uni.showToast({ title: "退货已提交", icon: "none" });
    returnSheet.value = false;
    load();
  } catch (e) {
    returnError.value = (e as Error).message || "退货失败";
  } finally {
    saving.value = false;
  }
}

/* ===== 新建/编辑入库 ===== */

/* 创建时间范围转微秒（与网页入库查询同一口径） */
function toMicros(date: string, endOfDay: boolean) {
  if (!date) return 0;
  const d = new Date(`${date}T${endOfDay ? "23:59:59" : "00:00:00"}`);
  return Number.isNaN(d.getTime()) ? 0 : d.getTime() * 1000;
}
/* 关键字 + 日期范围转查询串（入库/出货列表共用，日期按微秒与后端口径一致） */
function rangeSuffix(q: { keyword: string; date_from: string; date_to: string }) {
  const parts: string[] = [];
  if (q.keyword.trim()) parts.push(`keyword=${encodeURIComponent(q.keyword.trim())}`);
  const from = toMicros(q.date_from, false);
  if (from) parts.push(`date_from=${from}`);
  const to = toMicros(q.date_to, true);
  if (to) parts.push(`date_to=${to}`);
  return parts.length ? `?${parts.join("&")}` : "";
}
function receiptQuerySuffix() {
  return rangeSuffix(receiptQuery.value);
}
function shipmentQuerySuffix() {
  return rangeSuffix(shipmentQuery.value);
}
function clearReceiptQuery() {
  receiptQuery.value = { keyword: "", date_from: "", date_to: "" };
  load();
}
function clearShipmentQuery() {
  shipmentQuery.value = { keyword: "", date_from: "", date_to: "" };
  load();
}

function openReceiptCreate() {
  editingReceiptId.value = "";
  receiptForm.value = { receipt_no: "", work_order_id: "", lines: [] };
  receiptWarehouseIndex.value = -1;
  formError.value = "";
  receiptSheet.value = true;
}

/* 编辑草稿入库单：回显仓库与明细行（含扎号/总检单号/品名款号/可入余额） */
async function openEditReceipt(r: ReceiptItem) {
  formError.value = "";
  try {
    const data = await request<{ header: any; lines: any[] }>(`/finished-receipts/${r.id}`);
    const h = data.header || {};
    editingReceiptId.value = r.id;
    receiptForm.value = {
      receipt_no: h.receipt_no || "",
      work_order_id: h.work_order_id || "",
      lines: (data.lines || []).map((l: any) => ({
        bundle_id: l.bundle_id,
        bundle_no: l.bundle_no || "",
        inspection_id: l.inspection_id,
        inspection_no: l.inspection_no || "",
        product_name: l.product_name || "",
        style_no: l.style_no || "",
        color: l.color || "",
        size: l.size || "",
        qty: Number(l.qty),
        available: Number(l.available_qty),
      })),
    };
    const wIdx = warehouses.value.findIndex((w) => w.id === h.warehouse_id);
    receiptWarehouseIndex.value = wIdx < 0 ? -1 : wIdx;
    receiptSheet.value = true;
  } catch (e) {
    uni.showToast({ title: (e as Error).message || "加载入库单失败", icon: "none" });
  }
}

/* 选扎后带出：该扎已确认总检单的可入余额（合格数-已入库数），件数默认取可入余额 */
async function onEntryBundle(b: any) {
  formError.value = "";
  if (!b?.bundle_id) return;
  if (receiptForm.value.lines.some((l) => l.bundle_id === b.bundle_id)) {
    formError.value = `扎 ${b.bundle_no} 已在明细中，请直接修改件数`;
    return;
  }
  if (receiptForm.value.work_order_id && b.work_order_id && receiptForm.value.work_order_id !== b.work_order_id) {
    formError.value = "同一张入库单的明细必须属于同一工单";
    return;
  }
  try {
    const res = await request<{ items: any[] }>(`/bundles/${b.bundle_id}/receivable-inspections`, { silent: true });
    const insp = (res.items || []).filter((i) => Number(i.available_qty) > 0)[0];
    if (!insp) {
      formError.value = `扎 ${b.bundle_no} 没有可入库的已确认总检单（需先总检确认且合格数未入完）`;
      return;
    }
    if (!receiptForm.value.work_order_id) {
      receiptForm.value.work_order_id = insp.work_order_id || b.work_order_id || "";
    }
    receiptForm.value.lines.push({
      bundle_id: b.bundle_id,
      bundle_no: b.bundle_no,
      inspection_id: insp.id,
      inspection_no: insp.inspection_no || "",
      product_name: b.product_name || "",
      style_no: b.style_no || "",
      color: b.color || "",
      size: b.size || "",
      qty: Number(insp.available_qty),
      available: Number(insp.available_qty),
    });
  } catch (e) {
    formError.value = (e as Error).message || "查询可入余额失败";
  }
}

/* 扫菲码 / 裁床单二维码：App 端走原生扫码页，结果经本地存储回传（见 onShow） */
const RECEIPT_SCAN_KEY = "clothp_report_scan_result";
function scanReceiptBundle() {
  // #ifdef APP-PLUS
  uni.navigateTo({ url: "/pages/report/scan-camera" });
  // #endif
  // #ifndef APP-PLUS
  uni.scanCode({
    onlyFromCamera: true,
    success: (res) => void resolveReceiptCode(res.result || ""),
    fail: () => {},
  });
  // #endif
}
async function resolveReceiptCode(code: string) {
  if (!code) return;
  try {
    const res = await request<{
      bundle_id: string; work_order_id: string; bundle_no: string; color: string; size: string;
      style_no: string; product_name: string;
    }>("/scan/resolve", { method: "POST", data: { payload: code.trim() } });
    if (!res.bundle_id) {
      formError.value = "未识别出扎号，请确认扫码内容";
      return;
    }
    await onEntryBundle(res);
  } catch (e) {
    formError.value = (e as Error).message || "扫码解析失败";
  }
}

/* 按款号选扎：款号 → 生产中的订单 → 扎号 */
function openStylePicker() {
  styleKeyword.value = "";
  styleMessage.value = "";
  styleSearched.value = false;
  styleOptions.value = [];
  styleSelected.value = null;
  styleOrders.value = [];
  styleOrder.value = null;
  styleBundles.value = [];
  styleSheet.value = true;
}
async function searchStyles() {
  styleMessage.value = "";
  if (!styleKeyword.value.trim()) {
    styleMessage.value = "请输入款号或款号名称";
    return;
  }
  try {
    const res = await request<{ items: any[] }>(`/report-options/styles?keyword=${encodeURIComponent(styleKeyword.value.trim())}`, { silent: true });
    styleOptions.value = res.items || [];
    styleSearched.value = true;
  } catch (e) {
    styleMessage.value = (e as Error).message || "搜索失败";
  }
}
async function pickStyle(s: any) {
  if (!s.in_production) {
    styleMessage.value = `款号 ${s.style_no} 没有生产中的工单`;
    return;
  }
  styleMessage.value = "";
  styleSelected.value = s;
  styleOrders.value = [];
  styleOrder.value = null;
  styleBundles.value = [];
  try {
    const res = await request<{ items: any[] }>(`/report-options/orders?style_no=${encodeURIComponent(s.style_no)}`, { silent: true });
    styleOrders.value = res.items || [];
    if (styleOrders.value.length === 1) await pickOrder(styleOrders.value[0]);
  } catch (e) {
    styleMessage.value = (e as Error).message || "加载订单失败";
    styleSelected.value = null;
  }
}
async function pickOrder(o: any) {
  styleOrder.value = o;
  styleBundles.value = [];
  try {
    const res = await request<{ items: any[] }>(`/report-options/bundles?work_order_id=${o.work_order_id}`, { silent: true });
    styleBundles.value = res.items || [];
  } catch (e) {
    styleMessage.value = (e as Error).message || "加载扎号失败";
    styleOrder.value = null;
  }
}
async function pickBundle(b: any) {
  await onEntryBundle({
    bundle_id: b.bundle_id,
    work_order_id: styleOrder.value?.work_order_id || "",
    bundle_no: b.bundle_no,
    color: b.color,
    size: b.size,
    style_no: styleSelected.value?.style_no || "",
    product_name: styleSelected.value?.style_name || styleSelected.value?.product_name || "",
  });
  if (!formError.value) styleSheet.value = false;
}

async function saveReceipt() {
  formError.value = "";
  const f = receiptForm.value;
  const wh = warehouses.value[receiptWarehouseIndex.value];
  if (!wh) { formError.value = "请选择仓库"; return; }
  if (!f.work_order_id) { formError.value = "请先扫菲码或按款号选扎带出工单"; return; }
  if (!f.lines.length) { formError.value = "请至少添加一行入库明细"; return; }
  for (const [i, l] of f.lines.entries()) {
    if (!l.inspection_id) { formError.value = `第 ${i + 1} 行缺少已确认总检单`; return; }
    if (!(Number(l.qty) > 0)) { formError.value = `第 ${i + 1} 行件数必须大于 0`; return; }
    if (Number(l.qty) > l.available) { formError.value = `第 ${i + 1} 行件数不能超过可入余额 ${l.available}`; return; }
  }
  saving.value = true;
  try {
    const lines = f.lines.map((l) => ({ bundle_id: l.bundle_id, inspection_id: l.inspection_id, qty: Number(l.qty) }));
    if (editingReceiptId.value) {
      await request(`/finished-receipts/${editingReceiptId.value}`, { method: "PATCH", data: { warehouse_id: wh.id, lines } });
      uni.showToast({ title: "入库单已更新", icon: "none" });
    } else {
      const res = await request<{ receipt_no?: string }>("/finished-receipts", {
        method: "POST",
        data: { receipt_no: f.receipt_no.trim(), work_order_id: f.work_order_id, warehouse_id: wh.id, lines },
        idempotency: true,
      });
      uni.showToast({ title: res.receipt_no ? `已创建（单号 ${res.receipt_no}）` : "入库单已创建", icon: "none" });
    }
    receiptSheet.value = false;
    editingReceiptId.value = "";
    await load();
  } catch (e) {
    formError.value = (e as Error).message || "保存失败";
  } finally {
    saving.value = false;
  }
}

/* 入库单可作废不可删除：已入库的作废后库存回补 */
function voidReceipt(r: ReceiptItem) {
  uni.showModal({
    title: "作废入库单",
    editable: true,
    placeholderText: r.status === "approved" ? "请填写作废原因（已入库的库存将回补）" : "请填写作废原因",
    content: "",
    success: async (res) => {
      if (!res.confirm) return;
      const reason = (res.content || "").trim();
      if (!reason) { uni.showToast({ title: "请填写作废原因", icon: "none" }); return; }
      try {
        await request(`/finished-receipts/${r.id}/void`, { method: "POST", data: { version: r.version, reason } });
        uni.showToast({ title: "入库单已作废", icon: "none" });
        await load();
      } catch (e) {
        uni.showToast({ title: (e as Error).message || "作废失败", icon: "none" });
      }
    },
  });
}

/* ===== 新建出货 ===== */

function addShipmentLine() {
  shipmentForm.value.lines.push({ woIndex: 0, bundleIndex: 0, qty: "" });
}

function bundleLabelsFor(woIdx: number): string[] {
  const wo = workOrders.value[woIdx];
  return bundles.value.filter((b) => b.work_order_id === wo?.id).map((b) => `${b.bundle_no} 扎 · ${b.color} ${b.size}`);
}

function openShipmentCreate() {
  shipmentForm.value = { shipment_no: "", lines: [{ woIndex: 0, bundleIndex: 0, qty: "" }] };
  projectIndex.value = 0;
  formError.value = "";
  shipmentSheet.value = true;
}

async function saveShipment() {
  formError.value = "";
  const f = shipmentForm.value;
  const project = projects.value[projectIndex.value];
  if (!f.shipment_no) { formError.value = "请填写出货单号"; return; }
  if (!project) { formError.value = "请选择项目"; return; }
  const lines = f.lines.map((l) => {
    const wo = workOrders.value[l.woIndex];
    const bundle = bundles.value.filter((b) => b.work_order_id === wo?.id)[l.bundleIndex];
    return {
      work_order_id: wo?.id || "",
      bundle_id: bundle?.id || "",
      color: bundle?.color || "",
      size: bundle?.size || "",
      qty: Number(l.qty),
    };
  });
  for (const [i, l] of lines.entries()) {
    if (!l.work_order_id || !l.bundle_id) { formError.value = `第 ${i + 1} 行请选择工单与扎`; return; }
    if (!l.qty || l.qty <= 0) { formError.value = `第 ${i + 1} 行数量必须大于 0`; return; }
  }
  saving.value = true;
  try {
    await request("/shipments", {
      method: "POST",
      data: { shipment_no: f.shipment_no, project_id: project.id, lines },
      idempotency: true,
    });
    uni.showToast({ title: "出货单已创建", icon: "none" });
    shipmentSheet.value = false;
    load();
  } catch (e) {
    formError.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}

/* ===== 新建仓库 ===== */

async function saveWarehouse() {
  formError.value = "";
  if (!warehouseForm.value.code || !warehouseForm.value.name) {
    formError.value = "仓库编码与名称必填";
    return;
  }
  saving.value = true;
  try {
    await request("/warehouses", {
      method: "POST",
      data: { code: warehouseForm.value.code, name: warehouseForm.value.name, warehouse_type: "finished" },
      idempotency: true,
    });
    uni.showToast({ title: "仓库已创建", icon: "none" });
    warehouseSheet.value = false;
    warehouseForm.value = { code: "", name: "" };
    const res = await request<{ items: WarehouseOption[] }>("/warehouses", { silent: true });
    warehouses.value = res.items || [];
  } catch (e) {
    formError.value = (e as Error).message || "创建失败";
  } finally {
    saving.value = false;
  }
}

onShow(() => {
  /* App 端原生扫码页返回后回传扎号：仅在入库单弹层打开时消费 */
  if (!receiptSheet.value) return;
  const code = uni.getStorageSync(RECEIPT_SCAN_KEY);
  if (code) {
    uni.removeStorageSync(RECEIPT_SCAN_KEY);
    void resolveReceiptCode(String(code));
  }
});
</script>

<style scoped>
.sheet-mask { position: fixed; inset: 0; background: rgba(15,23,42,0.45); z-index: 50; display: flex; align-items: flex-end; }
.sheet { background: #fff; border-radius: 24rpx 24rpx 0 0; padding: 32rpx; width: 100%; max-height: 86vh; overflow-y: auto; box-sizing: border-box; }
.error-text { color: #d92d20; font-size: 24rpx; margin-top: 12rpx; }
.text-red { color: #b91c1c !important; }
.defect-table { max-height: 560rpx; border: 1rpx solid #e2e8f0; border-radius: 12rpx; padding: 8rpx; box-sizing: border-box; }
.piece-card { padding: 16rpx; border-bottom: 1rpx solid #eef2f7; }
.piece-card:last-child { border-bottom: none; }
.piece-no { flex: 1; min-width: 0; }
.piece-disposal { width: 150rpx; text-align: center; padding: 18rpx 12rpx; }
.piece-del { color: #b91c1c; font-size: 24rpx; padding: 12rpx 4rpx; flex-shrink: 0; }
.defect-total { font-size: 26rpx; color: #1d4ed8; margin-top: 12rpx; }
.option-row { display: flex; align-items: center; justify-content: space-between; gap: 12rpx; padding: 20rpx; border: 1rpx solid #e2e8f0; border-radius: 12rpx; margin-bottom: 12rpx; background: #fff; font-size: 26rpx; }
.option-disabled { opacity: 0.55; }
.line-card { background: #f8fafc; border-radius: 12rpx; padding: 20rpx; margin-bottom: 16rpx; }
.remove { color: #b91c1c; font-size: 24rpx; }
</style>
