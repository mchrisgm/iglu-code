import { getJSON, type Group, type Me } from '../api/client'
import type { GroupNames } from './assignmentView'
import { useLoad } from './useLoad'

/**
 * The Iglu groups the signed-in person may see, for naming groups on the
 * roles pages. Without groups.read, or while loading or after a failure,
 * there are none and the pages fall back to counting.
 */
export function useGroups(me: Me): { groups?: Group[]; names: GroupNames } {
  const canRead = me.permissions.includes('groups.read')
  const loaded = useLoad(() => (canRead ? getJSON<{ groups: Group[] }>('/api/admin/groups') : Promise.resolve({ groups: [] })))
  const groups = loaded.status === 'ready' ? loaded.data.groups : undefined
  return { groups, names: new Map((groups ?? []).map((g) => [g.id, g.name])) }
}
