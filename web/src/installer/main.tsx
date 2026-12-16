import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import '../index.css'
import { PrefsProvider } from '../lib/prefs'
import { InstallerApp } from './InstallerApp'

const root = document.getElementById('root')
if (root) {
  createRoot(root).render(
    <StrictMode>
      <PrefsProvider>
        <InstallerApp />
      </PrefsProvider>
    </StrictMode>,
  )
}
