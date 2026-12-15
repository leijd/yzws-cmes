import { API_BASE_URL } from "../config";

export interface ApiErrorBody {
  code: string;
  message: string;
  request_id?: string;
  details?: Record<string, unknown>;
}

export interface ApiError extends Error {
  code?: string;
  status?: number;
}

const TOKEN_KEY = "clothp_access_token";
const REFRESH_KEY = "clothp_refresh_token";

export function getToken(): string {
  return (uni.getStorageSync(TOKEN_KEY) as string) || "";
}

export function setToken(token: string, refreshToken?: string): void {
  uni.setStorageSync(TOKEN_KEY, token);
  if (refreshToken) uni.setStorageSync(REFRESH_KEY, refreshToken);
  else uni.removeStorageSync(REFRESH_KEY);
}

export function clearToken(): void {
  uni.removeStorageSync(TOKEN_KEY);
  uni.removeStorageSync(REFRESH_KEY);
}

/* 从访问令牌（可为已过期令牌）载荷读取原会话终端类型：刷新必须沿用原终端，
 * 否则服务端按 client_scope 校验会返回 403（设计 5.6.1）。 */
function clientTypeOf(jwt: string | null): string {
  if (jwt) {
    try {
      const part = jwt.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
      const padded = part + "=".repeat((4 - (part.length % 4)) % 4);
      const payload = JSON.parse(decodeURIComponent(escape(atob(padded))));
      if (payload?.client_type === "mobile" || payload?.client_type === "pc") {
        return payload.client_type;
      }
    } catch {
      /* 非法令牌按默认终端处理 */
    }
  }
  return "mobile";
}

interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "DELETE" | "PATCH";
  data?: unknown;
  /** 出错时不弹 toast */
  silent?: boolean;
  /** 401 时不自动跳登录页（登录接口本身用） */
  skipAuthRedirect?: boolean;
  /** 携带 Idempotency-Key 头（后端写接口要求） */
  idempotency?: boolean;
  /** 指定幂等键：同一次提交的重试要复用同一个键才能真正去重（不传则每次新生成） */
  idempotencyKey?: string;
}

export function uuid(): string {
  return "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    return (c === "x" ? r : (r & 0x3) | 0x8).toString(16);
  });
}

/* ===== 用户操作上报：点击菜单/按钮、键盘操作、打开页面等均算操作；
 * 服务端按最近操作时间判断会话是否失效（检测窗口默认 30 分钟，窗口内有过操作不注销）。 ===== */
const ACTIVITY_INTERVAL_MS = 10_000;
let lastActivitySentAt = 0;
let activityTimer: ReturnType<typeof setTimeout> | null = null;

function sendActivity(): void {
  const sentToken = getToken();
  if (!sentToken) return;
  lastActivitySentAt = Date.now();
  rawRequest(
    API_BASE_URL + "/api/v1/auth/activity",
    "POST",
    {},
    {
      "Content-Type": "application/json",
      Authorization: `Bearer ${sentToken}`,
      "X-Request-Id": `mobile-${Date.now()}-${Math.random().toString(16).slice(2)}`,
    }
  ).catch(() => {
    /* 网络异常静默，不影响正常请求与登录态 */
  });
}

export function reportActivity(): void {
  if (!getToken()) return;
  const wait = ACTIVITY_INTERVAL_MS - (Date.now() - lastActivitySentAt);
  if (wait <= 0) {
    sendActivity();
    return;
  }
  /* 节流窗口内的最后一次操作也必须落库（尾沿上报），避免长时间静默后误判无操作 */
  if (activityTimer) return;
  activityTimer = setTimeout(() => {
    activityTimer = null;
    sendActivity();
  }, wait);
}

type RefreshResult = { ok: true; token: string } | { ok: false; expired: boolean };;
let refreshPromise: Promise<RefreshResult> | null = null;

interface RawResponse {
  statusCode: number;
  data: unknown;
  header: Record<string, string>;
}

function rawRequest(url: string, method: string, data: unknown, header: Record<string, string>): Promise<RawResponse> {
  return new Promise((resolve, reject) => {
    uni.request({
      url,
      method: method as "GET",
      data: data as never,
      header,
      success: (res) => resolve({
        statusCode: res.statusCode,
        data: res.data,
        header: (res.header || {}) as Record<string, string>,
      }),
      fail: (err) => reject(new Error(err.errMsg || "网络异常")),
    });
  });
}

function renewedTokenOf(header: Record<string, string>): string {
  for (const key of Object.keys(header || {})) {
    if (key.toLowerCase() === "x-access-token") return header[key] || "";
  }
  return "";
}

