import { createApp } from 'vue'
import App from './App.vue'
import { router } from './router'
import { money } from './money'
import { dragWindow } from './dragWindow'
import './styles.css'

const app = createApp(App).use(router)
/* 模板统一用 $money 展示金额：两位小数 + 地区货币符号 */
app.config.globalProperties.$money = money
/* 所有弹出窗口鼠标可拖拽：弹窗根元素加 v-drag-window 即可（ModalDialog 已内置标题栏拖拽） */
app.directive('drag-window', dragWindow)

/* 等首次路由解析完成再挂载：否则 App 初始化时 route.meta 为空，
   会把 /portal、/login 等独立页误判为业务页去请求 /me 等接口 */
router.isReady().then(() => app.mount('#app'))
