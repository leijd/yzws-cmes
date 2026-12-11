// RenderJS 网页摄像头截帧模块（运行在 App 渲染层 WebView）：
// getUserMedia 打开摄像头 → 每秒截一帧 JPEG dataURL → callMethod 回传服务层走帧上行通道。
let stream = null;
let timer = null;
let videoEl = null;
let running = false;

function rlog(ownerInstance, msg) {
  try { ownerInstance.callMethod("onCaptureLog", { msg: msg }); } catch (e) { /* 服务层未就绪时忽略 */ }
}

function startCapture(ownerInstance) {
  if (running) return;
  running = true;
  rlog(ownerInstance, "renderjs start");
  const nav = navigator;
  if (!nav.mediaDevices || !nav.mediaDevices.getUserMedia) {
    rlog(ownerInstance, "无 getUserMedia mediaDevices=" + !!nav.mediaDevices);
    running = false;
    return;
  }
  nav.mediaDevices.getUserMedia({ video: { facingMode: "environment" }, audio: false }).then(function (s) {
    stream = s;
    const root = ownerInstance.$el;
    videoEl = document.createElement("video");
    videoEl.setAttribute("playsinline", "true");
    videoEl.setAttribute("muted", "true");
    videoEl.autoplay = true;
    videoEl.srcObject = s;
    videoEl.style.cssText = "width:100%;height:100%;object-fit:cover;background:#000";
    if (root) { root.innerHTML = ""; root.appendChild(videoEl); }
    const p = videoEl.play();
    if (p && p.catch) p.catch(function (e) { rlog(ownerInstance, "renderjs play失败:" + e); });
    let seq = 0;
    timer = setInterval(function () {
      if (!videoEl || videoEl.readyState < 2) return;
      const c = document.createElement("canvas");
      const w = videoEl.videoWidth || 854;
      const scale = Math.min(1, 854 / w);
      c.width = Math.max(2, Math.round(w * scale));
      c.height = Math.max(2, Math.round((videoEl.videoHeight || 480) * scale));
      const ctx = c.getContext("2d");
      if (!ctx) return;
      ctx.drawImage(videoEl, 0, 0, c.width, c.height);
      const data = c.toDataURL("image/jpeg", 0.65);
      seq++;
      try { ownerInstance.callMethod("onCaptureFrame", { seq: seq, data: data }); } catch (e) { /* 上行由服务层处理 */ }
    }, 1000);
    rlog(ownerInstance, "renderjs getUserMedia 成功，开始截帧");
  }).catch(function (e) {
    running = false;
    rlog(ownerInstance, "renderjs getUserMedia 失败:" + (e && e.name) + " " + (e && e.message));
  });
}

function stopCapture(ownerInstance) {
  if (timer) { clearInterval(timer); timer = null; }
  if (stream) {
    stream.getTracks().forEach(function (t) { t.stop(); });
    stream = null;
  }
  running = false;
  rlog(ownerInstance, "renderjs stopped");
}

export default {
  methods: {
    onCmd(ownerInstance, binding, args) {
      const v = (binding && binding.newValue) || {};
      if (v.action === "start") startCapture(ownerInstance);
      else if (v.action === "stop") stopCapture(ownerInstance);
    }
  }
};
