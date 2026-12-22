# Git credentials in igloos

Igloos hold no long-lived git secrets (spec §10). When git in an igloo needs to
reach a repository, its credential helper asks Iglu, and Iglu answers with a token
that acts as the igloo's owner, for that one request.

## Inside the igloo

The template sets git's credential helper to `git-credential-iglu` for
`https://github.com` and `https://dev.azure.com` only, in `/etc/gitconfig`, with
`credential.useHttpPath` so git names the repository it wants. The helper asks the
Iglu agent on `/run/iglu/git.sock` (root and the `dev` group only). The agent adds
the igloo's token, which only root can read, and asks Iglu. So `git clone`, `fetch`
and `push` just work, and nothing a user or a program in the igloo can read would
let them reach a repository later.

When Iglu refuses, git shows the reason (for example `iglu: firm/secret is not a
repository you may use.`) and stops, rather than asking for a password.

## What Iglu checks

The helper calls `POST /internal/git-credential` on the internal listener with the
igloo's own token, and the request must come from the igloo's address. Iglu then
gives a credential only when all of these hold:

- The igloo is running. A quarantined, stopped or still-configuring igloo gets
  nothing.
- Its owner is active, not suspended.
- The address is an https repository at `github.com` or `dev.azure.com`.
- The owner may clone that repository: it is from an entitled provider and an
  allowed organisation, it matches `source.repo_allow_patterns`, and the provider
  lets the owner see it.

For Azure DevOps, the credential can push only when the owner's `source.git_push`
allows it, Azure DevOps lets them push (Iglu cannot ask in advance), and they have linked the push app on their
Profile page (see [Microsoft sign-in](sign-in-microsoft.md)); otherwise it can only
read, so fetching works and a push fails at Azure DevOps. Taking `source.git_push`
away stops the broker handing out the push token at once; the person can also unlink
it themselves. For GitHub,
Iglu hands out the owner's own GitHub token, which GitHub cannot limit to reading:
it can push wherever GitHub lets the owner push, whatever `source.git_push` says
(D-169, 5b). Use GitHub's branch protection and repository permissions to control
pushes there.

git is told each credential ends within 60 minutes, so it asks again after that.
Each igloo gets at most 60 credentials an hour; after that, git operations fail with
a message saying to try again later.

## Audit

Every credential issued, and every refusal with its reason, is audited as
`igloo.git_credential`, naming the owner, the igloo, the provider and the repository.
Tokens are never logged or stored.
