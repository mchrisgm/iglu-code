import { isValidElement, type ReactElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it, vi } from 'vitest'
import { DataSourceForm } from './DataSources'
import { bodyOf, draftOf, type DataSourceDraft } from './dataSourceView'

vi.mock('./useLoad', () => ({ useLoad: () => ({ status: 'ready', data: [{ id: 'g1', name: 'Research' }], retry: () => {} }) }))

type Props = { label?: string; value?: string; children?: ReactNode; onChange?: (e: { target: { value: string } }) => void }

const find = (node: ReactNode, label: string): ReactElement<Props> | undefined => {
  if (Array.isArray(node)) return node.map((n: ReactNode) => find(n, label)).find(Boolean)
  if (!isValidElement<Props>(node)) return undefined
  return node.props.label === label ? node : find(node.props.children, label)
}

// There is no DOM here: render the form once on the server and fire the
// select's change from its element.
const form = (draft: DataSourceDraft, edit: (d: DataSourceDraft) => void = () => {}) => {
  let tree: ReactNode
  const Probe = () => (tree = DataSourceForm({ draft, isNew: false, edit, failed: () => undefined, slugTouched: true, touchSlug: () => {} }))
  const html = renderToStaticMarkup(<Probe />)
  return { html, side: find(tree, 'Barrier side')! }
}

const me = { id: 'u1', name: 'Carol Clark' }

it('chooses the barrier side from the groups and saves the group’s id', () => {
  let saved: DataSourceDraft | undefined
  const { side } = form(draftOf(undefined, me), (d) => (saved = d))
  const options = renderToStaticMarkup(side)
  expect(options).toContain('<select')
  expect(options).toContain('<option value="" selected="">No side</option>')
  expect(options).toContain('<option value="g1">Research</option>')
  side.props.onChange!({ target: { value: 'g1' } })
  expect(bodyOf(saved!).barrier_side).toBe('g1')
})

it('shows an old free-text side as what it is', () => {
  const { side } = form({ ...draftOf(undefined, me), barrier_side: 'public' })
  expect(renderToStaticMarkup(side)).toContain('<option value="public" selected="">public (not a group, so no side)</option>')
})
