import { defineConfig } from "vitest/config";
import solid from "@solidjs/vite-plugin";
import tailwind from "@tailwindcss/vite";

export default defineConfig({
  base: "/admin/",
  plugins: [solid(), tailwind()],
  optimizeDeps: { exclude: ["@ui-sdk/core"] },
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (
            id.includes("node_modules/solid-js") ||
            id.includes("node_modules/@solidjs/")
          ) {
            return "solid";
          }
        },
      },
    },
  },
  test: {
    css: { include: [/\.css\?raw$/] },
  },
});
