// Welche Apps zuerst Aufmerksamkeit brauchen – gemeinsam für Startseite und „Installiert“.
type State = { state: string }

const urgency = (a: State) => (a.state === 'error' ? 2 : a.state === 'partial' ? 1 : 0)

export const needsAttention = (a: State) => urgency(a) > 0

/** Gestörte Apps nach vorn, sonst bleibt die Reihenfolge unverändert. */
export const byUrgency = <A extends State>(apps: A[]): A[] => [...apps].sort((a, b) => urgency(b) - urgency(a))
