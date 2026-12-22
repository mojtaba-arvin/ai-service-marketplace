import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

const otpCaptureURL = process.env.E2E_OTP_CAPTURE_URL ?? "http://127.0.0.1:8081/__e2e/otp";
const authorPhone = "+15550000004";
const reviewerPhone = "+15550000005";
const publisherPhone = "+15550000006";
const serviceID = process.env.GROWTH_E2E_SERVICE_ID ?? "growth-e2e-service";
const foreignVersionID = process.env.GROWTH_E2E_FOREIGN_VERSION_ID ?? "growth-e2e-foreign-version";
const longBody = Array.from({ length: 48 }, (_, index) => `verified Growth editorial integration detail ${index + 1}`).join(" ");

async function capturedOTP(request: APIRequestContext, phone: string): Promise<string> {
  let code = "";
  await expect.poll(async () => {
    const response = await request.get(`${otpCaptureURL}?phone=${encodeURIComponent(phone)}`);
    if (!response.ok()) return "";
    const payload = (await response.json()) as { code?: string };
    code = payload.code ?? "";
    return code;
  }, { timeout: 10_000, intervals: [100, 250, 500] }).toMatch(/^\d{6}$/);
  return code;
}

async function signIn(page: Page, request: APIRequestContext, phone: string): Promise<void> {
  await page.goto("/");
  await page.getByLabel("Phone number").fill(phone);
  const requested = page.waitForResponse((response) => response.url().endsWith("/v1/auth/otp/request"));
  await page.getByRole("button", { name: "Send verification code", exact: true }).click();
  expect((await requested).status()).toBe(202);
  await page.getByLabel("Verification code").fill(await capturedOTP(request, phone));
  const verified = page.waitForResponse((response) => response.url().endsWith("/v1/auth/otp/verify"));
  await page.getByRole("button", { name: "Verify and continue", exact: true }).click();
  expect((await verified).status()).toBe(200);
  await expect(page.getByRole("heading", { name: "Good service starts with trust." })).toBeVisible();
}

async function apiCall(page: Page, path: string, method = "GET", body?: Record<string, unknown>) {
  return page.evaluate(async ({ path, method, body }) => {
    const csrf = () => {
      const item = document.cookie.split(";").map((part) => part.trim())
        .find((part) => part.startsWith("marketplace_csrf="));
      return item ? decodeURIComponent(item.slice("marketplace_csrf=".length)) : "";
    };
    const send = async () => {
      const headers: Record<string, string> = {};
      if (body !== undefined) headers["Content-Type"] = "application/json";
      if (method !== "GET") {
        const token = csrf();
        if (token) headers["X-CSRF-Token"] = token;
      }
      return fetch(path, {
        method, headers, credentials: "same-origin",
        ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      });
    };
    let response = await send();
    if (response.status === 401) {
      const token = csrf();
      if (token) {
        const refreshed = await fetch("/v1/auth/session/refresh", {
          method: "POST",
          headers: { "X-Session-Transport": "cookie", "X-CSRF-Token": token },
          credentials: "same-origin",
        });
        if (refreshed.ok) response = await send();
      }
    }
    return { status: response.status, body: await response.json().catch(() => ({})) };
  }, { path, method, body });
}

async function createDraft(page: Page, title: string): Promise<void> {
  const marketField = page.getByLabel("Market code");
  if (await marketField.count() === 0) {
    await page.getByRole("button", { name: "New draft", exact: true }).click();
  }
  await expect(marketField).toBeVisible();
  await marketField.fill("ZZ");
  await page.getByLabel("Locale").last().fill("en");
  await page.getByLabel("Service ID").last().fill(serviceID);
  await page.getByLabel("Service URL slug").fill(serviceID);
  await page.getByLabel("Region code").last().fill("Muscat");
  await page.getByLabel("Region URL slug").fill("muscat");
  await page.getByLabel("Title (max 160 characters)").fill(title);
  await page.getByLabel("Description (max 320 characters)").fill("Verified local service information for the disposable Growth API browser integration.");
  await page.getByLabel("Page body (minimum 200 characters and 40 words)").fill(longBody);
  await page.getByRole("button", { name: "Create draft version", exact: true }).click();
  await expect(page.getByText(/Created immutable draft version/)).toBeVisible();
  await expect(page.getByRole("button", { name: "New draft", exact: true })).toBeVisible();
}

async function submitDraft(page: Page, title: string): Promise<void> {
  await page.getByRole("button", { name: new RegExp(title) }).click();
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
  await page.getByRole("button", { name: "Submit for review", exact: true }).click();
  await expect(page.getByText("Draft submitted for independent review.")).toBeVisible();
}

