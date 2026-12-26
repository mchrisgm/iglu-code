import { Link, useOutletContext } from 'react-router'
import type { Me } from '../api/client'

/** Whether Iglu is one person's, at home: there is nobody to share with, to ask or to report to (home spec §44.3). */
export const useAtHome = () => useOutletContext<Me | undefined>()?.home ?? false

/** Why something cannot be used at home: the owner switched its feature off (home spec §46.1). */
export const SwitchedOff = ({ feature }: { feature: string }) => (
  <>
    The {feature} feature is off. <Link to="/home-settings">Turn it on in Home settings</Link>.
  </>
)
