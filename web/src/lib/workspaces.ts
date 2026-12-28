// Persönliche Schreibtischprofile: jedes hat seine eigene Anordnung der Karten.
import { ApiError, errorText } from '../api/client'

type T = (de: string, en: string) => string

export type Workspace = { id: string; name: string }
export type Workspaces = { active: string; items: Workspace[] }

export const MAX_WORKSPACES = 12
export const NAME_LENGTH = 40
/** Das Standardprofil lässt sich umbenennen, aber nicht löschen. */
export const DEFAULT_WORKSPACE = 'default'

export const workspaceName = (w: Workspace, t: T) => w.name || t('Standard', 'Default')

/** Ohne angelegtes Profil gilt weiterhin die eine Anordnung; sie heißt dann Standard. */
export function workspaceList(data: Workspaces | undefined): Workspaces {
  return data?.items?.length ? data : { active: DEFAULT_WORKSPACE, items: [{ id: DEFAULT_WORKSPACE, name: '' }] }
}

/** Was an einem Namen nicht passt, sonst leer. `except` ist das Profil, das ihn schon trägt. */
export function nameProblem(name: string, items: Workspace[], t: T, except = ''): string {
  const wanted = name.trim()
  if (!wanted) return t('Gib dem Profil einen Namen.', 'Give the profile a name.')
  if ([...wanted].length > NAME_LENGTH) return t(`Höchstens ${NAME_LENGTH} Zeichen.`, `At most ${NAME_LENGTH} characters.`)
  if (items.some((w) => w.id !== except && workspaceName(w, t).toLowerCase() === wanted.toLowerCase())) return t('Ein Profil mit diesem Namen gibt es schon.', 'A profile with this name already exists.')
  return ''
}

export function workspaceError(e: unknown, t: T): string {
  switch (e instanceof ApiError ? e.code : '') {
    case 'workspace_gone':
    case 'not_found':
      return t('Dieses Profil gibt es nicht mehr. Lade die Seite neu.', 'This profile no longer exists. Reload the page.')
    case 'workspace_limit':
      return t(`Mehr als ${MAX_WORKSPACES} Profile sind nicht möglich.`, `You can have up to ${MAX_WORKSPACES} profiles.`)
    case 'workspace_name_taken':
      return t('Ein Profil mit diesem Namen gibt es schon.', 'A profile with this name already exists.')
    case 'workspace_default':
      return t('Das Standardprofil bleibt immer erhalten.', 'The default profile always stays.')
    default:
      return errorText(e)
  }
}
