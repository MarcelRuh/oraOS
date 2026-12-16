// Angemeldete Person für die ganze Oberfläche.
import { createContext, useContext } from 'react'
import type { S } from '../api/client'

export type SessionCtx = {
  user: S['User']
  isAdmin: boolean
  logout: () => Promise<void>
}

export const SessionContext = createContext<SessionCtx | null>(null)

export function useSession(): SessionCtx {
  const v = useContext(SessionContext)
  if (!v) throw new Error('SessionContext fehlt')
  return v
}
