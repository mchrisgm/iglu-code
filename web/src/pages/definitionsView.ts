type Left = { name: string; message: string }
export type Made = { sites_not_hosted?: Left[]; jobs_not_added?: Left[] }

/** What a built igloo did not get from its definition, a sentence for each. */
export const leftOut = (made?: Made): string[] => [
  ...(made?.sites_not_hosted ?? []).map((s) => `The site ${s.name} was not hosted: ${s.message}`),
  ...(made?.jobs_not_added ?? []).map((j) => `The job ${j.name} was not added: ${j.message}`),
]
