import { expect, test } from "@playwright/test";

const publicPath = "/OM/en/services/growth-ac-repair/ac-repair/Muscat/muscat";
const directWebOrigin = "http://127.0.0.1:3000";
const mockAPIOrigin = "http://127.0.0.1:8082";

test("public Growth page is server-rendered, host-independent and immediately unpublished", async ({ page, request }) => {
  const poisonedHostResponse = await request.get(directWebOrigin + publicPath, {
    headers: { Host: "attacker.invalid" },
  });
  expect(poisonedHostResponse.status()).toBe(200);
  const html = await poisonedHostResponse.text();
  expect(html).toContain("<h1>Air conditioner repair in Muscat</h1>");
  expect(html).toContain("Qualified local technicians provide careful diagnostics");
  expect(html).toContain('rel="canonical" href="https://localhost:8443/OM/en/services/growth-ac-repair/ac-repair/Muscat/muscat"');
  expect(html).not.toContain("attacker.invalid");
  expect(html).toContain('type="application/ld+json"');

  await page.goto(publicPath);
  await expect(page.getByRole("heading", { name: "Air conditioner repair in Muscat" })).toBeVisible();
  await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
    "href",
    "https://localhost:8443/OM/en/services/growth-ac-repair/ac-repair/Muscat/muscat",
  );

  const wrongLocale = await page.goto("/OM/ar/services/growth-ac-repair/ac-repair/Muscat/muscat");
  expect(wrongLocale?.status()).toBe(404);
  const wrongMarket = await page.goto("/DE/en/services/growth-ac-repair/ac-repair/Muscat/muscat");
  expect(wrongMarket?.status()).toBe(404);
  await page.goto(publicPath);
  await expect(page.getByRole("heading", { name: "Air conditioner repair in Muscat" })).toBeVisible();

  const unpublished = await request.post(mockAPIOrigin + "/__test/unpublish");
  expect(unpublished.status()).toBe(204);
  const response = await page.goto(publicPath);
  expect(response?.status()).toBe(404);
  await expect(page.getByRole("heading", { name: "Air conditioner repair in Muscat" })).toHaveCount(0);
});
