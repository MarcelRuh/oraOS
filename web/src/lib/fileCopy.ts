// Kopieraufträge von „Dateien“: Der Server kopiert die ganze Auswahl im Hintergrund, auch
// ohne Browser. Pfade, Fragen und Ergebnis liefert er nur dem Auftraggeber (result.copy).
import { enc, errorText, type api, type S } from '../api/client'
import { baseName, inside } from './fileRoots'

type Job = S['Job']
type T = (de: string, en: string) => string
export type CopyStatus = S['FileCopyStatus']
export type PasteQuestion = NonNullable<CopyStatus['question']>
export type PasteResult = NonNullable<CopyStatus['outcome']>
// all: gilt auch für weitere Konflikte mit derselben Art von Eintrag
export type PasteAnswer = { choice: 'keep' | 'replace' | 'skip' | 'stop'; all?: boolean }

const COPY_JOB = 'files.copy'
const isLive = (job: Pick<Job, 'state'>) => job.state === 'queued' || job.state === 'running'

/** Den Stand gibt es nur beim eigenen Auftrag. */
export const copyStatus = (job: Pick<Job, 'kind' | 'result'>) => (job.kind === COPY_JOB ? job.result?.copy : undefined)

/** Wird schon abgebrochen, räumt der Server nur noch auf. */
export const canCancelCopy = (copy: CopyStatus) => copy.phase !== 'stopping' && copy.phase !== 'finished'

/** Der Abbruch ist angenommen: Bis der Server das selbst meldet, gilt sein älterer Stand nicht mehr. */
export function stoppingJob(job: Job): Job {
  const copy = copyStatus(job)
  if (!copy || !isLive(job)) return job
  return { ...job, result: { ...job.result, copy: { ...copy, phase: 'stopping', question: undefined } } }
}

/** true: Der Abbruch ist angefordert. false: Der Auftrag ist nicht mehr aktiv, es gilt sein neuer Stand. */
export async function requestCopyCancel(net: Pick<typeof api, 'post'>, id: string): Promise<boolean> {
  try {
    await net.post(`/files/copy-jobs/${enc(id)}/cancel`)
    return true
  } catch (e) {
    if (httpStatus(e) === 409) return false
    throw e
  }
}

/** Solange der Umfang nicht feststeht, wären 0 % geraten. Beim Abbrechen geht es nicht mehr voran. */
export function copyPercent(job: Job): number | undefined {
  const copy = copyStatus(job)
  if (job.state !== 'running' || (copy ? copy.phase === 'scanning' || copy.phase === 'stopping' : !job.progress)) return undefined
  return Math.floor(job.progress * 100)
}

/** Anzahl und Fehler des laufenden Auftrags. */
export const copyCounts = (copy: CopyStatus, t: T) => [
  copy.phase !== 'scanning' && copy.total > 1 && t(`${copy.done.toLocaleString('de-DE')} von ${copy.total.toLocaleString('de-DE')} Elementen`, `${copy.done.toLocaleString('en-US')} of ${copy.total.toLocaleString('en-US')} items`),
  copy.failedCount > 0 && t(`${copy.failedCount} fehlgeschlagen`, `${copy.failedCount} failed`),
]

/** Kopierauftrag für Aktivitätszentrum und Startseite; pace kommt aus jobPace(). */
export function copyText(job: Job, pace: string, t: T): { label: string; detail: string; waiting: boolean } | undefined {
  if (job.kind !== COPY_JOB) return
  const copy = copyStatus(job)
  const waiting = isLive(job) && copy?.phase === 'waiting'
  const name = copy?.path ? baseName(copy.path) : ''
  const failed = copy?.failedCount ?? 0
  const parts = waiting
    ? [name ? t(`Entscheidung nötig: „${name}“ gibt es schon`, `Decision needed: “${name}” already exists`) : t('Entscheidung nötig', 'Decision needed'), ...copyCounts(copy, t)]
    : isLive(job)
      ? [
          copy?.phase === 'stopping' ? t('Wird abgebrochen', 'Cancelling') : job.state === 'queued' || copy?.phase === 'scanning' ? t('Wird vorbereitet', 'Preparing') : name ? t(`„${name}“`, `“${name}”`) : t('Wird kopiert', 'Copying'),
          ...(copy ? copyCounts(copy, t) : []),
          pace,
          copy && t('Browser kann geschlossen werden', 'You can close the browser'),
        ]
      : job.state === 'failed'
        ? [failed > 0 && t(`${failed} fehlgeschlagen`, `${failed} failed`), t('Unvollständig, bitte Ziel prüfen', 'Incomplete, please check the destination')]
        : []
  return { label: t('Dateien kopieren', 'Copy files'), detail: parts.filter(Boolean).join(' · '), waiting }
}

