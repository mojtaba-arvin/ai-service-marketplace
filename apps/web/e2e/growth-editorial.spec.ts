import { expect, test, type Page, type Route } from "@playwright/test";

type Capabilities = { can_author: boolean; can_review: boolean; can_publish: boolean };
type Version = {
  id: string;
  page: {
    key: { market: string; locale: string; service: string; region: string };
    version: number;
    service_slug: string;
    region_slug: string;
    title: string;
    description: string;
    structured_data?: unknown;
    body: string;
    status: string;
    published_at?: string;
    scheduled_for?: string;
  };
  author_identity_id: string;
  reviewer_identity_id?: string;
  publisher_identity_id?: string;
  approval_reference?: string;
  ai_provenance: Record<string, unknown>;
  created_at: string;
};
type Mutation = { path: string; body: Record<string, unknown> };

const longBody = Array.from({ length: 45 }, (_, index) => `carefully verified service detail ${index + 1}`).join(" ");

function version(id: string, title: string, status: string, author: string): Version {
  return {
    id,
    page: {
      key: { market: "OM", locale: "en", service: "growth-ac-repair", region: "Muscat" },
      version: 1,
      service_slug: "ac-repair",
      region_slug: "muscat",
      title,
      description: "Qualified local technicians provide careful diagnostics and reliable repair.",
      structured_data: { "@type": "Service" },
      body: longBody,
      status,
    },
    author_identity_id: author,
    ai_provenance: { origin: "human", source_references: [] },
    created_at: "2026-12-02T10:00:00Z",
  };
}

async function mockWorkspace(
  page: Page,
  identityID: string,
  capabilities: Capabilities,
  initialVersions: Version[],
  listStatus = 200,
) {
  let versions = [...initialVersions];
  const mutations: Mutation[] = [];
  const events = [{
    id: "event-created", version_id: initialVersions[0]?.id ?? "version-1",
    event_type: "created", to_status: "draft", actor_kind: "operator",
    actor_identity_id: initialVersions[0]?.author_identity_id ?? identityID,
    reason: "initial draft", created_at: "2026-12-02T09:00:00Z",
  }];

  await page.route("**/v1/auth/me", async (route: Route) => route.fulfill({
    status: 200,
    contentType: "application/json",
    body: JSON.stringify({ identity_id: identityID, roles: ["operator"], phone: "+96800000000" }),
  }));

  await page.route("**/v1/operator/growth-content/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    if (request.method() === "GET" && path.endsWith("/versions") && !path.endsWith("/events")) {
      if (listStatus !== 200) {
        return route.fulfill({ status: listStatus, contentType: "application/json", body: JSON.stringify({ error: "growth content grant is required" }) });
      }
      const summaries = versions.map((item) => ({
        ...item,
        page: { ...item.page, body: undefined, structured_data: undefined },
      }));
      return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ versions: summaries, capabilities }) });
    }
    if (request.method() === "GET" && path.endsWith("/events")) {
      return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ events }) });
    }
    const detailMatch = path.match(/\/versions\/([^/]+)$/);
    if (request.method() === "GET" && detailMatch) {
      const selected = versions.find((item) => item.id === detailMatch[1]);
      return selected
        ? route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ version: selected }) })
        : route.fulfill({ status: 404, contentType: "application/json", body: JSON.stringify({ error: "not found" }) });
    }
    if (request.method() === "POST") {
      const body = request.postData() ? request.postDataJSON() as Record<string, unknown> : {};
      mutations.push({ path, body });
      if (path.endsWith("/drafts")) {
        const pageKey = { market: String(body.market), locale: String(body.locale), service: String(body.service), region: String(body.region) };
        const created = {
          ...version("version-created", String(body.title), "draft", identityID),
          page: {
            ...version("version-created", String(body.title), "draft", identityID).page,
            key: pageKey,
            service_slug: String(body.service_slug),
            region_slug: String(body.region_slug),
            description: String(body.description),
            body: String(body.body),
          },
        };
        versions = [...versions, created];
        return route.fulfill({ status: 201, contentType: "application/json", body: JSON.stringify({ version: created }) });
      }
      const match = path.match(/\/versions\/([^/]+)\/(submit|review|publish|unpublish)$/);
      if (match) {
        const current = versions.find((item) => item.id === match[1]);
        if (current) {
          const status = match[2] === "submit" ? "submitted" : match[2] === "review" ? (body.approve ? "approved" : "rejected") : match[2] === "publish" ? (body.scheduled_for ? "scheduled" : "published") : "unpublished";
          versions = versions.map((item) => item.id === current.id ? { ...item, page: { ...item.page, status } } : item);
        }
      }
      return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ status: "updated" }) });
    }
    return route.fulfill({ status: 404, contentType: "application/json", body: JSON.stringify({ error: "not found" }) });
  });
  return mutations;
}

