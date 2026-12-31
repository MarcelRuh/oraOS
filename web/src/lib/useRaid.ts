import type { RaidView } from './raidStorage'
import { useApi, useInterval, type Loaded } from './useApi'

/** Nur vorhandene Verbünde aktualisieren, beim Abgleich häufiger. */
export function useRaid(enabled = true): Loaded<RaidView> {
  const raid = useApi<RaidView>(enabled ? '/storage/raid' : null)
  const arrays = raid.data?.arrays
  const syncing = arrays?.some((a) => a.state === 'syncing' || a.syncAction || a.syncPercent !== undefined)
  useInterval(() => void raid.reload(), syncing ? 10_000 : 60_000, enabled && !!arrays?.length)
  return raid
}
