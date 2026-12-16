import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// Entwicklung: "make run" startet orad auf :8080, "npm run dev" die Oberfläche
// auf :5173. Der Proxy setzt den Origin-Header auf orad, damit dessen
// CSRF-Prüfung (gleicher Ursprung) greift.
const target = process.env.ORAOS_API ?? 'http://127.0.0.1:8080'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0, // keine data:-Skripte – passt zur strengen CSP
    chunkSizeWarningLimit: 800,
  },
  server: {
    proxy: {
      '/api': {
        target,
        ws: true,
        configure: (proxy) => {
          proxy.on('proxyReq', (req) => req.setHeader('origin', target))
          proxy.on('proxyReqWs', (req) => req.setHeader('origin', target))
        },
      },
    },
  },
})
