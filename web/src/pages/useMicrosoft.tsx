import { Link, useOutletContext } from 'react-router'
import type { Me } from '../api/client'

/** Whether Microsoft sign-in is set up here, which Azure DevOps and Entra tokens need (extension spec §38). */
export const useMicrosoft = () => useOutletContext<Me | undefined>()?.microsoft !== false

/** The one line that tells an admin why there is no Azure DevOps here, and what is missing. */
export function NoAzureDevOps() {
  if (useMicrosoft()) return null
  return (
    <p className="notice" data-tour="no-azure-devops">
      Azure DevOps is off, because it needs Microsoft sign-in. To turn it on, set the Microsoft tenant ID and application ID in{' '}
      <Link to="/admin/settings/identity_sessions">Identity &amp; sessions</Link> and <code>IGLU_ENTRA_CLIENT_SECRET</code> in the environment, then restart Iglu.
    </p>
  )
}
