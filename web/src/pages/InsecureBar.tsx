import './shell.css'

/** Said on every page while IGLU_ALLOW_INSECURE_DEV=1 switches safety checks off (spec §31). */
export function InsecureBar() {
  return (
    <p className="glassbar" role="alert" data-tour="insecure-bar">
      <strong>Insecure development mode</strong> Sign-ins and data can travel unprotected. Never use this Iglu with real people or data.
    </p>
  )
}
