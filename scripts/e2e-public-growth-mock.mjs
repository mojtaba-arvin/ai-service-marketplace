import { createServer } from "node:http";

const route = "/v1/public/growth-content/OM/en/growth-ac-repair/ac-repair/Muscat/muscat";
const digest = "a".repeat(64);
let published = true;

const page = {
  version_id: "growth-public-e2e-version-1",
  key: { market: "OM", locale: "en", service: "growth-ac-repair", region: "Muscat" },
  version: 1,
  service_slug: "ac-repair",
  region_slug: "muscat",
  title: "Air conditioner repair in Muscat",
  description: "Find verified air conditioner repair services for homes and businesses in Muscat.",
  structured_data: {
    "@context": "https://schema.org",
    "@type": "Service",
    name: "Air conditioner repair",
    areaServed: "Muscat",
  },
  body: "Qualified local technicians provide careful diagnostics, transparent estimates, and reliable air conditioner repairs for homes and businesses throughout Muscat. Compare service details and choose a suitable appointment with a verified local professional.",
  published_at: "2026-12-02T10:00:00Z",
  content_digest: digest,
};

const server = createServer((request, response) => {
  if (request.url === "/healthz") {
    response.writeHead(200, { "Content-Type": "text/plain" }).end("ok");
    return;
  }
  if (request.url === "/__test/unpublish" && request.method === "POST") {
    published = false;
    response.writeHead(204).end();
    return;
  }
  if (request.url !== route || request.method !== "GET" || !published) {
    response.writeHead(404, { "Content-Type": "application/json", "Cache-Control": "no-store" })
      .end(JSON.stringify({ error: "not found" }));
    return;
  }
  response.writeHead(200, {
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "public, max-age=0, must-revalidate",
    "CDN-Cache-Control": "no-store",
    "Surrogate-Control": "no-store",
    ETag: `"${digest}"`,
  }).end(JSON.stringify(page));
});

server.listen(8082, "127.0.0.1", () => {
  process.stdout.write("public Growth mock API listening on 127.0.0.1:8082\n");
});
