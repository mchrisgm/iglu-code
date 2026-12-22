/** One provider's repositories, searched by name (spec §29 Repos). */
export function filterRepos<T extends { provider: string; full_name: string; can_push: boolean }>(repos: T[], provider: string, q: string, pushOnly: boolean): T[] {
  const want = q.trim().toLowerCase()
  return repos.filter((r) => r.provider === provider && r.full_name.toLowerCase().includes(want) && (!pushOnly || r.can_push))
}
