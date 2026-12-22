import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import { App } from './App'
import { PrefsProvider } from './lib/prefs'
import { initWebApp } from './lib/webApp'

initWebApp()

// Fehlt nach einem Update ein Code-Teil der alten Version (andere Hashes),
// die Seite einmal neu laden – höchstens einmal pro Minute, damit keine Schleife entsteht.
window.addEventListener('vite:preloadError', (e) => {
  try {
    const key = 'oraos.preloadReload'
    if (Date.now() - (Number(sessionStorage.getItem(key)) || 0) < 60_000) return
    sessionStorage.setItem(key, String(Date.now()))
  } catch {
    return
  }
  e.preventDefault()
  location.reload()
})

const root = document.getElementById('root')
if (root) {
  createRoot(root).render(
    <StrictMode>
      <PrefsProvider>
        <App />
      </PrefsProvider>
    </StrictMode>,
  )
}
