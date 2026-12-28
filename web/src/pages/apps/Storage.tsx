// Speicher der Apps, getrennt nach Daten, Images und Protokollen. Das Messen kostet
// Lesezugriffe, deshalb lädt es nur auf Wunsch und ohne Wiederholung.
import { useState } from 'react'
import { usePrefs } from '../../lib/prefs'
import { bytes, dateTime } from '../../lib/format'
import { navigate } from '../../lib/router'
import { byStorage, storageSum, type AppStorage, type MemoryGrowth, type StorageUsage } from '../../lib/resources'
import { useApi } from '../../lib/useApi'
import { Alert, Button, Loading, Modal } from '../../components/ui'

const PATH = '/resources/storage'
const muted = 'text-xs text-stone-600 dark:text-stone-400'

export function GrowthNote({ growth }: { growth: MemoryGrowth }) {
  const { t, lang } = usePrefs()
  const since = dateTime(new Date(growth.since * 1000).toISOString(), lang)
  const { samples = 0, bytesPerHour = 0, peakBytes = 0 } = growth
  const trend = [
    bytesPerHour > 0 && t(`Im Schnitt etwa ${bytes(bytesPerHour, lang)} mehr pro Stunde`, `About ${bytes(bytesPerHour, lang)} more per hour on average`),
    peakBytes > 0 && t(`Höchstwert ${bytes(peakBytes, lang)}`, `Peak ${bytes(peakBytes, lang)}`),
    samples > 0 && t(`${samples.toLocaleString(lang)} Messwerte`, `${samples.toLocaleString(lang)} readings`),
  ].filter(Boolean)
  return (
    <Alert tone="warn" title={t('Arbeitsspeicher steigt ungewöhnlich', 'Memory use is rising unusually')}>
      {t(
        `Seit ${since} von ${bytes(growth.fromBytes, lang)} auf ${bytes(growth.toBytes, lang)}. Ein Neustart der App hilft oft; eine RAM-Grenze schützt den Server.`,
        `From ${bytes(growth.fromBytes, lang)} to ${bytes(growth.toBytes, lang)} since ${since}. Restarting the app often helps; a RAM limit protects the server.`,
      )}
      {trend.length > 0 && <p className="mt-1 tabular-nums">{trend.join(' · ')}</p>}
      <p className="mt-1">{t('Das ist ein Trend, kein Beweis für einen Fehler. Auch Zwischenspeicher oder viel Nutzung können ihn erklären.', 'This is a trend, not proof of a fault. Caches or heavy use can also explain it.')}</p>
    </Alert>
  )
}

/** Balken und Werte einer App; die Farben tragen nie allein die Bedeutung. */
export function StorageSplit({ app }: { app: AppStorage }) {
  const { t, lang } = usePrefs()
  const sum = storageSum(app)
  const parts = [
    { label: t('Daten', 'Data'), value: app.dataBytes, color: 'bg-brand-500' },
    { label: 'Images', value: app.imageBytes, color: 'bg-sky-500' },
    { label: t('Protokolle', 'Logs'), value: app.logBytes, color: 'bg-amber-500' },
  ]
  return (
    <div className="space-y-2">
      <div className="flex h-2 gap-px overflow-hidden rounded-full bg-stone-200 dark:bg-white/10" aria-hidden="true">
        {sum > 0 && parts.map((p) => !!p.value && <div key={p.label} className={p.color} style={{ width: `${(p.value / sum) * 100}%` }} />)}
      </div>
      <dl className="grid grid-cols-[repeat(auto-fit,minmax(6.5rem,1fr))] gap-2">
        {parts.map((p) => (
          <div key={p.label} className="min-w-0 rounded-lg bg-stone-100/80 px-2.5 py-1.5 dark:bg-white/[0.04]">
            <dt className={`flex items-center gap-1.5 ${muted}`}>
              <span className={`size-2 shrink-0 rounded-full ${p.color}`} aria-hidden="true" />
              <span className="truncate">{p.label}</span>
            </dt>
            <dd className="text-sm font-semibold tabular-nums">{p.value === undefined ? t('unbekannt', 'unknown') : bytes(p.value, lang)}</dd>
          </div>
        ))}
      </dl>
      {app.imagesShared && <p className={muted}>{t('Teile der Images nutzt auch eine andere App.', 'Another app uses parts of these images too.')}</p>}
    </div>
  )
}

function useStorage(on: boolean) {
  return useApi<StorageUsage>(on ? PATH : null)
}

