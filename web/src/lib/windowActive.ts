import { uploadChannel } from './activity'
import { createContext } from 'react'

// WindowActive sagt einer Seite, ob ihr Fenster gerade zu sehen ist (Shell).
// Ein Dialog darf nur dann offen sein: showModal() sperrt sonst aus einem
// verborgenen Fenster heraus die ganze Oberfläche.
export const WindowActive = createContext(true)

// Wenn die Warteschlange noch Dateien enthält, soll Schließen das Dateifenster
// nur minimieren. Der Fortschritt und die Warnung beim Verlassen bleiben erhalten.
export const UploadActivity = createContext<((busy: boolean) => void) | null>(null)

export const Transfers = createContext(uploadChannel())