/** 用刷新令牌换新会话（服务端会轮换刷新令牌并吊销旧会话）；并发 401 共享同一次刷新。
 *  expired=true 表示刷新令牌已失效需重新登录；false 表示网络/服务暂时异常，保留登录态。 */
function refreshAccessToken(failedToken: string | null): Promise<RefreshResult> {
  const current = getToken();
  if (current && current !== failedToken) return Promise.resolve({ ok: true, token: current });
  if (!refreshPromise) {
    refreshPromise = (async (): Promise<RefreshResult> => {
      const refreshToken = (uni.getStorageSync(REFRESH_KEY) as string) || "";
      if (!refreshToken) return { ok: false, expired: true };
      try {
        const res = await rawRequest(
          API_BASE_URL + "/api/v1/auth/refresh",
          "POST",
          { refresh_token: refreshToken, node_id: "mobile-app", client_type: clientTypeOf(failedToken) },
          { "Content-Type": "application/json", "X-Request-Id": `mobile-${Date.now()}-${Math.random().toString(16).slice(2)}` }
        );
        const body = (res.data ?? {}) as { access_token?: string; refresh_token?: string };
        if (res.statusCode === 401 || res.statusCode === 403 || res.statusCode === 400) return { ok: false, expired: true };
        if (res.statusCode < 200 || res.statusCode >= 300) return { ok: false, expired: false };
        if (!body.access_token) return { ok: false, expired: true };
        setToken(body.access_token, body.refresh_token);
        return { ok: true, token: body.access_token };
      } catch {
        return { ok: false, expired: false };
      }
    })().finally(() => { refreshPromise = null; });
  }
  return refreshPromise.then((result) => {
    if (result.ok) return result;
    /* 刷新期间其他页面/请求可能已写入新令牌：直接复用，避免误判失效 */
    const latest = getToken();
    if (result.expired && latest && latest !== failedToken) return { ok: true, token: latest };
    return result;
  });
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const idempotencyKey = options.idempotencyKey || (options.idempotency ? uuid() : "");
  const baseHeader: Record<string, string> = {
    "X-Request-Id": `mobile-${Date.now()}-${Math.random().toString(16).slice(2)}`,
  };
  if (options.data !== undefined) baseHeader["Content-Type"] = "application/json";
  if (idempotencyKey) baseHeader["Idempotency-Key"] = idempotencyKey;

  let requestToken = getToken();
  for (let attempt = 0; ; attempt++) {
    const header = { ...baseHeader };
    if (requestToken) header.Authorization = `Bearer ${requestToken}`;
    let res: RawResponse;
    try {
      res = await rawRequest(API_BASE_URL + "/api/v1" + path, options.method || "GET", options.data, header);
    } catch (err) {
      const message = (err as Error).message || "网络异常";
      if (!options.silent) {
        uni.showToast({ title: "网络异常，请检查网络连接", icon: "none" });
      }
      throw new Error(message);
    }
    /* 令牌过期但 3 分钟内有操作：服务端换发新访问令牌，前端静默替换（保留刷新令牌） */
    const renewed = renewedTokenOf(res.header);
    if (renewed) uni.setStorageSync(TOKEN_KEY, renewed);
    const body = (res.data ?? {}) as T & ApiErrorBody;
    if (res.statusCode >= 200 && res.statusCode < 300) {
      return body as T;
    }
    /* 仅登录态失效才刷新令牌/跳登录；业务 401（验证码失效、观看票据无效等）按普通错误提示 */
    if (res.statusCode === 401 && body.code === "UNAUTHENTICATED" && !options.skipAuthRedirect && requestToken) {
      if (attempt === 0) {
        const refreshed = await refreshAccessToken(requestToken);
        if (refreshed.ok) { requestToken = refreshed.token; continue; }
        if (!refreshed.expired) {
          const error = new Error("登录状态刷新失败，请稍后重试") as ApiError;
          error.code = "UNAUTHENTICATED";
          error.status = res.statusCode;
          if (!options.silent) uni.showToast({ title: error.message, icon: "none" });
          throw error;
        }
      }
      clearToken();
      uni.reLaunch({ url: "/pages/portal/platform?tab=login&method=sms" });
    }
    const error = new Error(
      body.message || `请求失败 (${res.statusCode})`
    ) as ApiError;
    error.code = body.code;
    error.status = res.statusCode;
    if (!options.silent) {
      uni.showToast({ title: error.message, icon: "none" });
    }
    throw error;
  }
}