/* ---------------------------------------------------------------- Verfolgen */

export type CopyEnd = {
  // Ohne id begann der Auftrag gar nicht.
  id?: string
  dest: string
  // Der Start blieb ohne Antwort, der Auftrag kann also trotzdem laufen.
  unsure?: boolean
  // Fehlt nach einem Abbruch des Dienstes: Dann ist nicht bekannt, was schon kopiert wurde.
  result?: PasteResult
  retry: string[]
  error: string
  // Gerade eben beendet, die Ordneransichten sind also veraltet.
  fresh: boolean
}
export type CopyState = {
  // Ohne job läuft die Anfrage zum Start noch.
  live?: { job?: Job; status: CopyStatus }
  end?: CopyEnd
  // Der letzte Stand ließ sich nicht abrufen.
  stale: boolean
  // Unterwegs oder gescheitert: die Antwort auf die Frage id
  sent?: { id: string; busy: boolean; error: string }
}
export type CopyWatch = ReturnType<typeof copyWatch>
export const IDLE: CopyState = { stale: false }

type Net = Pick<typeof api, 'get' | 'post'>

const httpStatus = (e: unknown) => (e as { status?: number } | null)?.status

// Nur die Kennung des zuletzt gesehenen Ergebnisses, keine Pfade.
const SEEN = 'oraos.files.copySeen'
const RECENT = 24 * 3600_000
function seen() {
  try { return localStorage.getItem(SEEN) } catch { return null }
}
function markSeen(id: string | undefined) {
  if (!id) return
  try { localStorage.setItem(SEEN, id) } catch { /* privater Modus */ }
}

function copyEnd(job: Pick<Job, 'id' | 'kind' | 'result' | 'error'>, dest: string, fresh: boolean): CopyEnd {
  const copy = copyStatus(job)
  const result = copy?.outcome
  const to = result?.dest ?? copy?.dest ?? dest
  return {
    id: job.id,
    dest: to,
    result,
    // Ein Ordner passt auch beim nächsten Mal nicht in sich selbst.
    retry: result ? [...result.failed.map((it) => it.path).filter((path) => !inside(to, path)), ...result.left] : [],
    // Bei einzelnen Fehlern steht der Grund schon am Eintrag.
    error: result && !result.left.length ? '' : job.error ?? '',
    fresh,
  }
}

