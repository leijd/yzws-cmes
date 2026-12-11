/// <reference types="vite/client" />

declare module '*.vue' {
  import { DefineComponent } from 'vue'
  // eslint-disable-next-line @typescript-eslint/no-explicit-any, @typescript-eslint/ban-types
  const component: DefineComponent<{}, {}, any>
  export default component
}

declare module 'vue' {
  interface ComponentCustomProperties {
    // RenderJS 模块名占位（仅供模板 :change:prop="liveCapture.onCmd" 类型检查，运行时由 uni 编译器解析）
    liveCapture: any
  }
}

export {}
