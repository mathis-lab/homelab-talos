import { defineConfig } from "vite";
import preact from "@preact/preset-vite";

// En dev (`npm run dev`), l'API est servie par le binaire Go lancé à côté :
//   go run . -kubeconfig ../../../../talos/kubeconfig -prometheus http://localhost:9090
export default defineConfig({
  plugins: [preact()],
  server: { proxy: { "/api": "http://localhost:8080" } },
  build: { outDir: "dist", emptyOutDir: true },
});
