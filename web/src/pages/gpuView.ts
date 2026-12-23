import type { components } from '../api/schema'
import type { WorkspaceKind } from './iglooView'

/** A kind of GPU the person may ask for, with how many are free (spec §12.17). */
export type GPUOffer = components['schemas']['GpuOffer']
export type GPU = components['schemas']['Gpu']
type Settings = Record<string, unknown>
type Fitting = { kind: WorkspaceKind; gpu_driver: string }

export const noGPU: Settings = { 'gpu.mode': 'none', 'gpu.models': [], 'gpu.max_per_igloo': 0 }

/** The three settings that ask for GPUs of one kind; the dialog has one control for them. */
export const askFor = (o: Pick<GPUOffer, 'mode' | 'model'>, count: number): Settings => ({ 'gpu.mode': o.mode, 'gpu.models': [o.model], 'gpu.max_per_igloo': count })

/** What the settings ask for; nothing without a GPU. */
export function askedGPU(settings: Settings): { mode: GPUOffer['mode']; model: string; count: number } | undefined {
  const mode = settings['gpu.mode'] as 'none' | GPUOffer['mode'] | undefined
  if (!mode || mode === 'none') return undefined
  const models = settings['gpu.models']
  return { mode, model: Array.isArray(models) ? String(models[0] ?? '') : '', count: Number(settings['gpu.max_per_igloo']) || 1 }
}

export const offerKey = (o: Pick<GPUOffer, 'mode' | 'model'>) => `${o.mode} ${o.model}`

/** Whether an igloo from this template can have it: a container needs the libraries of the node's driver, a whole card needs a Linux virtual machine. */
export const fits = (o: GPUOffer, t: Fitting) => (o.mode === 'dedicated' ? t.kind === 'vm_linux' : t.kind === 'lxc' && o.driver === t.gpu_driver)

/** The settings without a GPU that an igloo from this template cannot have. */
export function withFittingGPU(settings: Settings, offers: GPUOffer[], t: Fitting): Settings {
  const asked = askedGPU(settings)
  if (!asked) return settings
  const known = offers.filter((o) => offerKey(o) === offerKey(asked))
  const ok = known.length ? known.some((o) => fits(o, t)) : t.kind === (asked.mode === 'dedicated' ? 'vm_linux' : 'lxc')
  return ok ? settings : { ...settings, ...noGPU }
}

const howOffered = { shared: 'shared', mig: 'a slice', dedicated: 'whole card' }

/** "Tesla T4, shared, 4 GB" */
export const gpuText = (o: Pick<GPUOffer, 'mode' | 'model'> & { memory_mb?: number }) =>
  `${o.model}, ${howOffered[o.mode]}${o.memory_mb ? `, ${Math.round(o.memory_mb / 1024)} GB` : ''}`

/** An offer with how many are free now: "Tesla T4, shared, 4 GB (3 of 4 free)". */
export const offerText = (o: GPUOffer) => `${gpuText(o)} (${o.free} of ${o.total} free)`

/** What the settings ask for, as the summary says it: "2 × Tesla T4, shared". */
export function askedText(settings: Settings): string {
  const asked = askedGPU(settings)
  if (!asked) return ''
  return `${asked.count > 1 ? `${asked.count} × ` : ''}${asked.model ? gpuText(asked) : howOffered[asked.mode]}`
}

/** What an admin uses a card for. */
export const useText = { off: 'Not used', shared: 'Shared by containers', mig: 'Split into slices', dedicated: 'Whole, for virtual machines' }

export const gpuState = { ready: { tone: 'success', label: 'Ready' }, not_ready: { tone: 'info', label: 'Not ready' }, missing: { tone: 'danger', label: 'Missing' } } as const

/** "1 of 4 places in use" */
export const heldText = (g: Pick<GPU, 'mode' | 'held' | 'places'>) => {
  const what = g.mode === 'mig' ? 'slices' : 'places'
  return g.mode === 'dedicated' ? (g.held ? 'In use' : 'Free') : `${g.held} of ${g.places} ${what} in use`
}
