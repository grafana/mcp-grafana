import { defineConfig } from "vite";
import { viteSingleFile } from "vite-plugin-singlefile";
// @ts-expect-error shared plain-ESM build helper outside package root
import { bundleLicenseNotices } from "../licenseNotices.mjs";

export default defineConfig({
  plugins: [bundleLicenseNotices(), viteSingleFile()],
  build: {
    outDir: "dist",
    rolldownOptions: {
      input: process.env.INPUT,
    },
  },
});
