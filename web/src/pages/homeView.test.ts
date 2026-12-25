import { existsSync } from 'node:fs'
import { expect, it } from 'vitest'
import { featureNote, foundText, groupsOf, sizeText, storageText, tokenCommand, type HomeFeature } from './homeView'

const feature = (id: string, group: string, needs?: string): HomeFeature => ({ id, group, name: id, help: 'Runs containers.', on: true, needs })

it('puts features under their headings, in order', () => {
  const groups = groupsOf([feature('a', 'Apps'), feature('b', 'Apps'), feature('c', 'Work')])
  expect(groups.map((g) => [g.name, g.features.map((f) => f.id)])).toEqual([
    ['Apps', ['a', 'b']],
    ['Work', ['c']],
  ])
})

it('says what a feature waits for', () => {
  expect(featureNote(feature('a', 'Apps'))).toBe('Runs containers.')
  expect(featureNote(feature('a', 'Apps', 'a graphics card in your server'))).toBe('Runs containers. Waits for a graphics card in your server.')
})

it('names storages by what they are and what is free', () => {
  expect(storageText({ name: 'local-zfs', kind: 'zfspool', fits: true, free_bytes: 1.24e12, size_bytes: 2e12 })).toBe('local-zfs (ZFS, 1.2 TB free)')
  expect(storageText({ name: 'local', kind: 'dir', fits: false, free_bytes: 5e10, size_bytes: 1e11 })).toBe('local (folder, cannot hold save points)')
  expect(sizeText(512e9)).toBe('512 GB')
})

it('names the server that answered', () => {
  expect(foundText({ address: 'https://pve:8006', version: '9.3.1', nodes: ['pve', 'pve2'] })).toBe('Proxmox 9.3.1 on pve and pve2')
})

it('names a script that is there', () => {
  const path = tokenCommand.match(/iglu-code\/main\/(\S+)/)?.[1]
  expect(existsSync(`../${path}`)).toBe(true)
})
