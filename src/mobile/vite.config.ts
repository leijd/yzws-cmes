import { defineConfig } from "vite";
import uni from "@dcloudio/vite-plugin-uni";

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [uni()],
  server: {
    // H5 开发调试时，/api 请求代理到云服务器后端，避免跨域
    proxy: {
      "/api": {
        // H5 开发默认直连云服务器后端；本地调试可用 VITE_PROXY_TARGET 覆盖。
        target: process.env.VITE_PROXY_TARGET || "http://106.52.168.135:18390",
        changeOrigin: true,
      },
    },
  },
});
