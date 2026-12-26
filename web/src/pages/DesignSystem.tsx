import { useState } from 'react'
import './shell.css'
import './DesignSystem.css'
import { Button, Card, Checkbox, Dialog, EmptyState, ErrorState, Logo, Select, Skeleton, StatusBadge, Switch, TextField } from '../components'

const swatches = [
  ['Page', '--color-bg-page'],
  ['Surface', '--color-bg-surface'],
  ['Subtle', '--color-bg-subtle'],
  ['Navy', '--color-bg-inverse'],
  ['Ice', '--color-brand'],
  ['Admin bar', '--color-admin-bar'],
  ['Running', '--color-running-mark'],
  ['Danger', '--color-danger-solid'],
] as const

const sizes = [
  ['2xl', '--text-2xl', 'Page title'],
  ['xl', '--text-xl', 'Section title'],
  ['lg', '--text-lg', 'Card title'],
  ['md', '--text-md', 'Body text and controls'],
  ['sm', '--text-sm', 'Labels and help text'],
  ['xs', '--text-xs', 'Badges'],
] as const

/** The design system reference, at /design-system. */
export function DesignSystem() {
  const [dialogOpen, setDialogOpen] = useState(false)
  const [name, setName] = useState('Quarterly risk model')
  const nameError = name.trim() === '' ? 'Enter a name so you can find this igloo later.' : undefined

  return (
    <>
      <header className="topbar">
        <Logo />
        <span className="topbar__name">Iglu</span>
      </header>

      <main className="page">
        <h1>Design system</h1>
        <p className="text-secondary">
          The tokens and components every Iglu screen is built from. Screens use these and nothing else, so a change here reaches the whole product.
        </p>

        <section aria-labelledby="colour">
          <h2 id="colour">Colour</h2>
          <p className="text-secondary">
            Navy and ice carry the identity. Ember is the only warm colour and always means running. Red is kept for danger, production and alerts.
          </p>
          <ul className="swatches">
            {swatches.map(([label, token]) => (
              <li key={token}>
                <span className="swatch" style={{ background: `var(${token})` }} />
                {label}
                <code className="text-secondary">{token}</code>
              </li>
            ))}
          </ul>
        </section>

        <section aria-labelledby="type">
          <h2 id="type">Type</h2>
          <ul className="scale">
            {sizes.map(([label, token, use]) => (
              <li key={token}>
                <code className="text-secondary">{label}</code>
                <span style={{ fontSize: `var(${token})` }}>{use}</span>
              </li>
            ))}
          </ul>
        </section>

        <section aria-labelledby="buttons">
          <h2 id="buttons">Buttons</h2>
          <p className="text-secondary">One primary action per view. The rest stay quiet.</p>
          <div className="row">
            <Button variant="primary" data-tour="new-igloo-button" onClick={() => setDialogOpen(true)}>
              New igloo
            </Button>
            <Button>Save points</Button>
            <Button variant="ghost">Share</Button>
            <Button variant="danger">Delete</Button>
            <Button loading>Starting</Button>
            <Button disabled>Unavailable</Button>
          </div>
        </section>

        <section aria-labelledby="status">
          <h2 id="status">Status</h2>
          <p className="text-secondary">A status is always an icon and a word, never colour on its own.</p>
          <div className="row">
            <StatusBadge tone="running">Running</StatusBadge>
            <StatusBadge tone="neutral">Stopped</StatusBadge>
            <StatusBadge tone="info">Queued, position 2</StatusBadge>
            <StatusBadge tone="danger">Quarantined</StatusBadge>
          </div>
        </section>

        <section aria-labelledby="card">
          <h2 id="card">Card</h2>
          <Card className="sample" title="risk-model-q3" aside={<StatusBadge tone="running">Running</StatusBadge>}>
            <p className="text-secondary">Python 3.13 template, 4 CPU, 16 GB. Stops after 2 h idle.</p>
            <div className="row">
              <Button variant="primary">Open</Button>
              <Button>Stop</Button>
              <Button>Finish</Button>
            </div>
          </Card>
        </section>

        <section aria-labelledby="field">
          <h2 id="field">Text field</h2>
          <div className="sample">
            <TextField
              label="Igloo name"
              help="Shown on your dashboard. You can change it later."
              error={nameError}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </div>
        </section>

        <section aria-labelledby="select">
          <h2 id="select">Select</h2>
          <div className="sample">
            <Select label="Size" help="You can change it while the igloo is stopped." defaultValue="m">
              <option value="s">Small: 2 CPU, 4 GB</option>
              <option value="m">Medium: 4 CPU, 8 GB</option>
            </Select>
          </div>
        </section>

        <section aria-labelledby="checkbox">
          <h2 id="checkbox">Checkbox</h2>
          <div className="sample">
            <Checkbox label="Stop after 2 h idle" note="Saves cost. Your work is kept." defaultChecked />
            <Checkbox label="Use a GPU" note="Your group’s policy does not include GPUs." disabled />
          </div>
        </section>

        <section aria-labelledby="switch">
          <h2 id="switch">Switch</h2>
          <p className="text-secondary">For what is on or off by itself, in a list. A choice in a form is a checkbox.</p>
          <div className="sample">
            <Switch label="Docker" note="Run containers inside an igloo." defaultChecked />
            <Switch label="Graphics cards" note="Waits for a graphics card in your server." />
          </div>
        </section>

        <section aria-labelledby="states">
          <h2 id="states">Loading, empty and error</h2>
          <p className="text-secondary">Every screen ships all three.</p>
          <div className="states">
            <Skeleton label="Loading igloos" />
            <EmptyState title="No igloos yet" action={<Button onClick={() => setDialogOpen(true)}>Create your first igloo</Button>}>
              An igloo is your own workspace with the tools and data you are allowed to use.
            </EmptyState>
            <ErrorState title="Could not load your igloos" onRetry={() => undefined}>
              The server did not answer. Your igloos are not affected.
            </ErrorState>
          </div>
        </section>
      </main>

      <Dialog
        open={dialogOpen}
        onClose={() => setDialogOpen(false)}
        title="Delete risk-model-q3?"
        footer={
          <>
            <Button onClick={() => setDialogOpen(false)}>Keep it</Button>
            <Button variant="danger" onClick={() => setDialogOpen(false)}>
              Delete igloo
            </Button>
          </>
        }
      >
        <p>Unsaved work in this igloo will be lost. Save points you already made are kept for 30 days.</p>
      </Dialog>
    </>
  )
}
