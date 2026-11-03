import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  build: { outDir: "../internal/hub/server/dist/app", emptyOutDir: true },
  test: { include: ["src/**/*.test.{ts,tsx}"] },
});
