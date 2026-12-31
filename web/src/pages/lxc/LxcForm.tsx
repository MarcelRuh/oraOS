// Container erstellen (ct fehlt) oder ändern. Beim Erstellen bleibt der Dialog eingehängt, damit nach
// „Im Hintergrund weiter“ oder einem Fehler keine Eingabe verloren geht.
import { useId, useState } from 'react'
import { flushSync } from 'react-dom'
import { Alert, Button, ErrorText, Field, Modal, Select, Spinner, TextField, Toggle, cx } from '../../components/ui'
import { bytes } from '../../lib/format'
import { usePrefs } from '../../lib/prefs'
import { memory } from '../vms/types'
import { LxcIcon } from './LxcIcon'
import { type Container, CUSTOM, editForm, type Form, formBody, formErrors, ipRejected, isLan, lanRange, LIMITS, LOCAL, type LxcList, NAT, networkLabel, newForm, poolLabel, progressText, unlimited, withNetwork } from './types'
import type { Lxc } from './useLxc'

const ORDER: (keyof Form)[] = ['template', 'name', 'cores', 'memory', 'pool', 'disk', 'network', 'ip']

export function LxcForm({ ct, list, lxc, open, onClose, onDone }: { ct?: Container; list: LxcList; lxc: Lxc; open: boolean; onClose: () => void; onDone: () => void }) {
  const { t, lang } = usePrefs()
  const [form, setForm] = useState<Form>(() => (ct ? editForm(ct) : newForm(list)))
  const [checked, setChecked] = useState(false)
  const [error, setError] = useState('')
  const [running, setRunning] = useState(false)
  const id = useId()
  const field = (key: keyof Form) => `${id}-${key}`
  const set = <K extends keyof Form>(key: K, value: Form[K]) => setForm((f) => ({ ...f, [key]: value }))
  const errors = checked && !running ? formErrors(form, list, t, ct) : {}
  // Hat der Dienst die Adresse abgelehnt, steht das am Feld statt über dem Formular.
  const rejected = running ? '' : ipRejected(form, lxc.failure, ct)
  const ipProblem = errors.ip || rejected
  const single = list.singleDisk?.id === form.pool ? list.singleDisk : undefined
  // Eine inzwischen fehlende Platte bleibt ebenso sichtbar.
  const pools = list.pools.includes(form.pool) ? list.pools : [...list.pools, form.pool]
  const poolHint =
    form.pool === LOCAL
      ? t('Hier gibt es keine Größengrenze: Der Container kann die Systemplatte füllen.', 'There is no size limit here: the container can fill up the system disk.')
      : single
        ? t(`${bytes(single.freeBytes, lang)} frei. Hier gibt es keine Größengrenze: Der Container kann die Platte füllen.`, `${bytes(single.freeBytes, lang)} free. There is no size limit here: the container can fill up the drive.`)
        : unlimited(form.pool)
          ? t('Die Einzelfestplatte ist nicht verfügbar.', 'The single drive is not available.')
          : t('ZFS-Pool auf diesem Gerät', 'ZFS pool on this device')
  // Ein inzwischen fehlendes Netz bleibt sichtbar, statt still zu einem anderen zu werden.
  const known = [...list.lans.map((l) => l.network), ...list.bridges]
  const networks = form.network === NAT || known.includes(form.network) ? known : [...known, form.network]
  const lan = list.lans.find((l) => l.network === form.network)
  const range = lan && lanRange(lan)
  const networkHint = isLan(form.network)
    ? t(`Über ${form.network.slice(4)} ist der Container unter seiner eigenen IP im Heimnetz erreichbar. Die Adresse dieses Geräts bleibt unverändert.`, `The container has its own IP on your home network via ${form.network.slice(4)}. The address of this device stays unchanged.`)
    : form.network !== NAT
      ? t('Der Container ist im Heimnetz erreichbar und bekommt seine Adresse vom Router. Eine feste Adresse stellst du im Router oder im Container ein.', 'The container is reachable on your home network and gets its address from the router. Set a fixed address in the router or in the container.')
      : known.length > 0
        ? t('Kommt ins Internet, ist aber nur von diesem Gerät aus erreichbar.', 'Can reach the internet, but is only reachable from this device.')
        : t('Kommt ins Internet, ist aber nur von diesem Gerät aus erreichbar. Für das Heimnetz braucht das Gerät eine Netzwerkbrücke.', 'Can reach the internet, but is only reachable from this device. For the home network, the device needs a network bridge.')
  const ram = Number(form.memory)
  const save = ct ? t('Speichern', 'Save') : t('Container erstellen', 'Create container')

  const submit = async () => {
    setChecked(true)
    if (running || lxc.busy) return
    const found = formErrors(form, list, t, ct)
    const first = ORDER.find((key) => found[key])
    if (first) return document.getElementById(field(first))?.focus()
    setRunning(true)
    setError('')
    const failure = await lxc.run(formBody(form, ct !== undefined))
    // Sofort anzeigen, damit das abgelehnte Feld wieder bedienbar ist und den Fokus bekommen kann.
    flushSync(() => {
      setRunning(false)
      setError(failure ?? '')
    })
    if (failure === null) onDone()
    else document.getElementById(`${id}-form`)?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  }
  const close = () => {
    if (error) lxc.dismiss()
    setError('')
    onClose()
  }

  return (
    <Modal
      open={open}
      onClose={close}
      closeDisabled={running && ct !== undefined}
      wide
      title={ct ? t(`„${ct.name}“ bearbeiten`, `Edit “${ct.name}”`) : t('Neuer Container', 'New container')}
      footer={
        <>
          <Button onClick={close} disabled={running && ct !== undefined} className="grow sm:grow-0">
            {running && !ct ? t('Im Hintergrund weiter', 'Continue in background') : t('Abbrechen', 'Cancel')}
          </Button>
          <Button type="submit" form={`${id}-form`} variant="primary" busy={running} disabled={lxc.busy} className="grow sm:grow-0">
            {save}
          </Button>
        </>
      }
    >
      <form
        id={`${id}-form`}
        noValidate
        className="space-y-6"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        {running && (
          <div role="status" className="flex items-center gap-3 rounded-md bg-stone-100 p-4 text-sm dark:bg-stone-800/60">
            <Spinner className="size-5 shrink-0" />
            <p className="min-w-0 break-words">
              {progressText(formBody(form, ct !== undefined), t)} {!ct && t('Beim ersten Mal lädt oraOS das System aus dem Internet. Das kann einige Minuten dauern.', 'The first time, oraOS downloads the system from the internet. This can take a few minutes.')}
            </p>
          </div>
        )}
        <ErrorText error={lxc.failure?.code === 'ip' ? '' : error} />
        <fieldset disabled={running} className="min-w-0 space-y-6">
          {!ct && (
            <>
              <fieldset aria-describedby={errors.template ? `${id}-template-error` : undefined}>
                <legend className="mb-2 text-sm font-medium">{t('Betriebssystem', 'Operating system')}</legend>
                <div className="grid gap-2 sm:grid-cols-2">
                  {list.templates.map((x, i) => (
                    <label
                      key={x.id}
                      className={cx(
                        'flex min-h-11 cursor-pointer items-center gap-3 rounded-xl p-3 ring-1 transition-colors',
                        form.template === x.id ? 'bg-brand-50 ring-2 ring-brand-500 dark:bg-brand-950/40' : 'ring-stone-200 hover:bg-stone-50 dark:ring-stone-800 dark:hover:bg-stone-800/50',
                      )}
                    >
                      <input type="radio" name={`${id}-template`} id={i === 0 ? field('template') : undefined} checked={form.template === x.id} onChange={() => set('template', x.id)} className="order-last size-4 shrink-0 accent-brand-600" />
                      <LxcIcon template={x.id} className="size-8" />
                      <span className="min-w-0 flex-1 text-sm">
                        <span className="block font-medium break-words">{x.label}</span>
                        {x.id.startsWith(CUSTOM) && <span className="block text-xs text-stone-600 dark:text-stone-400">{t('Eigene Vorlage', 'Own template')}</span>}
                      </span>
                    </label>
                  ))}
                </div>
                {errors.template && <p id={`${id}-template-error`} className="mt-1.5 text-xs font-medium text-red-700 dark:text-red-400">{errors.template}</p>}
              </fieldset>
              <TextField id={field('name')} label="Name" hint={t('Kleinbuchstaben, Ziffern und Bindestriche, zum Beispiel „webserver“', 'Lowercase letters, digits and hyphens, for example “webserver”')} error={errors.name} value={form.name} onChange={(e) => set('name', e.target.value)} required maxLength={40} autoComplete="off" autoCapitalize="off" spellCheck={false} data-autofocus={rejected ? undefined : true} />
            </>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField id={field('cores')} label={t('Prozessorkerne', 'Processor cores')} type="number" inputMode="numeric" min={LIMITS.cores[0]} max={LIMITS.cores[1]} required error={errors.cores} value={form.cores} onChange={(e) => set('cores', e.target.value)} />
            <div className="space-y-2">
              <TextField id={field('memory')} label={t('Arbeitsspeicher (MiB)', 'Memory (MiB)')} type="number" inputMode="numeric" min={LIMITS.memory[0]} max={LIMITS.memory[1]} required error={errors.memory} value={form.memory} onChange={(e) => set('memory', e.target.value)} />
              <div role="group" aria-label={t('Arbeitsspeicher schnell wählen', 'Quick memory choice')} className="flex flex-wrap gap-2">
                {[512, 1024, 2048, 4096].map((m) => (
                  <Button key={m} size="sm" aria-pressed={ram === m} onClick={() => set('memory', String(m))} className="aria-pressed:ring-2 aria-pressed:ring-brand-500">
                    {memory(m, lang)}
                  </Button>
                ))}
              </div>
            </div>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            {!ct && (
              <Field label={t('Speicherort', 'Storage location')} htmlFor={field('pool')} error={errors.pool} hint={poolHint}>
                <Select id={field('pool')} value={form.pool} aria-describedby={`${field('pool')}-${errors.pool ? 'error' : 'hint'}`} aria-invalid={errors.pool ? true : undefined} onChange={(e) => set('pool', e.target.value)}>
                  {pools.map((pool) => (
                    <option key={pool} value={pool}>
                      {poolLabel(pool, list, t)}
                    </option>
                  ))}
                </Select>
              </Field>
            )}
            {!unlimited(form.pool) && (
              <TextField id={field('disk')} label={t('Speicherplatz (GiB)', 'Disk space (GiB)')} type="number" inputMode="numeric" min={ct ? ct.disk : LIMITS.disk[0]} max={LIMITS.disk[1]} required hint={ct ? t('Lässt sich nur vergrößern', 'Can only grow') : t('Lässt sich später vergrößern, aber nicht verkleinern', 'Can grow later, but not shrink')} error={errors.disk} value={form.disk} onChange={(e) => set('disk', e.target.value)} />
            )}
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              label={t('Netzwerk', 'Network')}
              htmlFor={field('network')}
              error={errors.network}
              hint={networkHint}
            >
              <Select id={field('network')} value={form.network} aria-describedby={`${field('network')}-${errors.network ? 'error' : 'hint'}`} aria-invalid={errors.network ? true : undefined} onChange={(e) => {
                const network = e.target.value
                setForm((f) => withNetwork(f, network, ct))
              }}>
                <option value={NAT}>{t('Privates Netz (empfohlen)', 'Private network (recommended)')}</option>
                {networks.map((network) => (
                  <option key={network} value={network}>
                    {networkLabel(network, t)}
                  </option>
                ))}
              </Select>
            </Field>
            {form.network === NAT && (
              <TextField id={field('ip')} label={t('Feste Adresse (freiwillig)', 'Fixed address (optional)')} hint={t('10.77.70.2 bis 10.77.70.254, leer für automatisch', '10.77.70.2 to 10.77.70.254, empty for automatic')} error={ipProblem} value={form.ip} onChange={(e) => set('ip', e.target.value.trim())} placeholder="10.77.70.20" autoComplete="off" autoCapitalize="off" spellCheck={false} data-autofocus={rejected ? true : undefined} />
            )}
            {isLan(form.network) && (
              <TextField
                id={field('ip')}
                label={t('Feste IPv4-Adresse', 'Fixed IPv4 address')}
                required
                hint={
                  lan &&
                  range && (
                    <>
                      {t(`${range.first} bis ${range.last}. Nimm eine freie Adresse außerhalb des DHCP-Bereichs, also eine, die dein Router nicht selbst vergibt.`, `${range.first} to ${range.last}. Choose a free address outside the DHCP range, so one your router does not hand out itself.`)}
                      <span className="mt-1 block">
                        {t(`Vergeben: ${lan.host} (dieses Gerät)`, `In use: ${lan.host} (this device)`)}
                        {lan.gateway && lan.gateway !== lan.host && t(`, ${lan.gateway} (Router)`, `, ${lan.gateway} (router)`)}
                      </span>
                      <span className="mt-1 block">
                        {t('oraOS prüft die Adresse beim Speichern und beim Start über die Oberfläche. Ausgeschaltete Geräte können unentdeckt bleiben.', 'oraOS checks the address when you save or start the container here. Devices that are switched off may go undetected.')}
                      </span>
                    </>
                  )
                }
                error={ipProblem}
                value={form.ip}
                onChange={(e) => set('ip', e.target.value.trim())}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                data-autofocus={rejected ? true : undefined}
              />
            )}
          </div>
          <div className="space-y-4">
            <Toggle checked={form.auto} onChange={(v) => set('auto', v)} disabled={running} label={t('Automatisch starten', 'Start automatically')} hint={t('Startet mit dem Gerät', 'Starts with the device')} />
            <Toggle checked={form.daily} onChange={(v) => set('daily', v)} disabled={running} label={t('Jede Nacht sichern', 'Back up every night')} hint={t('Die 7 neuesten bleiben. Sie liegen unverschlüsselt auf der Systemplatte dieses Geräts.', 'The 7 newest are kept. They are stored unencrypted on this device’s system disk.')} />
          </div>
          {!ct && <Alert tone="info">{t('Der Container ist nach dem Erstellen aus. Danach startest du ihn und richtest ihn im Terminal ein.', 'The container is off after it has been created. Then start it and set it up in the terminal.')}</Alert>}
        </fieldset>
      </form>
    </Modal>
  )
}
