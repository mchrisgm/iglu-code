import type { Page } from '@playwright/test'
import { expect, overflow, scan, settled, signInAs, test } from './helpers'

const shot = async (page: Page, name: string, project: string, fullPage = true) => {
  if (process.env.IGLU_SCREENSHOTS === '1') await page.screenshot({ path: `../docs/screenshots/${name}-${project}.png`, fullPage })
}

const tidy = async (page: Page) => {
  await settled(page)
  expect((await scan(page)).violations).toEqual([])
  expect(await overflow(page)).toBe(0)
}

/** Making an Azure DevOps repository needs Alice's consent to the push app. */
const allowPushing = async (page: Page) => {
  await page.goto('/profile')
  const ado = page.locator('[data-tour="profile-ado-push"]')
  const allow = ado.getByRole('button', { name: /^(Allow pushing|Link again)$/ })
  await expect(allow.or(ado.getByRole('button', { name: 'Stop pushing' })).first()).toBeVisible()
  if (await allow.isVisible()) {
    await allow.click()
    // Iglu's own menu links to her name too, until the sign-in page is there.
    await expect(page.getByRole('heading', { name: 'Choose who to sign in as' })).toBeVisible()
    await page.getByRole('link', { name: 'Alice Adams' }).click()
  }
  await expect(ado).toContainText('Pushing allowed since')
}

test('a developer makes a project with a new repository from a starter', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Risk ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await allowPushing(page)
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Projects' }).click()
  await expect(page.getByRole('heading', { name: 'Projects', level: 1 })).toBeVisible()
  await page.getByRole('link', { name: 'New project' }).click()

  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('textbox', { name: 'Description' }).fill('Credit risk models for the desk.')
  // Alice signs in with Microsoft, which also reaches Azure DevOps.
  await page.getByRole('combobox', { name: 'Where' }).selectOption({ label: 'Quant Research (ADO: firm / QuantResearch)' })
  // The mock policy's first rule is the group's: Developers, then the project's name.
  await expect(page.getByText(/Repository name: developers-risk-/)).toBeVisible()
  // A rule people may edit checks the change as they type it.
  await page.getByRole('combobox', { name: 'Naming rule' }).selectOption({ label: 'Personal repositories' })
  await page.getByRole('textbox', { name: 'Repository name' }).fill('Not Allowed')
  await expect(page.getByRole('alert')).toContainText('Use lower case only.')
  await page.getByRole('combobox', { name: 'Naming rule' }).selectOption({ label: 'Team repositories' })
  await expect(page.getByText(/Repository name: developers-risk-/)).toBeVisible()
  await page.getByRole('combobox', { name: 'Starter' }).selectOption({ label: 'Python package' })
  await tidy(page)
  await shot(page, 'project-new', project)
  await page.getByRole('button', { name: 'Create project and repository' }).click()

  // The project page: the repository made at the provider, the starter waiting for the first igloo.
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  const setup = page.getByRole('region', { name: 'New repository' })
  await expect(setup).toContainText('on Azure DevOps')
  await expect(page.getByRole('list', { name: 'Repositories of this project' })).toContainText('developers-risk-')
  // Collaborators are found by name, without the admin list of people.
  const members = page.getByRole('region', { name: 'Collaborators' })
  await members.getByRole('searchbox', { name: 'Find a person' }).fill('caro')
  await members.getByRole('combobox', { name: 'Add a collaborator' }).selectOption({ label: 'Carol Clark' })
  await members.getByRole('button', { name: 'Add collaborator' }).click()
  await expect(page.getByRole('list', { name: 'Collaborators' })).toContainText('Carol Clark')
  await tidy(page)
  await shot(page, 'project-page', project)

  // "New igloo for this project" carries the project and clones its repository.
  await page.getByRole('button', { name: 'New igloo for this project' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText(`For the project ${name}.`)).toBeVisible()
  await expect(dialog.getByRole('combobox', { name: 'Repository' })).toHaveValue(/developers-risk-/)
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  const discard = page.getByRole('button', { name: 'Discard' })
  if (await discard.isVisible()) await discard.click()

  await page.getByRole('link', { name: 'All projects' }).click()
  await expect(page.getByRole('list', { name: 'Projects' })).toContainText(name)

  // Archiving frees the place: the mock policy allows five open projects.
  await page.getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Archive project' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Archive project' }).click()
  await expect(page.getByText(/^Archived [A-Z][a-z]{2} /)).toBeVisible()
  await expect(page.getByRole('button', { name: 'New igloo for this project' })).toHaveCount(0)
})

