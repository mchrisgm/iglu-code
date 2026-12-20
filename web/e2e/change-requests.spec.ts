import type { Page } from "@playwright/test";
import { expect, overflow, scan, settled, signInAs, test } from "./helpers";

const shot = async (page: Page, name: string, project: string) => {
  if (process.env.IGLU_SCREENSHOTS === "1")
    await page.screenshot({
      path: `../docs/screenshots/${name}-${project}.png`,
      fullPage: true,
    });
};

// The browser tests run with approval off (playwright.config.ts), so a change applies
// at once and is kept as an applied request; approving is covered by the server's tests.
test("a policy admin reads the change they made, with what it changed and whom it reaches", async ({
  page,
}, testInfo) => {
  const project = testInfo.project.name;
  const id = `changes-${project}`;
  await signInAs(page, "Microsoft", "Frank Foster");
  await expect(
    page.getByRole("link", { name: "Admin", exact: true }),
  ).toBeVisible();
  const made = await page.evaluate(async (id) => {
    await fetch(`/api/admin/egress-sets/${id}`, { method: "DELETE" }); // an earlier run's
    const me = (await (await fetch("/api/me")).json()) as { id: string };
    const res = await fetch("/api/admin/egress-sets", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Iglu-Change-Reason": encodeURIComponent("Docs for the R team"),
      },
      body: JSON.stringify({
        id,
        name: `Change test ${id}`,
        description: "",
        domains: ["cran.r-project.org"],
        owner: me.id,
        review_due: "2030-01-01",
      }),
    });
    return res.status;
  }, id);
  expect(made).toBe(201);

  await page.getByRole("link", { name: "Admin", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Admin" })
    .getByRole("link", { name: "Change requests" })
    .click();
  await expect(
    page.getByRole("heading", { name: "Change requests", level: 1 }),
  ).toBeVisible();
  // Frank cannot approve, so his own requests come first.
  await expect(page.getByRole("link", { name: "My requests" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(
    page.getByRole("link", { name: "Awaiting my approval" }),
  ).toHaveCount(0);
  const row = page
    .getByRole("list", { name: "Change requests" })
    .getByRole("listitem")
    .filter({ hasText: "Docs for the R team" })
    .first();
  await expect(row).toContainText("Applied");
  await settled(page);
  expect((await scan(page)).violations).toEqual([]);
  expect(await overflow(page)).toBe(0);
  await shot(page, "change-requests", project);

  await row.getByRole("link", { name: "Create an egress set" }).click();
  await expect(
    page.getByRole("heading", { name: "Create an egress set", level: 1 }),
  ).toBeVisible();
  await expect(page.getByText("Docs for the R team")).toBeVisible();
  const diff = page.getByRole("list", { name: "What changes" });
  await expect(
    diff.getByRole("listitem").filter({ hasText: "domains" }),
  ).toContainText("cran.r-project.org");
  // An egress set alone moves no one's access until a policy names it.
  await expect(page.getByText("Changes no one’s access")).toBeVisible();
  // Nobody can approve or review a change made with approval off.
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await settled(page);
  expect((await scan(page)).violations).toEqual([]);
  expect(await overflow(page)).toBe(0);
  await shot(page, "change-request", project);

  await page.evaluate(
    (id) => fetch(`/api/admin/egress-sets/${id}`, { method: "DELETE" }),
    id,
  );
});

test("an approver opens their queue first", async ({ page }) => {
  await signInAs(page, "Microsoft", "Fiona Fox");
  await page.goto("/admin/changes");
  await expect(
    page.getByRole("link", { name: "Awaiting my approval" }),
  ).toHaveAttribute("aria-current", "page");
  await expect(page.getByText("Nothing waits for your approval")).toBeVisible();
  await page.getByRole("link", { name: "Needs review" }).click();
  await expect(page.getByText("No change waits for a review")).toBeVisible();
});

test("someone without policies.read is told so", async ({ page }) => {
  await signInAs(page, "Microsoft", "Dave Diaz");
  await page.goto("/admin/changes");
  await expect(
    page.getByText("You don’t have access to change requests"),
  ).toBeVisible();
});
