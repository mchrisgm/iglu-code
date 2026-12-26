import { ApiError } from '../api/client'
import type { components } from '../api/schema'

export type HomeSettings = components['schemas']['HomeSettings']
export type HomeBackup = components['schemas']['HomeBackup']
export type HomeFeature = components['schemas']['HomeFeature']
export type ProxmoxLook = components['schemas']['ProxmoxLook']
export type ProxmoxChoice = components['schemas']['ProxmoxChoice']
type FoundStorage = NonNullable<ProxmoxLook['storages']>[number]

/** What went wrong, in the server's words where it has some. */
export const said = (e: unknown) => (e instanceof ApiError && e.detail ? e.detail : 'Iglu did not answer. Check your connection and try again.')

/** The features under their headings, in the server's order. */
export function groupsOf(features: HomeFeature[]): { name: string; features: HomeFeature[] }[] {
  const out: { name: string; features: HomeFeature[] }[] = []
  for (const f of features) {
    const last = out.at(-1)
    if (last?.name === f.group) last.features.push(f)
    else out.push({ name: f.group, features: [f] })
  }
  return out
}

/** What a switch says below its name, with what the feature still waits for. */
export const featureNote = (f: HomeFeature): string => (f.needs ? `${f.help} Waits for ${f.needs}.` : f.help)

const kinds: Record<string, string> = { zfspool: 'ZFS', lvmthin: 'LVM-thin', rbd: 'Ceph', btrfs: 'Btrfs', dir: 'folder', lvm: 'LVM', nfs: 'NFS', cifs: 'SMB' }

/** "local-zfs (ZFS, 1.2 TB free)", as an option in the list of storages. */
export function storageText(s: FoundStorage): string {
  const kind = kinds[s.kind] ?? s.kind
  return `${s.name} (${s.fits ? `${kind}, ${sizeText(s.free_bytes)} free` : `${kind}, cannot hold save points`})`
}

/** Sizes as disks are sold: powers of a thousand. */
export function sizeText(bytes: number): string {
  const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB']
  let n = bytes
  let i = 0
  for (; n >= 1000 && i < units.length - 1; i++) n /= 1000
  return `${n.toLocaleString('en-GB', { maximumFractionDigits: n < 10 ? 1 : 0 })} ${units[i]}`
}

/** "Proxmox 9.3 on pve and pve2", once a server answered. */
export function foundText(found: ProxmoxLook): string {
  const nodes = found.nodes ?? []
  const names = new Intl.ListFormat('en-GB').format(nodes)
  return `Proxmox ${found.version ?? ''}${names && ` on ${names}`}`
}

/** What makes the user, the role and the token for Iglu, on the Proxmox server itself. */
export const tokenCommand = 'curl -fsSL https://raw.githubusercontent.com/mchrisgm/iglu-code/main/scripts/create-proxmox-role.sh | sh -s -- iglu local-zfs'

type Page = { name: string; to: string; home?: [group: string, about: string] }

/** The rest of the settings under their headings, for the Advanced page. */
export const advancedGroups = (pages: Page[]) =>
  ['Igloos', 'Work', 'Network', 'Server', 'Records'].map((name) => ({
    name,
    pages: pages.flatMap((p) => (p.home?.[0] === name ? [{ name: p.name, to: p.to, about: p.home[1] }] : [])),
  }))
