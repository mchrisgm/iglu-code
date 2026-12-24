# Pull request igloos

A reviewer can open a pull request in a small igloo of its own, run it, and leave the cleaning up to
Iglu: once the pull request is merged or closed, the igloo is saved and stopped, and a day later it is
deleted.

What people see is in the [user guide](../user-guide.md#pull-requests).

## Turn it on

In the policy of the people who may review this way, set:

| Setting | What it does |
|---|---|
| **Pull request igloos** (`source.pr_environments`) | Lets them open pull requests in igloos |
| **Pull request igloos per person** (`igloos.max_pr_igloos`) | How many, on top of their other igloos. They still count toward **Running igloos per person** |
| **Size of pull request igloos** (`defaults.pr_size`) | The size the dialog starts from, where that is smaller than their usual one: 2 cores and 4 GB of memory unless you change it |

People can only open pull requests of repositories they may clone. Iglu asks the provider as the
person, so they see what they would see there.

**GitHub:** give the [GitHub App](sign-in-github.md#1-register-the-github-app) **Pull requests: Read-only**.
For the state of the checks it also needs **Checks: Read-only** and **Commit statuses: Read-only**;
without them the list leaves the checks out. **Azure DevOps** needs nothing more than cloning does.

## Pull requests from forks

A pull request can come from another repository. Its author may have no access to yours, and may be
outside your firm, and their code runs in the reviewer's igloo with what that igloo can reach. So
these are listed and cannot be opened, until you turn on **Open pull requests from forks**
(`source.allow_fork_prs`) in **Admin → Settings**.

Even then Iglu never uses a fork's `.iglu.yml` or runs its [setup steps](repo-setup.md).

## When a pull request closes

Iglu looks at the pull request of every such igloo every 10 minutes. When it was merged or closed:

1. The igloo is saved and stopped, and its owner gets a notice.
2. After **Delete a closed pull request's igloos after** (`source.pr_igloo_grace_hours`, 24 hours) it is
   deleted, with its save points and backups.

It is not deleted while any of these hold:

- Its owner chose **Keep**. It is then a normal igloo and counts as one, so they need room under
  **Igloos per person**.
- It holds work that is on no remote: changed files, unpushed commits on any branch, or stashes. The
  owner is told, and can delete it themselves.
- Iglu cannot tell whether it does, for example because the igloo did not answer when it last stopped.
- It is on [legal hold](operations.md) or quarantined.

If the pull request is opened again in time, nothing is deleted. The owner may also start the igloo
again after Iglu stopped it; Iglu does not stop it a second time.

When a person loses access to the repository, Iglu can no longer look the pull request up as them.
It then leaves the igloo alone unless it already knew that the pull request had closed.

## Webhooks

With a webhook Iglu hears of a change at once. It is optional, and the provider has to be able to
reach Iglu's address.

An event only makes Iglu look that pull request up. Nothing else it says is used, so a forged or
repeated one cannot stop or delete an igloo by itself. Each webhook is off until it has a secret, and
answers `404` till then.

First make a long random secret and store it in the [secrets store](secrets.md). Iglu reads a
changed secret within a minute.

**GitHub.** Enter the secret's name in **Admin → Settings** as **GitHub webhook secret**
(`source.github_webhook_secret_ref`). Then, on the organisation, the repository or the GitHub App,
[add a webhook](https://docs.github.com/en/webhooks/using-webhooks/creating-webhooks):

| Choice | Value |
|---|---|
| Payload URL | `https://<your Iglu address>/webhooks/github` |
| Content type | `application/json` |
| Secret | The secret itself |
| Events | **Pull requests** only |

**Azure DevOps.** Enter the secret's name as **Azure DevOps webhook password**
(`source.ado_webhook_secret_ref`). Then, in the project's **Service hooks**,
[add a Web Hooks subscription](https://learn.microsoft.com/en-us/azure/devops/service-hooks/services/webhooks)
for each of **Pull request updated** and **Pull request merge attempted**:

| Choice | Value |
|---|---|
| URL | `https://<your Iglu address>/webhooks/ado` |
| Basic authentication username | `iglu` |
| Basic authentication password | The secret itself |

Iglu answers `202` to an event it took, `401` when the secret is wrong, and `503` when it cannot read the
secret from the secrets store.

## In the audit log

The [audit log](audit.md) records opening one (`igloo.create`, with the pull request), each update
(`igloo.pr_update`, and whether work was discarded), Iglu's own stop and deletion (`igloo.park` and
`igloo.delete`, by "Iglu (pull request igloos)") and **Keep** (`igloo.pr_keep`).
