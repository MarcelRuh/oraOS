// Bild einer installierten App: Katalog-Apps nutzen ihr eingebautes Logo,
// eigene Apps ihr Original-Bild (aus x-casaos.icon bzw. x-oraos.icon). Fehlt
// es, erkennt oraOS bekannte Programme am Image-Namen und nimmt das passende
// Logo aus dem Katalog.
import { enc, type S } from '../api/client'

// Teil des Image-Namens → Katalog-App mit dem passenden Logo.
const imageLogos: [string, string][] = [
  ['jellyfin', 'jellyfin'],
  ['nextcloud', 'nextcloud'],
  ['home-assistant', 'homeassistant'],
  ['homeassistant', 'homeassistant'],
  ['immich', 'immich'],
  ['paperless', 'paperless-ngx'],
  ['syncthing', 'syncthing'],
  ['vaultwarden', 'vaultwarden'],
  ['adguard', 'adguardhome'],
  ['plex', 'plex'],
  ['radarr', 'radarr'],
  ['sonarr', 'sonarr'],
  ['prowlarr', 'prowlarr'],
  ['seerr', 'seerr'],
  ['profilarr', 'profilarr'],
  ['sabnzbd', 'sabnzbd'],
  ['lidarr', 'lidarr'],
  ['bazarr', 'bazarr'],
  ['qbittorrent', 'qbittorrent'],
  ['audiobookshelf', 'audiobookshelf'],
  ['navidrome', 'navidrome'],
  ['uptime-kuma', 'uptime-kuma'],
  ['gitea', 'gitea'],
  ['mealie', 'mealie'],
  ['stirling-pdf', 'stirling-pdf'],
  ['freshrss', 'freshrss'],
  ['memos', 'memos'],
  ['kavita', 'kavita'],
  ['nginx-proxy-manager', 'nginx-proxy-manager'],
  ['frps', 'frps'],
  ['frpc', 'frpc'],
]

// imageRepo liefert den Namen des Images ohne Registry, Pfad, Tag und Digest,
// z. B. „lscr.io/linuxserver/jellyfin:latest“ → „jellyfin“.
export function imageRepo(image: string): string {
  const noDigest = image.split('@')[0]
  const last = noDigest.split('/').pop() ?? ''
  return last.split(':')[0].toLowerCase()
}

export function catalogLogoFor(images: string[]): string | undefined {
  for (const img of images) {
    const repo = imageRepo(img)
    const hit = imageLogos.find(([part]) => repo.includes(part))
    if (hit) return hit[1]
  }
  return undefined
}

export function appIconUrl(a: Pick<S['App'], 'id' | 'custom' | 'catalogId' | 'hasIcon' | 'containers'>): string | undefined {
  if (!a.custom && a.catalogId) return `/api/v1/apps/catalog/${enc(a.catalogId)}/icon`
  if (a.hasIcon) return `/api/v1/apps/${enc(a.id)}/icon`
  const logo = catalogLogoFor(a.containers.map((c) => c.image))
  return logo ? `/api/v1/apps/catalog/${enc(logo)}/icon` : undefined
}