test('a project is edited, gets another repository and changes hands', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Ledger ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await allowPushing(page)
  const id = await page.evaluate(
    (name) =>
      fetch('/api/projects', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: `${name} draft` }) })
        .then((r) => r.json())
        .then((p: { id: string }) => p.id),
    name,
  )
  await page.goto(`/projects/${id}`)

  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  const edit = page.getByRole('dialog', { name: 'Edit project' })
  await edit.getByRole('textbox', { name: 'Name' }).fill(name)
  await edit.getByRole('textbox', { name: 'Description' }).fill('Month-end ledger checks.')
  await edit.getByRole('combobox', { name: 'Group' }).selectOption({ label: 'Developers' })
  await tidy(page)
  await shot(page, 'project-edit', project, false)
  await edit.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByRole('main')).toContainText('Month-end ledger checks.')

  // A new repository, named by the group's rule and checked as when a project is made.
  await page.getByRole('button', { name: 'New repository' }).click()
  const repo = page.getByRole('dialog', { name: `New repository for ${name}` })
  await repo.getByRole('combobox', { name: 'Where' }).selectOption({ label: 'Quant Research (ADO: firm / QuantResearch)' })
  await expect(repo.getByText(/Repository name: developers-ledger-/)).toBeVisible()
  await tidy(page)
  await shot(page, 'project-new-repository', project, false)
  await repo.getByRole('button', { name: 'Create repository' }).click()
  await expect(repo).toHaveCount(0)
  await expect(page.getByRole('list', { name: 'Repositories of this project' })).toContainText('developers-ledger-')

  // Someone who manages projects finds it among everyone's and gives it to Kim, who has signed in before.
  await signInAs(page, 'Microsoft', 'Kim Khan')
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/projects')
  await page.getByRole('checkbox', { name: 'Show everyone’s projects' }).check()
  await page.getByRole('list', { name: 'Projects' }).getByRole('link', { name }).click()
  await page.getByRole('button', { name: 'Change owner' }).click()
  const hand = page.getByRole('dialog', { name: `Change the owner of ${name}` })
  await hand.getByRole('searchbox', { name: 'Find a person' }).fill('kim')
  await hand.getByRole('combobox', { name: 'New owner' }).selectOption({ label: 'Kim Khan' })
  await tidy(page)
  await shot(page, 'project-change-owner', project, false)
  await hand.getByRole('button', { name: 'Change owner' }).click()
  await expect(page.getByRole('list', { name: 'Collaborators' })).toContainText('Alice Adams')
  await page.getByRole('button', { name: 'Archive project' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Archive project' }).click()
  await expect(page.getByText(/^Archived [A-Z][a-z]{2} /)).toBeVisible()
})

test('an admin writes a naming rule and checks it on an example', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Desk repos ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/naming-rules')
  await expect(page.getByRole('heading', { name: 'Naming rules', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'naming rules' })).toContainText('team-repos')

  await page.getByRole('link', { name: 'New naming rule' }).click()
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  await page.getByRole('textbox', { name: 'Template' }).fill('desk-{project|kebab|trunc:20}')
  await page.getByRole('textbox', { name: 'Reserved words' }).fill('admin, test')
  await expect(page.getByRole('region', { name: 'Example' })).toContainText('Gives desk-risk-model, which passes the rule.')
  await tidy(page)
  await shot(page, 'naming-rule-editor', project)
  await page.getByRole('button', { name: 'Create' }).click()

  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('desk-{project|kebab|trunc:20}')).toBeVisible()
  await expect(page.getByText('admin, test')).toBeVisible()

  // A rule no policy names can go.
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: 'Delete naming rule' }).click()
  await expect(page.getByRole('heading', { name: 'Naming rules', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'naming rules' })).not.toContainText(name)
})

test('an admin reads repository locations and starters', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/repo-locations')
  await expect(page.getByRole('list', { name: 'repository locations' })).toContainText('firm-github')
  await page.getByRole('link', { name: 'Azure DevOps (firm/QuantResearch)' }).or(page.getByRole('link', { name: /quant/i })).first().click()
  await expect(page.getByText('Azure DevOps project')).toBeVisible()
  await tidy(page)

  await page.getByRole('navigation', { name: 'Admin' }).getByRole('link', { name: 'Repository templates' }).click()
  const starters = page.getByRole('list', { name: 'repository templates' })
  await expect(starters).toContainText('Python package')
  await tidy(page)
  await shot(page, 'repo-templates', project)
  await page.getByRole('link', { name: 'New repository template' }).click()
  await expect(page.getByLabel('Starter files')).toBeVisible()
  await tidy(page)
})

