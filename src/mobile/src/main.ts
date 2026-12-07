import { createSSRApp } from "vue";
import App from "./App.vue";
import { money } from "./utils/money";
export function createApp() {
  const app = createSSRApp(App);
  /* 模板统一用 $money 展示金额：两位小数 + 地区货币符号 */
  app.config.globalProperties.$money = money;
  return {
    app,
  };
}
