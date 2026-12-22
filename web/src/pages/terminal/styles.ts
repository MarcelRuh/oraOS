// xterm legt beim Öffnen <style>-Elemente an und beschreibt sie auch später neu.
// Die strenge CSP (style-src 'self') sperrt solche Elemente. Statt die CSP zu
// lockern, landen die Regeln in adoptedStyleSheets – das erlaubt sie.

// adoptStyles führt open() aus und fängt dabei jedes createElement('style') ab.
// Die Umleitung gilt nur für die Dauer dieses einen, synchronen Aufrufs. Zurück
// kommt eine Funktion, die alle Regeln wieder entfernt.
export function adoptStyles(open: () => void): () => void {
  const sheets: CSSStyleSheet[] = []
  const remove = () => {
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter((s) => !sheets.includes(s))
  }
  const create = document.createElement.bind(document)
  document.createElement = ((tag: string, options?: ElementCreationOptions) => (tag === 'style' ? standIn(create('span'), sheets) : create(tag, options))) as typeof document.createElement
  try {
    open()
  } catch (e) {
    remove()
    throw e
  } finally {
    Reflect.deleteProperty(document, 'createElement') // das Original steht im Prototyp
  }
  return remove
}

// standIn macht aus el einen unsichtbaren Platzhalter: Was xterm in textContent
// schreibt, wird zum Inhalt eines Stylesheets.
function standIn(el: HTMLElement, sheets: CSSStyleSheet[]): HTMLElement {
  const sheet = new CSSStyleSheet()
  sheets.push(sheet)
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet]
  let text = ''
  Object.defineProperty(el, 'textContent', {
    get: () => text,
    set: (v: string | null) => {
      text = v ?? ''
      sheet.replaceSync(text)
    },
  })
  el.hidden = true
  return el
}
