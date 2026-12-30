// Eine misslungene Suche, ein misslungener Download und eine abgebrochene
// Installation sind drei verschiedene Fälle. Nur der letzte kann eine Reparatur brauchen.
import type { S } from '../api/client'
import { dateTime } from './format'
import type { Lang } from './prefs'

type Update = S['UpdateStatus']
type T = (de: string, en: string) => string

export const updateBusy = (u: Update) => u.state === 'checking' || u.state === 'downloading' || u.state === 'installing'

// Ältere Dienste melden jeden Fehler nur als Text.
const oldCheck = (u: Update) => !u.failurePhase && !!u.message?.startsWith('Die Suche nach Updates hat nicht geklappt')

/** Die letzte Suche ist misslungen: Neueste Version und Hinweis auf ein Update sind nur zuletzt bekannt. */
export function checkFailed(u: Update) {
  if (updateBusy(u) || u.checkError === 'unavailable') return false
  return !!u.checkError || (u.state === 'failed' && (u.failurePhase === 'check' || oldCheck(u)))
}

/** Woran das Update selbst gescheitert ist. Eine misslungene Suche zählt nicht dazu. */
export function updateFailure(u: Update): 'download' | 'install' | 'unknown' | undefined {
  if (u.state !== 'failed') return undefined
  if (u.failurePhase === 'download' || u.failurePhase === 'install') return u.failurePhase
  return u.failurePhase === 'check' || checkFailed(u) ? undefined : 'unknown'
}

/** Es gibt eine neue Version, aber noch kein passendes Paket. */
export const missingPackage = (u: Update) => !updateBusy(u) && u.checkError === 'unavailable' && !u.available

/** Die Reparatur stoppt oraOS. Nur anbieten, wenn der Dienst sie ausdrücklich für möglich hält. */
export const canRepair = (u: Update) => updateFailure(u) === 'install' && u.repairAvailable === true

export function checkReason(u: Update, t: T) {
  switch (u.checkError) {
    case 'rate_limit':
      return t('GitHub begrenzt vorübergehend die Anzahl der Anfragen.', 'GitHub is temporarily limiting requests.')
    case 'timeout':
      return t('Der Update-Server hat nicht rechtzeitig geantwortet.', 'The update server did not respond in time.')
    case 'dns':
      return t('Die Adresse des Update-Servers wurde nicht gefunden. Prüfe unter „Netzwerk“ den DNS-Server.', 'The address of the update server was not found. Check the DNS server under Network.')
    case 'tls':
      return t('Die sichere Verbindung zum Update-Server ließ sich nicht prüfen. Prüfe Datum und Uhrzeit deines Geräts.', 'The secure connection to the update server could not be verified. Check the date and time on your device.')
    case 'network':
      return t('Der Update-Server ist nicht erreichbar. Prüfe die Internetverbindung des Geräts.', 'The update server cannot be reached. Check the internet connection of the device.')
    case 'server':
      return t('Der Update-Server hat die Anfrage abgewiesen oder ist vorübergehend nicht verfügbar.', 'The update server rejected the request or is temporarily unavailable.')
    case 'invalid':
      return t('Die Antwort des Update-Servers war nicht verwertbar.', 'The response from the update server could not be used.')
    default:
      return t('Der Update-Server war nicht erreichbar oder hat nicht wie erwartet geantwortet.', 'The update server could not be reached or did not respond as expected.')
  }
}

/** Wartefrist auf volle Minuten aufgerundet, damit die Suche zur genannten Zeit wirklich geht. */
export function retryText(u: Update, t: T, lang: Lang) {
  const at = Date.parse(u.retryAt ?? '')
  if (!(at > 0)) return t('Versuche es später noch einmal.', 'Try again later.')
  const time = dateTime(new Date(Math.ceil(at / 60_000) * 60_000).toISOString(), lang)
  return t(`Erneute Suche ab ${time} möglich.`, `You can check again from ${time}.`)
}
