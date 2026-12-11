/* 生产管理菜单项：与网页端 src/web/src/nav.ts 中 group=生产管理 的条目保持一致
 * （已剔除 defaultHiddenPaths：唛架管理 / 菲票打印 / 扎标签）。
 * 供「生产管理待办配置」选择流程环节使用，menu_path 必须与网页端一致，
 * 否则工作台待办气泡无法按路径匹配。 */
export interface ProductionMenuItem {
  path: string;
  label: string;
  permission: string;
}

export const productionMenuItems: ProductionMenuItem[] = [
  { path: "/orders/C03", label: "产品订单管理", permission: "work_order:read" },
  { path: "/materials/receipts", label: "物料入库", permission: "inventory:read" },
  { path: "/cutting/sheets", label: "裁床", permission: "cutting:read" },
  { path: "/products/B01", label: "产品工序", permission: "product:read" },
  { path: "/tasks/D01", label: "生产工单管理", permission: "task:read" },
  { path: "/materials/outbound", label: "物料出库", permission: "inventory:issue,inventory:issue_confirm" },
  { path: "/reports/D06?tab=report", label: "报工", permission: "report:read" },
  { path: "/reports/D06?tab=review", label: "审核报工", permission: "report:read" },
  { path: "/quality/process-inspections", label: "线检", permission: "work_order:read" },
  { path: "/quality/E01", label: "总检", permission: "work_order:read" },
  { path: "/rework/E03", label: "返工复检", permission: "work_order:read" },
  { path: "/finished-receipts", label: "成品入库", permission: "work_order:read" },
  { path: "/shipments/E04", label: "发货", permission: "shipment:read" },
  { path: "/outsource/orders", label: "外协管理", permission: "outsource:read" },
  { path: "/live", label: "生产直播", permission: "video:view" },
];