function Failed({ error, retry }: { error: string; retry: () => void }) {
  const { t } = usePrefs()
  return (
    <Alert tone="warn" title={t('Belegung nicht abrufbar', 'Storage use unavailable')}>
      <p>{error}</p>
      <Button size="sm" icon="refresh" className="mt-2" onClick={retry}>{t('Erneut versuchen', 'Try again')}</Button>
    </Alert>
  )
}

/** Abschnitt im Verbrauchsfenster einer App; gemessen wird erst nach dem Klick. */
export function AppSpace({ id }: { id: string }) {
  const { t } = usePrefs()
  const [on, setOn] = useState(false)
  const { data, error, reload } = useStorage(on)
  const app = data?.apps.find((a) => a.id === id)
  return (
    <section className="space-y-3">
      <h3 className="font-semibold">{t('Speicherplatz', 'Storage')}</h3>
      {!on ? (
        <Button size="sm" icon="storage" onClick={() => setOn(true)}>{t('Daten, Images und Protokolle messen', 'Measure data, images and logs')}</Button>
      ) : error ? (
        <Failed error={error} retry={() => void reload()} />
      ) : !data ? (
        <Loading />
      ) : app ? (
        <>
          <StorageSplit app={app} />
          {app.memoryGrowth && <GrowthNote growth={app.memoryGrowth} />}
        </>
      ) : (
        <p className={muted}>{t('Für diese App gibt es noch keine Messung.', 'There is no measurement for this app yet.')}</p>
      )}
    </section>
  )
}

export function StorageModal({ onClose }: { onClose: () => void }) {
  const { t, lang } = usePrefs()
  const { data, error, loading, reload } = useStorage(true)
  const [again, setAgain] = useState(false)
  const measure = async () => {
    setAgain(true)
    await reload()
    setAgain(false)
  }
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t('Speicher der Apps', 'App storage')}
      footer={
        <>
          <Button icon="refresh" busy={loading || again} onClick={() => void measure()}>{t('Neu messen', 'Measure again')}</Button>
          <Button variant="primary" onClick={onClose}>{t('Schließen', 'Close')}</Button>
        </>
      }
    >
      {error ? (
        <Failed error={error} retry={() => void reload()} />
      ) : !data ? (
        <>
          <Loading />
          <p className={`text-center ${muted}`}>{t('Bei großen Apps dauert das Messen etwas.', 'Measuring large apps takes a moment.')}</p>
        </>
      ) : (
        // Fokussierbar, damit die Liste auch ohne Maus rollt; meist steht kein Bedienelement darin.
        <div className="space-y-4" role="group" tabIndex={0} aria-label={t('Belegung je App', 'Storage use per app')}>
          {data.imageBytes !== undefined && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
              <p>
                {t(`Alle Images zusammen: ${bytes(data.imageBytes, lang)}`, `All images together: ${bytes(data.imageBytes, lang)}`)}
                {!!data.unusedImageBytes && t(`, davon ungenutzt: ${bytes(data.unusedImageBytes, lang)}`, `, unused: ${bytes(data.unusedImageBytes, lang)}`)}
              </p>
              {!!data.unusedImageBytes && <Button size="sm" onClick={() => navigate('/apps?view=docker')}>{t('In Docker aufräumen', 'Clean up in Docker')}</Button>}
            </div>
          )}
          {data.apps.length === 0 && <p className="text-sm">{t('Noch keine Apps installiert.', 'No apps installed yet.')}</p>}
          <ul className="space-y-3">
            {byStorage(data.apps).map((a) => (
              <li key={a.id} className="space-y-3 rounded-xl bg-white/80 p-4 ring-1 ring-stone-200/90 dark:bg-white/[0.035] dark:ring-white/[0.07]">
                <div className="flex items-baseline justify-between gap-3">
                  <h3 className="min-w-0 font-semibold break-words">{a.name}</h3>
                  <span className="shrink-0 text-sm font-semibold tabular-nums">{bytes(storageSum(a), lang)}</span>
                </div>
                <StorageSplit app={a} />
                {a.memoryGrowth && <GrowthNote growth={a.memoryGrowth} />}
              </li>
            ))}
          </ul>
          <p className={muted}>
            {t('Selbst gewählte Ordner außerhalb des App-Ordners zählen nicht mit. Gemeinsam genutzte Images stehen bei jeder App in voller Größe.', 'Custom folders outside the app folder are not included. Shared images are listed at full size for each app.')}
          </p>
        </div>
      )}
    </Modal>
  )
}