test("author can create immutable draft versions and submit only their own draft", async ({ page }) => {
  const draft = version("draft-own", "Draft repair page", "draft", "author-1");
  const mutations = await mockWorkspace(page, "author-1", {
    can_author: true, can_review: false, can_publish: false,
  }, [draft]);

  await page.goto("/operator/growth");
  await expect(page.getByRole("heading", { name: "Growth editorial workspace" })).toBeVisible();
  await expect(page.getByText("Author enabled")).toBeVisible();
  await expect(page.getByRole("button", { name: "Submit for review" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);

  await page.getByRole("button", { name: "Submit for review" }).click();
  await expect(page.getByText("Draft submitted for independent review.")).toBeVisible();
  expect(mutations.some((item) => item.path.endsWith("/draft-own/submit"))).toBe(true);

  await page.getByRole("button", { name: "New draft" }).first().click();
  await page.getByLabel("Market code").fill("OM");
  await page.getByLabel("Locale").last().fill("en");
  await page.getByLabel("Service ID").last().fill("growth-ac-repair");
  await page.getByLabel("Service URL slug").fill("ac-repair");
  await page.getByLabel("Region code").last().fill("Muscat");
  await page.getByLabel("Region URL slug").fill("muscat");
  await page.getByLabel("Title (max 160 characters)").fill("New repair content version");
  await page.getByLabel("Description (max 320 characters)").fill("A carefully reviewed description for the local repair service.");
  await page.getByLabel("Page body (minimum 200 characters and 40 words)").fill(longBody);
  await page.getByRole("button", { name: "Create draft version" }).click();
  await expect(page.getByText("Created immutable draft version 1.")).toBeVisible();
  const create = mutations.find((item) => item.path.endsWith("/drafts"));
  expect(create?.body).toMatchObject({
    market: "OM", locale: "en", service: "growth-ac-repair", region: "Muscat",
    service_slug: "ac-repair",
    region_slug: "muscat",
    title: "New repair content version",
    provenance: { origin: "human" },
  });
});

test("reviewer can approve a submitted version with reason and approval reference", async ({ page }) => {
  const ownSubmitted = version("submitted-own", "My submitted repair page", "submitted", "reviewer-1");
  const submitted = version("submitted-1", "Submitted repair page", "submitted", "author-2");
  const mutations = await mockWorkspace(page, "reviewer-1", {
    can_author: false, can_review: true, can_publish: false,
  }, [ownSubmitted, submitted]);

  await page.goto("/operator/growth");
  await expect(page.getByText("Review enabled")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Independent review" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await page.getByRole("button", { name: /Submitted repair page/ }).click();
  await expect(page.getByRole("heading", { name: "Independent review" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Approve" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Publish now" })).toHaveCount(0);
  await page.getByLabel("Review reason").fill("Reviewed source quality, local relevance and claims.");
  await page.getByLabel("Approval reference (required to approve)").fill("growth-review-2026-12");
  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByText("Version approved for publication.")).toBeVisible();
  const review = mutations.find((item) => item.path.endsWith("/submitted-1/review"));
  expect(review?.body).toMatchObject({ approve: true, approval_reference: "growth-review-2026-12" });
});

test("publisher can schedule an approved version and unpublish a published version", async ({ page }) => {
  const approved = version("approved-1", "Approved repair page", "approved", "author-2");
  const published = version("published-1", "Published repair page", "published", "author-3");
  const mutations = await mockWorkspace(page, "publisher-1", {
    can_author: false, can_review: false, can_publish: true,
  }, [approved, published]);

  await page.goto("/operator/growth");
  await expect(page.getByText("Publish enabled")).toBeVisible();
  await page.getByLabel("Publication reason").fill("Approved version is ready for scheduled release.");
  await page.getByLabel("Schedule time (optional, browser local time)").fill("2026-12-03T10:00");
  await page.getByRole("button", { name: "Schedule publication" }).click();
  await expect(page.getByText("Publication scheduled.")).toBeVisible();
  const publish = mutations.find((item) => item.path.endsWith("/approved-1/publish"));
  expect(publish?.body.reason).toBe("Approved version is ready for scheduled release.");
  expect(String(publish?.body.scheduled_for)).toMatch(/Z$/);

  await page.getByRole("button", { name: /Published repair page/ }).click();
  await page.getByLabel("Reason", { exact: true }).fill("The public source content is no longer eligible.");
  await page.getByRole("button", { name: "Unpublish version" }).click();
  await expect(page.getByText("Version unpublished. Public page resolution must now return not found.")).toBeVisible();
  expect(mutations.some((item) => item.path.endsWith("/published-1/unpublish"))).toBe(true);
});

test("editorial workspace surfaces API authorization denials without optimistic actions", async ({ page }) => {
  await mockWorkspace(page, "operator-1", {
    can_author: false, can_review: false, can_publish: false,
  }, [], 403);
  await page.goto("/operator/growth");
  await expect(page.getByRole("alert").filter({ hasText: "The API denied this action" }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Publish now" })).toHaveCount(0);
});
