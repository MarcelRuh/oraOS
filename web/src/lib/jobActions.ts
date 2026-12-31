// Was sich mit einem Installationsauftrag noch tun lässt: abbrechen oder wiederholen.
type JobLike = { kind?: string; state: string; progress?: number; result?: unknown }

const INSTALL = 'app.install'
/** Ab hier startet die App – dann nimmt der Server keinen Abbruch mehr an. */
const CANCEL_UNTIL = 0.85

const field = (job: JobLike, key: string): unknown =>
  typeof job.result === 'object' && job.result !== null ? (job.result as Record<string, unknown>)[key] : undefined

export const canCancel = (job: JobLike): boolean => job.kind === INSTALL && job.state === 'running' && (job.progress ?? 0) < CANCEL_UNTIL

/** Ein auf Wunsch beendeter Kopierauftrag gilt dem Server als erledigt. */
export const wasCancelled = (job: JobLike): boolean => (job.state === 'failed' || (job.kind === 'files.copy' && job.state === 'done')) && field(job, 'cancelled') === true

/** Gescheitert, nicht abgebrochen: Nur dann kann es eine Wiederholung geben. */
export const failedInstall = (job: JobLike): boolean => job.kind === INSTALL && job.state === 'failed' && !wasCancelled(job)

/** Bis wann (Unix-Sekunden) der Server die Installation wiederholt, 0 = gar nicht. */
export function retryUntil(job: JobLike): number {
  const until = field(job, 'retryUntil')
  return failedInstall(job) && typeof until === 'number' && Number.isFinite(until) && until > 0 ? until : 0
}
