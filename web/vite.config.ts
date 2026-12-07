import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwind from "@tailwindcss/vite";

export default defineConfig({
  base: "/admin/",
  plugins: [react(), tailwind()],
  build: { sourcemap: false },
  test: { css: { include: [/\.css\?raw$/] } },
});
