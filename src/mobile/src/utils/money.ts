import { ref } from "vue";

/**
 * 统一金额展示：所有单价、金额固定两位小数，并按本厂所在地区添加货币符号。
 * 地区来自 /me 的 tenant.region，登录时写入本地缓存；未识别的国内地区默认 ¥，
 * 未识别的境外地区默认 $。
 */
const REGION_KEY = 'clothp_money_region'

/* 先匹配特别行政区 / 境外地区，再匹配“中国”，避免“中国香港”被当成人民币 */
const CURRENCY_RULES: Array<[RegExp, string]> = [
  [/中国香港|hong\s?kong|\bHK\b|\bHKD\b|港币/i, "HK$"],
  [/中国澳门|macao|macau|\bMO\b|\bMOP\b|澳门币/i, "MOP$"],
  [/中国台湾|taiwan|\bTW\b|\bTWD\b|台币|新台币/i, "NT$"],
  [/日本|japan|\bJP\b|\bJPY\b|日元|日圆/i, "JP¥"],
  [/韩国|korea|\bKR\b|\bKRW\b|韩元/i, "₩"],
  [/越南|vietnam|\bVN\b|\bVND\b|越南盾/i, "₫"],
  [/泰国|thailand|\bTH\b|\bTHB\b|泰铢/i, "฿"],
  [/新加坡|singapore|\bSG\b|\bSGD\b|新币/i, "S$"],
  [/英国|\bUK\b|\bGB\b|\bGBP\b|英镑/i, "£"],
  [/欧元|eur|euro|欧洲/i, "€"],
  [/美国|\bUSA\b|\bUS\b|\bUSD\b|美元/i, "$"],
  [/中国|china|\bCN\b|\bCNY\b|人民币|\bRMB\b|大陆|内地/i, "¥"],
];

/* 响应式：登录态异步返回地区后，已渲染的金额会随货币符号一起刷新 */
const currentRegion = ref("");
try {
  currentRegion.value = typeof uni === "undefined" ? "" : String(uni.getStorageSync(REGION_KEY) || "");
} catch {
  /* 存储不可读时保持默认货币 */
}

export function getMoneyRegion(): string {
  return currentRegion.value;
}

export function setMoneyRegion(region?: string | null): void {
  currentRegion.value = String(region ?? "").trim();
  try {
    if (typeof uni !== "undefined") uni.setStorageSync(REGION_KEY, currentRegion.value);
  } catch {
    /* 存储不可用时仍保留本次会话内的值 */
  }
}

export function currencySymbol(region?: string | null): string {
  const value = String(region ?? getMoneyRegion()).trim();
  if (!value) return "¥";
  /* 取字符串中先出现的地区（如“中国广东 / 越南”按中国处理）；同位置时特殊地区优先 */
  let firstIndex = Infinity;
  let matched = "";
  for (const [pattern, symbol] of CURRENCY_RULES) {
    const hit = pattern.exec(value);
    if (hit && hit.index < firstIndex) {
      firstIndex = hit.index;
      matched = symbol;
    }
  }
  if (matched) return matched;
  return /[\u4e00-\u9fa5]/.test(value) ? "¥" : "$";
}

/** 金额展示文本，如 ¥12.00 / $8.50；负数写作 -¥12.00 */
export function money(value: unknown): string {
  const n = Number(value);
  const safe = Number.isFinite(n) ? n : 0;
  const sign = safe < 0 ? "-" : "";
  return `${sign}${currencySymbol()}${Math.abs(safe).toFixed(2)}`;
}

/** 金额输入框回填文本（保留两位小数，空值仍为空，便于继续编辑） */
export function moneyInput(value: unknown): string {
  if (value === null || value === undefined || value === "") return "";
  const n = Number(value);
  return Number.isFinite(n) ? n.toFixed(2) : "";
}

declare module "vue" {
  interface ComponentCustomProperties {
    $money: typeof money;
  }
}
