import uQRCode from "uqrcodejs";

/**
 * 生成二维码 SVG data URI（不依赖 canvas）。
 *
 * 背景：App 端用「离屏 canvas + canvasToTempFilePath/toDataURL」生成二维码，
 * 在部分 Android webview 上离屏画布（left:-9999px）渲染不完整或截获时序不稳定，
 * 导致二维码缺行缺列。SVG 方案纯数据计算，输出完整且自带空白静区，任意缩放不失真。
 */

export interface QrSvgOptions {
  /** 每个模块（小方格）的像素尺寸，决定 viewBox 精度，默认 8 */
  moduleSize?: number;
  /** 静区宽度（模块数），QR 规范要求 ≥4，默认 4 */
  quietZone?: number;
  /** 前景色（深色模块），默认纯黑 */
  foreground?: string;
  /** 背景色，默认纯白 */
  background?: string;
}

export function qrSvgDataUri(text: string, opts: QrSvgOptions = {}): string {
  if (!text) return "";
  const moduleSize = opts.moduleSize ?? 8;
  const quietZone = opts.quietZone ?? 4;
  const foreground = opts.foreground ?? "#000000";
  const background = opts.background ?? "#ffffff";

  const qr = new uQRCode({
    data: text,
    /* M 级纠错足够屏幕扫码，且模块更少、更易识别 */
    errorCorrectLevel: (uQRCode as any).errorCorrectLevel.M,
  });
  qr.make();

  const count = qr.getModuleCount ? qr.getModuleCount() : (qr as any).moduleCount;
  const total = count + quietZone * 2;
  const parts: string[] = [];
  /* 合并同一行的连续深色模块为一条 rect，减小 SVG 体积 */
  for (let row = 0; row < count; row++) {
    let col = 0;
    while (col < count) {
      if (!qr.isBlack(row, col)) {
        col++;
        continue;
      }
      let end = col + 1;
      while (end < count && qr.isBlack(row, end)) end++;
      parts.push(
        `<rect x="${col + quietZone}" y="${row + quietZone}" width="${end - col}" height="1"/>`
      );
      col = end;
    }
  }
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${total} ${total}" width="${total * moduleSize}" height="${total * moduleSize}" shape-rendering="crispEdges">` +
    `<rect width="${total}" height="${total}" fill="${background}"/>` +
    `<g fill="${foreground}">${parts.join("")}</g>` +
    `</svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}
