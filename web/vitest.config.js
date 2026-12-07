import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config.js";

// Reuse the Vite config (plugins, "@" alias, version defines) and add the test block.
export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      include: ["src/**/*.test.js"],
      // Auto-imported Element Plus components pull in their CSS; let Vite
      // process the package instead of Node, which cannot load .css files.
      server: { deps: { inline: ["element-plus"] } },
    },
  }),
);