test("Growth editorial UI uses the real cookie-authenticated API across author, reviewer and publisher", async ({ page, request }) => {
  await signIn(page, request, authorPhone);
  await page.goto("/operator/growth");
  await expect(page.getByRole("heading", { name: "Growth editorial workspace" })).toBeVisible();
  await expect(page.getByText("Author enabled")).toBeVisible();
  await page.getByLabel("Service ID").first().fill(serviceID);
  await page.getByRole("button", { name: "Refresh queue", exact: true }).click();

  const baseURL = test.info().project.use.baseURL as string;
  const before = await page.context().cookies(baseURL);
  const access = before.find((cookie) => cookie.name === "marketplace_access");
  const refreshCookie = before.find((cookie) => cookie.name === "marketplace_refresh");
  const csrfCookie = before.find((cookie) => cookie.name === "marketplace_csrf");
  expect(access).toMatchObject({ httpOnly: true, secure: true, sameSite: "Lax" });
  expect(refreshCookie).toMatchObject({ httpOnly: true, secure: true, sameSite: "Lax" });
  expect(csrfCookie).toMatchObject({ httpOnly: false, secure: true, sameSite: "Lax" });
  expect(await page.evaluate(() => document.cookie)).not.toContain("marketplace_access");
  expect(await page.evaluate(() => document.cookie)).not.toContain("marketplace_refresh");
  const missingCSRF = await page.evaluate(async () => (await fetch("/v1/auth/session/refresh", {
    method: "POST", headers: { "X-Session-Transport": "cookie" }, credentials: "same-origin",
  })).status);
  expect(missingCSRF).toBe(403);
  const csrf = await page.evaluate(() => {
    const item = document.cookie.split(";").map((part) => part.trim()).find((part) => part.startsWith("marketplace_csrf="));
    return item ? decodeURIComponent(item.slice("marketplace_csrf=".length)) : "";
  });
  const refresh = await page.evaluate(async (token) => (await fetch("/v1/auth/session/refresh", {
    method: "POST", headers: { "X-Session-Transport": "cookie", "X-CSRF-Token": token }, credentials: "same-origin",
  })).status, csrf);
  expect(refresh).toBe(200);
  const csrfAfter = await page.evaluate(() => {
    const item = document.cookie.split(";").map((part) => part.trim()).find((part) => part.startsWith("marketplace_csrf="));
    return item ? decodeURIComponent(item.slice("marketplace_csrf=".length)) : "";
  });
  const after = await page.context().cookies(baseURL);
  const cookieHeader = after.map((cookie) => `${cookie.name}=${cookie.value}`).join("; ");
  const crossOrigin = await page.context().request.post(`${baseURL}/v1/auth/session/refresh`, {
    headers: {
      Cookie: cookieHeader,
      Origin: "https://attacker.invalid",
      "X-CSRF-Token": csrfAfter,
      "X-Session-Transport": "cookie",
    },
  });
  expect(crossOrigin.status()).toBe(403);
  expect(after.find((cookie) => cookie.name === "marketplace_refresh")?.value).not.toBe(refreshCookie?.value);

  await createDraft(page, "Growth API scheduled version");
  await createDraft(page, "Growth API publish version");
  await submitDraft(page, "Growth API scheduled version");
  const submittedOne = await apiCall(page, `/v1/operator/growth-content/versions?market=ZZ&service=${serviceID}&status=submitted&limit=50`);
  expect(submittedOne.status).toBe(200);
  const firstVersion = submittedOne.body.versions.find((item: { page: { title: string } }) => item.page.title === "Growth API scheduled version");
  expect(firstVersion).toBeTruthy();
  expect(submittedOne.body.versions.every((item: { page: Record<string, unknown> }) => !("body" in item.page) && !("structured_data" in item.page))).toBe(true);
  const selfReview = await apiCall(page, `/v1/operator/growth-content/versions/${firstVersion.id}/review`, "POST", {
    approve: true, reason: "Author must not review their own work.", approval_reference: "self-review-denied",
  });
  expect(selfReview.status).toBe(403);

  await submitDraft(page, "Growth API publish version");
  const submitted = await apiCall(page, `/v1/operator/growth-content/versions?market=ZZ&service=${serviceID}&status=submitted&limit=50`);
  expect(submitted.status).toBe(200);
  expect(submitted.body.versions).toHaveLength(2);
  const secondVersion = submitted.body.versions.find((item: { page: { title: string } }) => item.page.title === "Growth API publish version");
  expect(secondVersion).toBeTruthy();

  const browser = page.context().browser();
  if (!browser) throw new Error("Playwright browser fixture is unavailable");
  const reviewerContext = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  try {
    const reviewerPage = await reviewerContext.newPage();
    await signIn(reviewerPage, request, reviewerPhone);
    await reviewerPage.goto("/operator/growth");
    await expect(reviewerPage.getByText("Review enabled")).toBeVisible();
    await reviewerPage.getByLabel("Service ID").first().fill(serviceID);
    await reviewerPage.getByRole("button", { name: "Refresh queue", exact: true }).click();
    const pageOne = await apiCall(reviewerPage, `/v1/operator/growth-content/versions?market=ZZ&service=${serviceID}&status=submitted&limit=1`);
    expect(pageOne.status).toBe(200);
    expect(pageOne.body.versions).toHaveLength(1);
    expect(pageOne.body.next_cursor).toBeTruthy();
    const pageTwo = await apiCall(reviewerPage, `/v1/operator/growth-content/versions?market=ZZ&service=${serviceID}&status=submitted&limit=1&cursor=${encodeURIComponent(pageOne.body.next_cursor)}`);
    expect(pageTwo.status).toBe(200);
    expect(pageTwo.body.versions).toHaveLength(1);
    expect(pageTwo.body.versions[0].id).not.toBe(pageOne.body.versions[0].id);
    expect((await apiCall(reviewerPage, `/v1/operator/growth-content/versions/${foreignVersionID}`)).status).toBe(404);
    expect((await apiCall(reviewerPage, `/v1/operator/growth-content/versions/${foreignVersionID}/events`)).status).toBe(404);

    for (const title of ["Growth API scheduled version", "Growth API publish version"]) {
      await reviewerPage.getByRole("button", { name: new RegExp(title) }).click();
      await expect(reviewerPage.getByRole("heading", { name: title })).toBeVisible();
      await expect(reviewerPage.getByRole("heading", { name: "Independent review" })).toBeVisible();
      await reviewerPage.getByLabel("Review reason").fill("Reviewed against the seeded market, service and provider eligibility.");
      await reviewerPage.getByLabel("Approval reference (required to approve)").fill(`approval-${title.replaceAll(" ", "-")}`);
      await reviewerPage.getByRole("button", { name: "Approve", exact: true }).click();
      await expect(reviewerPage.getByText("Version approved for publication.")).toBeVisible();
    }

    const cursorFromReviewer = pageOne.body.next_cursor as string;
    const publisherContext = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
    try {
      const publisherPage = await publisherContext.newPage();
      await signIn(publisherPage, request, publisherPhone);
      await publisherPage.goto("/operator/growth");
      await expect(publisherPage.getByText("Publish enabled")).toBeVisible();
      await publisherPage.getByLabel("Service ID").first().fill(serviceID);
      await publisherPage.getByRole("button", { name: "Refresh queue", exact: true }).click();
      const foreignCursor = await apiCall(publisherPage, `/v1/operator/growth-content/versions?market=ZZ&service=${serviceID}&status=submitted&limit=1&cursor=${encodeURIComponent(cursorFromReviewer)}`);
      expect(foreignCursor.status).toBe(400);

      await publisherPage.getByRole("button", { name: /Growth API scheduled version/ }).click();
      await expect(publisherPage.getByRole("heading", { name: "Growth API scheduled version" })).toBeVisible();
      await publisherPage.getByLabel("Publication reason").fill("Scheduled after independent approval.");
      const scheduled = new Date(Date.now() + 24 * 60 * 60 * 1000);
      await publisherPage.getByLabel("Schedule time (optional, browser local time)").fill(
        `${scheduled.getUTCFullYear()}-${String(scheduled.getUTCMonth()+1).padStart(2,"0")}-${String(scheduled.getUTCDate()).padStart(2,"0")}T${String(scheduled.getUTCHours()).padStart(2,"0")}:${String(scheduled.getUTCMinutes()).padStart(2,"0")}`,
      );
      await publisherPage.getByRole("button", { name: "Schedule publication", exact: true }).click();
      await expect(publisherPage.getByText("Publication scheduled.")).toBeVisible();

      await publisherPage.getByRole("button", { name: /Growth API publish version/ }).click();
      await expect(publisherPage.getByRole("heading", { name: "Growth API publish version" })).toBeVisible();
      await publisherPage.getByLabel("Schedule time (optional, browser local time)").fill("");
      await publisherPage.getByLabel("Publication reason").fill("Published after separate reviewer approval.");
      await publisherPage.getByRole("button", { name: "Publish now", exact: true }).click();
      await expect(publisherPage.getByText("Version published.")).toBeVisible();
      await publisherPage.getByLabel("Reason", { exact: true }).fill("Unpublish to verify the real API lifecycle and public safety boundary.");
      await publisherPage.getByRole("button", { name: "Unpublish version", exact: true }).click();
      await expect(publisherPage.getByText("Version unpublished. Public page resolution must now return not found.")).toBeVisible();

      const history = await apiCall(publisherPage, `/v1/operator/growth-content/versions/${secondVersion.id}/events`);
      expect(history.status).toBe(200);
      expect(history.body.events.map((event: { event_type: string }) => event.event_type))
        .toEqual(expect.arrayContaining(["created", "submitted", "approved", "published", "unpublished"]));
    } finally {
      await publisherContext.close();
    }
  } finally {
    await reviewerContext.close();
  }
});