test('an admin writes a branch protection profile and puts it on a location', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Desk main ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Carol Clark')
  await page.goto('/admin/branch-protection')
  await expect(page.getByRole('heading', { name: 'Branch protection profiles', level: 1 })).toBeVisible()
  await expect(page.getByRole('list', { name: 'branch protection profiles' })).toContainText('Pull requests with 1 approval')
  // The mock firm has set up its GitHub App's key and no identity for Azure DevOps.
  await expect(page.getByText('Iglu has no identity to protect branches with on Azure DevOps.')).toBeVisible()
  await tidy(page)
  await shot(page, 'branch-protection', project)

  await page.getByRole('link', { name: 'New branch protection profile' }).click()
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name)
  await page.getByRole('combobox', { name: 'Approvals needed' }).selectOption('2')
  await page.getByRole('textbox', { name: 'Checks that must pass' }).fill('checks\nbuild (linux, amd64)')
  await tidy(page)
  await shot(page, 'branch-protection-editor', project)
  // Without pull requests there is nobody to approve.
  await page.getByRole('checkbox', { name: 'Require pull requests' }).uncheck()
  await expect(page.getByRole('combobox', { name: 'Approvals needed' })).toHaveCount(0)
  await page.getByRole('checkbox', { name: 'Require pull requests' }).check()
  await page.getByRole('button', { name: 'Create' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
  await expect(page.getByText('checks, build (linux, amd64)')).toBeVisible()

  // A location for Azure DevOps warns while the profile cannot be put on there.
  await page.goto('/admin/repo-locations/new')
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(`Desk ${project} ${Date.now()}`)
  await page.getByRole('combobox', { name: 'Provider' }).selectOption('azure_devops')
  await page.getByRole('textbox', { name: 'Organisation' }).fill('firm')
  await page.getByRole('textbox', { name: 'Azure DevOps project' }).fill('Desk')
  await page.getByRole('combobox', { name: 'Branch protection' }).selectOption({ label: name })
  await expect(page.getByText('Iglu has no identity to protect branches with on Azure DevOps.')).toBeVisible()
  await tidy(page)
  await shot(page, 'repo-location-protection', project)
  await page.getByRole('button', { name: 'Create' }).click()
  await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible()

  // The profile stays while the location names it.
  await page.getByRole('link', { name: /^desk-main-/ }).click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: 'Delete branch protection profile' }).click()
  await expect(page.getByRole('alert')).toContainText('A repository location uses this profile.')
  await page.goBack()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: 'Delete repository location' }).click()
  await expect(page.getByRole('heading', { name: 'Repository locations', level: 1 })).toBeVisible()
})

test('a project says when its branch could not be protected', async ({ page }, testInfo) => {
  const project = testInfo.project.name
  const name = `Open ${project} ${Date.now()}`
  await signInAs(page, 'Microsoft', 'Alice Adams')
  await allowPushing(page)
  await page.goto('/projects/new')
  await page.getByRole('textbox', { name: 'Name' }).fill(name)
  await page.getByRole('combobox', { name: 'Where' }).selectOption({ label: 'Quant Research (ADO: firm / QuantResearch)' })
  await expect(page.getByText(/Repository name: developers-open-/)).toBeVisible()
  await page.getByRole('button', { name: 'Create project and repository' }).click()
  await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()

  // With no starter to wait for, Iglu looks at the branch within seconds.
  const setup = page.getByRole('region', { name: 'New repository' })
  await expect(async () => {
    await page.reload()
    await expect(setup).toContainText('Branch protection was skipped: Iglu has no service identity for Azure DevOps.', { timeout: 2000 })
  }).toPass({ timeout: 45_000 })
  await tidy(page)
  await shot(page, 'project-unprotected', project)
  await expect(page.getByRole('list', { name: 'Latest changes' })).toContainText('Left the default branch unprotected')
  await setup.getByRole('button', { name: 'Retry' }).click()
  await expect(setup.getByRole('alert')).toContainText('An admin can set one up.')

  await page.getByRole('button', { name: 'Archive project' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Archive project' }).click()
  await expect(page.getByText(/^Archived [A-Z][a-z]{2} /)).toBeVisible()
})
