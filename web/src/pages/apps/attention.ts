// Welche Apps zuerst Aufmerksamkeit brauchen und warum – gemeinsam für Startseite und „Installiert“.
import { enc, type S } from '../../api/client'
import type { T } from './form'

type Issue = S['AppIssue']
type State = { state: string; issue?: Issue }

/** „ok“ ist eine Entwarnung, kein Fehler. */
export const isProblem = (i?: Issue): i is Issue => !!i && i.code !== 'ok'

// Auch eine laufende oder gestoppte App kann einen Fehler haben.
const urgency = (a: State) => (a.state === 'error' ? 2 : a.state === 'partial' || isProblem(a.issue) ? 1 : 0)
export const needsAttention = (a: State) => urgency(a) > 0
/** Gestörte Apps nach vorn, sonst bleibt die Reihenfolge unverändert. */
export const byUrgency = <A extends State>(apps: A[]): A[] => [...apps].sort((a, b) => urgency(b) - urgency(a))

// Ältere Meldungen schicken ins Protokoll statt etwas zu erklären. Solche Sätze fallen weg.
const LOG_HINT = /steh(t|en) im (System)?protokoll|Protokolle der App zeigen/i
export const withoutLogHint = (text = '') =>
  text
    .split(/(?<=[.!?])\s+/)
    .filter((sentence) => !LOG_HINT.test(sentence))
    .join(' ')
    .trim()

/** Die Ursache in einem Satz; leer, wenn es nichts zu sagen gibt. */
export function appCause(a: State & { message?: string }, t: T): string {
  if (isProblem(a.issue)) return t(a.issue.title, a.issue.titleEn)
  const message = withoutLogHint(a.message)
  if (a.state === 'error') return t(message || 'Die App läuft nicht richtig.', 'The app is not running properly.')
  if (a.state === 'partial') return t(message || 'Nicht alle Teile der App laufen.', 'Some parts of the app are not running.')
  return message
}

/** Öffnet „Installiert“ (oder „Updates“) samt Fehlerdialog dieser App. */
export const issueHref = (id: string, view: 'installed' | 'updates' = 'installed') => `/apps?view=${view}&issue=${enc(id)}`