// copyWatch startet und verfolgt den eigenen Auftrag. Kopiert wird nur auf dem Server:
// Schließen beendet hier bloß das Zusehen und beantwortet auch keine offene Frage.
export function copyWatch(net: Net, show: (state: CopyState) => void) {
  let state = IDLE
  let open = false
  // Antworten auf Anfragen aus einem früheren Abschnitt zählen nicht mehr.
  let turn = 0
  let answered = ''
  // Der Auftrag, dessen Abbruch gerade hinausgeht, und der, bei dem er angenommen ist.
  let cancelling = ''
  let stopping = ''
  let loading: Promise<void> | undefined
  let finding: Promise<boolean> | undefined
  const known = new Set<string>()

  const put = (next: Partial<CopyState>) => {
    state = { ...state, ...next }
    if (open) show(state)
  }
  const finish = (end: CopyEnd) => {
    turn++
    put({ live: undefined, sent: undefined, stale: false, end })
  }
  const follow = (next: Job) => {
    const job = next.id === stopping ? stoppingJob(next) : next
    known.add(job.id)
    if (state.end?.unsure) put({ end: undefined })
    if (!isLive(job)) return finish(copyEnd(job, state.live?.status.dest ?? '', true))
    const status = copyStatus(job) ?? state.live?.status
    if (!status) return
    // Bis der Server weiterarbeitet, meldet er die beantwortete Frage noch einmal.
    const old = !!status.question && status.question.id === answered
    put({ live: { job, status: old ? { ...status, phase: 'copying', question: undefined } : status }, stale: false })
  }

  const following = () => !!state.live?.job

  // Übernimmt den eigenen laufenden Auftrag oder zeigt das letzte noch nicht gesehene Ergebnis.
  const search = async (fresh: boolean) => {
    const now = turn
    const { jobs } = await net.get<{ jobs: Job[] }>('/jobs?limit=20&includeActive=true')
    if (now !== turn || !open) return false
    const own = jobs.filter(copyStatus)
    const job = own.find(isLive) ?? own[0]
    if (!job) return false
    if (isLive(job)) {
      follow(job)
      return true
    }
    if (job.id === seen() || job.id === state.end?.id || Date.now() - Date.parse(job.finishedAt ?? job.createdAt) > RECENT) return false
    const detail = await net.get<Job>('/jobs/' + enc(job.id))
    if (now !== turn || !open) return false
    finish(copyEnd(detail, '', fresh))
    return true
  }
  const find = (fresh: boolean) => (finding ??= search(fresh).finally(() => { finding = undefined }))

  const load = async () => {
    const job = state.live?.job
    if (!job) return
    const now = turn
    try {
      const next = await net.get<Job>('/jobs/' + enc(job.id))
      if (now === turn) follow(next)
    } catch (e) {
      if (now !== turn) return
      if (httpStatus(e) === 404) finish(copyEnd({ id: job.id, kind: COPY_JOB }, state.live?.status.dest ?? '', true))
      else put({ stale: true })
    }
  }
  // Nie zwei Abfragen zugleich, sonst überholt eine alte Antwort die neue.
  const check = () => (loading ??= load().finally(() => { loading = undefined }))

  const dismiss = () => {
    markSeen(state.end?.id)
    put({ end: undefined })
  }

  return {
    check,
    dismiss,
    open() {
      open = true
      find(false).catch(() => undefined)
    },
    close() {
      open = false
      turn++
      finding = undefined
    },
    // Ereignisse gehen ohne Pfade an alle Admins und sind deshalb nur der Anstoß zum Nachsehen.
    event(type: string, job: Partial<Job> | undefined) {
      if (state.live) {
        if (type !== 'job' || (job?.id === state.live.job?.id && (job?.state === 'done' || job?.state === 'failed'))) void check()
        return
      }
      if (type !== 'job') return void find(true).catch(() => undefined)
      const id = job?.id
      if (job?.kind !== COPY_JOB || !id || known.has(id) || finding) return
      find(true).then(() => known.add(id), () => undefined)
    },
    async start(dest: string, paths: string[]) {
      // Die Sperre greift sofort, nicht erst mit dem nächsten Zeichnen.
      if (state.live || !paths.length) return
      turn++
      finding = undefined
      markSeen(state.end?.id)
      put({ live: { status: { phase: 'scanning', dest, path: '', total: paths.length, done: 0, copied: 0, failedCount: 0, bytes: 0, totalBytes: 0 } }, end: undefined, sent: undefined, stale: false })
      try {
        follow((await net.post<S['JobStarted']>('/files/copy-jobs', { paths, destination: dest })).job)
      } catch (e) {
        const code = httpStatus(e) ?? 0
        // Ohne klare Antwort kann der Auftrag trotzdem laufen, bei 409 läuft schon ein anderer.
        const unsure = code === 0 || code >= 500
        const found = (unsure || code === 409) && await find(true).catch(() => false)
        if (found && unsure) return
        const end: CopyEnd = { dest, unsure, retry: paths, error: errorText(e), fresh: false }
        if (found && following()) put({ end })
        else finish(end)
      }
    },
    async reply(answer: PasteAnswer) {
      const { live, sent } = state
      const id = live?.status.question?.id
      if (!live?.job || !id || (sent?.busy && sent.id === id)) return
      put({ sent: { id, busy: true, error: '' } })
      try {
        await net.post(`/files/copy-jobs/${enc(live.job.id)}/answer`, { id, ...answer })
      } catch (e) {
        // 409: Die Frage ist schon beantwortet oder abgelaufen, der neue Stand zeigt, wie es weitergeht.
        if (httpStatus(e) !== 409) {
          if (state.sent?.id === id) put({ sent: { id, busy: false, error: errorText(e) } })
          return
        }
      }
      answered = id
      if (state.sent?.id === id) put({ sent: undefined })
      if (state.live?.status.question?.id === id) put({ live: { ...state.live, status: { ...state.live.status, phase: 'copying', question: undefined } } })
      await check()
    },
    // Gilt nur für den Auftrag, bei dem bestätigt wurde. Wie es ausgeht, sagt erst sein Ergebnis.
    async cancel(id: string) {
      if (cancelling === id || stopping === id || state.live?.job?.id !== id) return
      cancelling = id
      try {
        if (await requestCopyCancel(net, id)) {
          stopping = id
          if (state.live?.job?.id === id) follow(state.live.job)
        }
      } finally {
        cancelling = ''
      }
      // Eine Abfrage von vor dem Abbruch kennt ihn noch nicht.
      await loading
      await check()
    },
  }
}
