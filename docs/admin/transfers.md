# Handing over igloos

This guide is about **Transfer**: an igloo gets another owner, for example when someone changes team or
leaves. To give someone a look at files without giving the igloo away,
[share it](sharing.md) instead. To keep a copy, or to give the work to someone who is not here yet,
[export it](exports.md).

## Who may

The owner's policies say, in **Transfer igloos** (`features.transfer`):

| Level | What it means for the owner |
|---|---|
| `off` (the default) or `admin_only` | They cannot offer the igloo themselves |
| `approval` | They can offer it to someone |

People with `igloos.transfer_any` (the `admin` role) can always offer someone's igloo, whatever the policies
say. They give a reason and need a sign-in from the last few minutes. The owner and the recipient read the
reason.

Either way the igloo goes to someone only when **the recipient accepts**. It then counts against their limits
and its files are theirs to look after. They have 7 days. An igloo has one open offer at a time. Whoever
made the offer can withdraw it, and so can an admin.

To transfer someone's igloo, open **Admin → Live**, choose the igloo and then **Transfer**.

![An admin offers someone's igloo](../screenshots/transfer-admin-desktop.png)

## What Iglu checks

Iglu checks when the offer is made and again when it is accepted, and shows both sides the same list:

- **The owner** may still transfer igloos, when the offer is theirs. An admin's offer stands.
- **The recipient** is active and has room: their number of igloos, their team's pooled limits, and a disk no
  larger than they may have, because a disk cannot be made smaller. They must be allowed the igloo's template.
- **Information barriers.** An igloo never crosses one between its owner and the recipient, also when an
  admin who may reach both makes the offer. The attempt is recorded as `barrier.blocked`.
- **Repositories** that Iglu cloned into the igloo, each with whether the recipient can use it with their
  own account. **Not known** means that they have not connected GitHub or Azure DevOps, or that it did not
  answer. Iglu does not know about a repository someone cloned by hand.
- **Settings** the recipient may not have as they are. They are cut back to what the recipient may have.
- **Data sources** that are detached. The recipient reads only the names of those they could find in the
  catalogue, and how many more there are.

Someone without access to a repository keeps its files and cannot fetch or push, because Iglu gives out Git
credentials only for the owner's own access. If even the files must not reach them, turn on
**Transfer needs repository access** (`igloos.transfer_requires_repo_access`, or
`TRANSFER_REQUIRES_REPO_ACCESS=true` at the first start). A repository that is not known then counts as one
without access.

## What happens on acceptance

1. Iglu cancels the igloo's jobs, stops it and saves it. An igloo in the archive needs neither.
2. In one step it gets its new owner, billing group and settings. Its agent's token is revoked, its data
   sources are detached and its jobs are deleted. Its shares end, and so does support access to it. The previous
   owner's download requests for it end, and so do their sessions in it. Its timeline stays, without what it says of
   the previous owner: their editor settings and dotfiles, alerts about them, and what setup steps printed.
3. Its sites are taken offline.

The previous owner has no access from step 2 on. The igloo stays stopped until the new owner starts it.

If the recipient has an igloo of the same name, the igloo gets a number, such as `risk-model-2`. An igloo for a
pull request becomes an ordinary one. The project it was in is kept only when the recipient is in that
project too.

If something fails before or during step 2, the igloo stays with its owner, with its sites, and the offer stays open.
So it does when an admin puts the igloo on legal hold or cuts it off from the network meanwhile. The recipient gets a
notice that says what went wrong and can accept again.

## What stays on the disk

Everything on the disk goes along, the home folder and the save points included. Iglu removes what it put
there: secrets, data credentials and Git credentials exist only while an igloo runs, and the new owner's
replace them. Iglu cannot know what else someone keeps there, such as keys they made themselves or a password
in a notebook. Both dialogs say so, and the owner's lists work that is not pushed yet.

A [virtual machine](vm-igloos.md) may have save points with running programs. Their memory holds the previous
owner's secrets and sign-ins, so Iglu deletes those save points before step 2 and takes one of the files alone.
Both dialogs say how many there are. They stay deleted if the igloo is not handed over after all.

## What cannot be transferred

A practice igloo, one in quarantine, one on [legal hold](operations.md), one with jobs whose owner has another
igloo on legal hold (their history would go), one cut off from the network by an emergency stop, one that is
busy, and one that another igloo is waiting to be copied from.

## Records

`igloo.transfer_offer`, `igloo.transfer_decline`, `igloo.transfer_withdraw` and `igloo.transfer_expire` are about
the offer. On acceptance there is `igloo.transfer`, then `igloo.transfer_out` for the previous owner and
`igloo.transfer_in` for the new one, both with what the check found ([audit events](../audit-events.md)).
A closed offer is deleted after 30 days; the audit log keeps the records.
