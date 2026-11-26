# 项目约定

## 部署

- 网页端（`src/web`）或后端（`src`）代码修改后，**无需用户提醒，主动部署到云服务器**。
- 部署命令（在 `src` 目录下执行）：
  - 前后端全量：`powershell.exe -NoProfile -ExecutionPolicy Bypass -File deploy/deploy_v2.ps1`
  - 仅前端：加 `-WebOnly`
  - 仅后端：加 `-BackendOnly`
- 部署成功的标志：日志末行有 `==> 完成`，且输出包含 `{"mode":"center","status":"ok"}` 与新的 `index-XXXX.js` hash。

## 验证

- 后端改动：`cd src && go build ./...`（必要时 `go vet`）
- 网页端改动：`cd src/web && npx vue-tsc --noEmit`
- 移动端改动（`src/mobile`，uni-app）：`cd src/mobile && npm run type-check`；移动端由 HBuilderX 打包，无部署脚本
