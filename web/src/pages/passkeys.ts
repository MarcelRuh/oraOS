// Passkeys (WebAuthn) mit den eingebauten Browser-Funktionen, ohne Bibliothek:
// Prüfen, ob sie hier gehen, erstellen, anmelden und Fehler verständlich machen.
import { api, ApiError, errorText, type S } from '../api/client'

type Translate = (de: string, en: string) => string

// address = IP-Adresse statt Name, insecure = kein HTTPS, browser = Funktionen fehlen
export type PasskeySupport = 'ok' | 'address' | 'insecure' | 'browser'

const isIP = (host: string) => host.startsWith('[') || /^\d{1,3}(\.\d{1,3}){3}$/.test(host)

export function passkeySupport(): PasskeySupport {
  // Zuerst die Adresse: http://127.0.0.1 gilt als sicher, erlaubt aber keine Passkeys.
  if (isIP(location.hostname)) return 'address'
  if (!window.isSecureContext) return 'insecure'
  const pkc = window.PublicKeyCredential as typeof PublicKeyCredential | undefined
  const usable =
    typeof pkc?.parseCreationOptionsFromJSON === 'function' &&
    typeof pkc.parseRequestOptionsFromJSON === 'function' &&
    typeof pkc.prototype.toJSON === 'function' &&
    !!navigator.credentials
  return usable ? 'ok' : 'browser'
}

export function supportText(support: Exclude<PasskeySupport, 'ok'>, t: Translate): string {
  if (support === 'address')
    return t(
      'Unter einer IP-Adresse erlauben Browser keine Passkeys. Öffne oraOS über den Namen des Servers, zum Beispiel https://oraos.local.',
      'Browsers do not allow passkeys on an IP address. Open oraOS using the server name, for example https://oraos.local.',
    )
  if (support === 'insecure')
    return t('Passkeys brauchen eine sichere Verbindung. Öffne oraOS mit https:// statt http://.', 'Passkeys need a secure connection. Open oraOS with https:// instead of http://.')
  return t(
    'Dieser Browser unterstützt Passkeys nicht oder ist zu alt. Aktualisiere ihn oder nimm einen anderen Browser.',
    'This browser does not support passkeys or is too old. Update it or use another browser.',
  )
}

function credentialJSON(c: Credential | null): S['PasskeyFinish']['credential'] {
  if (!c) throw new DOMException('Kein Passkey gewählt', 'NotAllowedError')
  return (c as PublicKeyCredential).toJSON() as S['PasskeyFinish']['credential']
}

export async function createPasskey(name: string, password: string, signal: AbortSignal): Promise<void> {
  const start = await api.post<S['PasskeyOptions']>('/auth/passkeys/register/begin', { name, password } satisfies S['PasskeyRegister'])
  signal.throwIfAborted()
  const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(start.publicKey as unknown as PublicKeyCredentialCreationOptionsJSON)
  const credential = credentialJSON(await navigator.credentials.create({ publicKey, signal }))
  await api.post('/auth/passkeys/register/finish', { id: start.id, credential } satisfies S['PasskeyFinish'])
}

// Anmeldung ohne Benutzernamen: Der Browser bietet die Passkeys dieser Adresse an.
export async function loginWithPasskey(remember: boolean, signal: AbortSignal): Promise<S['Session']> {
  const start = await api.post<S['PasskeyOptions']>('/auth/passkeys/login/begin', {} satisfies S['PasskeyStart'])
  signal.throwIfAborted()
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(start.publicKey as unknown as PublicKeyCredentialRequestOptionsJSON)
  const credential = credentialJSON(await navigator.credentials.get({ publicKey, signal }))
  return api.post<S['Session']>('/auth/passkeys/login/finish', { id: start.id, credential, remember } satisfies S['PasskeyLogin'])
}

export function passkeyError(e: unknown, action: 'create' | 'login', t: Translate): string {
  if (e instanceof ApiError) return errorText(e)
  const name = e instanceof DOMException ? e.name : ''
  // Chromium meldet ein nicht vertrautes Zertifikat ebenfalls als NotAllowedError.
  if (name === 'NotAllowedError' && /certificate/i.test((e as DOMException).message))
    return t(
      'Der Browser vertraut dem Zertifikat von oraOS nicht und sperrt deshalb Passkeys. Die Warnung zu bestätigen reicht nicht: Das Zertifikat muss auf diesem Gerät als vertrauenswürdig eingerichtet sein.',
      'The browser does not trust the oraOS certificate and therefore blocks passkeys. Accepting the warning is not enough: the certificate must be set up as trusted on this device.',
    )
  if (name === 'NotAllowedError' || name === 'AbortError')
    return action === 'create'
      ? t('Abgebrochen oder Zeit abgelaufen. Es wurde kein Passkey gespeichert.', 'Cancelled or timed out. No passkey was saved.')
      : t(
          'Abgebrochen, Zeit abgelaufen oder kein passender Passkey vorhanden. Versuche es noch einmal oder melde dich mit dem Passwort an.',
          'Cancelled, timed out or no matching passkey found. Try again or sign in with your password.',
        )
  if (name === 'SecurityError')
    return t(
      'Der Browser erlaubt Passkeys unter dieser Adresse nicht. Öffne oraOS mit https:// und dem Namen des Servers. Das Gerät muss dem Zertifikat vertrauen.',
      'The browser does not allow passkeys on this address. Open oraOS with https:// and the server name. The device must trust the certificate.',
    )
  if (name === 'InvalidStateError' && action === 'create')
    return t('Auf diesem Gerät oder Sicherheitsschlüssel gibt es schon einen Passkey für dein Konto.', 'This device or security key already has a passkey for your account.')
  if (name === 'NotSupportedError' || name === 'ConstraintError')
    return t(
      'Dieses Gerät kann den Passkey nicht verwenden. Richte eine Bildschirmsperre ein oder nimm einen Sicherheitsschlüssel mit PIN.',
      'This device cannot use the passkey. Set up a screen lock or use a security key with a PIN.',
    )
  return action === 'create'
    ? t('Der Passkey konnte nicht erstellt werden. Bitte noch einmal versuchen.', 'The passkey could not be created. Please try again.')
    : t('Die Anmeldung mit Passkey hat nicht geklappt. Versuche es noch einmal oder nimm das Passwort.', 'Signing in with a passkey failed. Try again or use your password.')
}
