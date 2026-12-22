import { fileURLToPath } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// Entwicklung: "make run" startet orad auf :8080, "npm run dev" die Oberfläche
// auf :5173. Der Proxy setzt Origin und Host auf orad, damit dessen
// CSRF-Prüfung (gleicher Ursprung) greift.
const target = process.env.ORAOS_API ?? 'http://127.0.0.1:8080'

// xterm setzt Farben einzelner Zeichen über das style-Attribut; das sperrt die
// CSP (style-src 'self'). Dieselbe Angabe über element.style ist erlaubt. Passt
// die Stelle nach einem Update nicht mehr, bricht der Build ab.
function xtermCsp(): Plugin {
  const attr = /(\w+)\.setAttribute\("style",`\$\{\1\.getAttribute\("style"\)\|\|""\}\$\{(\w+)\};`\)/g
  let done = false
  return {
    name: 'xterm-csp',
    apply: 'build',
    transform(code, id) {
      if (!id.includes('/@xterm/xterm/lib/')) return
      if (code.match(attr)?.length !== 1) this.error('xterm-csp: Stelle mit setAttribute("style") nicht gefunden')
      done = true
      return { code: code.replace(attr, '$1.style.cssText+=`${$2};`'), map: null }
    },
    buildEnd(error) {
      if (!error && !done) this.error('xterm-csp: xterm wurde nicht angepasst')
    },
  }
}

export default defineConfig({
  plugins: [react(), tailwindcss(), xtermCsp()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0, // keine data:-Skripte – passt zur strengen CSP
    chunkSizeWarningLimit: 800,
    // Zwei Einstiege: die Weboberfläche und der Installer der Live-ISO.
    rollupOptions: {
      input: {
        main: fileURLToPath(new URL('./index.html', import.meta.url)),
        installer: fileURLToPath(new URL('./installer.html', import.meta.url)),
      },
    },
  },
  server: {
    proxy: {
      '/api': {
        target,
        changeOrigin: true,
        ws: true,
        configure: (proxy) => {
          proxy.on('proxyReq', (req) => req.setHeader('origin', target))
          proxy.on('proxyReqWs', (req) => req.setHeader('origin', target))
        },
      },
    },
  },
})
