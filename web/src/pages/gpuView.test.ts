import { describe, expect, it } from 'vitest'
import { askedGPU, askedText, askFor, fits, type GPUOffer, heldText, noGPU, offerText, withFittingGPU } from './gpuView'

const offer = (o: Partial<GPUOffer>): GPUOffer => ({ mode: 'shared', model: 'Tesla T4', driver: '580.1', memory_mb: 4096, free: 3, total: 4, most: 1, ...o })
const shared = offer({})
const slice = offer({ mode: 'mig', model: 'A100 3g.20gb', memory_mb: 19968, free: 1, total: 2, most: 2 })
const whole = offer({ mode: 'dedicated', model: 'Tesla V100', driver: '', memory_mb: 0, free: 0, total: 1 })
const container = { kind: 'lxc', gpu_driver: '580.1' } as const
const plain = { kind: 'lxc', gpu_driver: '' } as const
const machine = { kind: 'vm_linux', gpu_driver: '' } as const

describe('GPUs in the igloo dialog', () => {
  it('offers containers what their libraries work with, and virtual machines whole cards', () => {
    const all = [shared, slice, whole]
    expect(all.filter((o) => fits(o, container))).toEqual([shared, slice])
    expect(all.filter((o) => fits(o, plain))).toEqual([])
    expect(all.filter((o) => fits(o, { kind: 'lxc', gpu_driver: '570.9' }))).toEqual([])
    expect(all.filter((o) => fits(o, machine))).toEqual([whole])
    expect(all.filter((o) => fits(o, { kind: 'vm_windows', gpu_driver: '582.99' }))).toEqual([whole])
  })

  it('says what there is and how many are free', () => {
    expect([shared, slice, whole].map(offerText)).toEqual([
      'Tesla T4, shared, 4 GB (3 of 4 free)',
      'A100 3g.20gb, a slice, 20 GB (1 of 2 free)',
      'Tesla V100, whole card (0 of 1 free)',
    ])
  })

  it('reads its choice back from the settings', () => {
    expect(askedGPU({ ...noGPU })).toBeUndefined()
    expect(askedGPU({})).toBeUndefined()
    const settings = { 'igloos.cores': 2, ...askFor(slice, 2) }
    expect(askedGPU(settings)).toEqual({ mode: 'mig', model: 'A100 3g.20gb', count: 2 })
    expect(askedText(settings)).toBe('2 × A100 3g.20gb, a slice')
    expect(askedText(askFor(shared, 1))).toBe('Tesla T4, shared')
    // A group's default may name the use and leave the model open.
    expect(askedText({ 'gpu.mode': 'shared', 'gpu.models': [] })).toBe('shared')
  })

  it('counts who holds a card', () => {
    expect(heldText({ mode: 'shared', held: 1, places: 4 })).toBe('1 of 4 places in use')
    expect(heldText({ mode: 'mig', held: 2, places: 2 })).toBe('2 of 2 slices in use')
    expect(heldText({ mode: 'dedicated', held: 0, places: 1 })).toBe('Free')
  })

  it('drops a GPU that another template cannot use, and keeps one it can', () => {
    const settings = { 'igloos.cores': 2, ...askFor(shared, 1) }
    expect(withFittingGPU(settings, [shared, whole], container)).toBe(settings)
    expect(withFittingGPU(settings, [shared, whole], plain)).toEqual({ 'igloos.cores': 2, ...noGPU })
    expect(withFittingGPU(settings, [shared, whole], machine)).toEqual({ 'igloos.cores': 2, ...noGPU })
    expect(withFittingGPU(askFor(whole, 1), [], container)).toEqual(noGPU)
    const card = askFor(whole, 1)
    expect(withFittingGPU(card, [], { kind: 'vm_windows', gpu_driver: '' })).toBe(card)
    // One that is not offered any more stays, so that the person sees why it cannot be had.
    expect(withFittingGPU(settings, [], container)).toBe(settings)
    expect(withFittingGPU({ 'igloos.cores': 2 }, [], plain)).toEqual({ 'igloos.cores': 2 })
  })
})
