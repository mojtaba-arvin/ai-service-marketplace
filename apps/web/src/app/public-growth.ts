export type PublicGrowthRouteParams = {
  market: string;
  locale: string;
  serviceId: string;
  serviceSlug: string;
  regionCode: string;
  regionSlug: string;
};

export type PublicGrowthPage = {
  version_id: string;
  key: { market: string; locale: string; service: string; region: string };
  version: number;
  service_slug: string;
  region_slug: string;
  title: string;
  description: string;
  structured_data?: unknown;
  body: string;
  published_at: string;
  content_digest: string;
};

const patterns = {
  market: /^[A-Z]{2}$/,
  locale: /^[a-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/,
  identifier: /^[A-Za-z0-9][A-Za-z0-9._:-]{0,119}$/,
  slug: /^[a-z0-9]+(?:-[a-z0-9]+)*$/,
};

export function isPublicGrowthRouteParams(value: PublicGrowthRouteParams): boolean {
  return patterns.market.test(value.market) &&
    patterns.locale.test(value.locale) &&
    patterns.identifier.test(value.serviceId) &&
    patterns.slug.test(value.serviceSlug) &&
    patterns.identifier.test(value.regionCode) &&
    patterns.slug.test(value.regionSlug);
}

export function publicGrowthApiPath(value: PublicGrowthRouteParams): string {
  if (!isPublicGrowthRouteParams(value)) throw new Error("Invalid public Growth route key");
  return "/v1/public/growth-content/" + [
    value.market, value.locale, value.serviceId, value.serviceSlug, value.regionCode, value.regionSlug,
  ].map(encodeURIComponent).join("/");
}

export function configuredPublicOrigin(): URL {
  const raw = process.env.MARKETPLACE_PUBLIC_ORIGIN?.trim();
  if (!raw) throw new Error("MARKETPLACE_PUBLIC_ORIGIN must be explicitly configured");
  const origin = new URL(raw);
  if (!["http:", "https:"].includes(origin.protocol) || origin.username || origin.password ||
    origin.pathname !== "/" || origin.search || origin.hash ||
    (process.env.NODE_ENV === "production" && origin.protocol !== "https:")) {
    throw new Error("MARKETPLACE_PUBLIC_ORIGIN must be a bare HTTPS origin in production");
  }
  return new URL(origin.origin);
}

export function canonicalPublicGrowthUrl(value: PublicGrowthRouteParams, origin = configuredPublicOrigin()): string {
  return new URL(value.market + "/" + value.locale + "/services/" +
    [value.serviceId, value.serviceSlug, value.regionCode, value.regionSlug]
      .map(encodeURIComponent).join("/"), origin).toString();
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function parsePublicGrowthPage(value: unknown, route: PublicGrowthRouteParams): PublicGrowthPage {
  if (!isRecord(value) || !isRecord(value.key) ||
    value.key.market !== route.market || value.key.locale !== route.locale ||
    value.key.service !== route.serviceId || value.key.region !== route.regionCode ||
    value.service_slug !== route.serviceSlug || value.region_slug !== route.regionSlug ||
    typeof value.version_id !== "string" || value.version_id.length === 0 ||
    !Number.isInteger(value.version) || Number(value.version) < 1 ||
    typeof value.title !== "string" || value.title.length === 0 || value.title.length > 180 ||
    typeof value.description !== "string" || value.description.length > 320 ||
    typeof value.body !== "string" || value.body.length < 1 || value.body.length > 50_000 ||
    typeof value.published_at !== "string" || !Number.isFinite(Date.parse(value.published_at)) ||
    typeof value.content_digest !== "string" || !/^[a-f0-9]{64}$/.test(value.content_digest)) {
    throw new Error("Public Growth API returned an invalid page projection");
  }
  if (value.structured_data !== undefined) {
    const structuredData = JSON.stringify(value.structured_data);
    if (structuredData === undefined || structuredData.length > 16 * 1024) {
      throw new Error("Public Growth structured data exceeded the response limit");
    }
  }
  return {
    version_id: value.version_id,
    key: {
      market: route.market, locale: route.locale,
      service: route.serviceId, region: route.regionCode,
    },
    version: Number(value.version),
    service_slug: route.serviceSlug,
    region_slug: route.regionSlug,
    title: value.title,
    description: value.description,
    structured_data: value.structured_data,
    body: value.body,
    published_at: value.published_at,
    content_digest: value.content_digest,
  };
}

export async function fetchPublicGrowthPage(route: PublicGrowthRouteParams): Promise<PublicGrowthPage | null> {
  if (!isPublicGrowthRouteParams(route)) return null;
  const rawApiOrigin = process.env.MARKETPLACE_API_INTERNAL_URL?.trim();
  if (!rawApiOrigin) throw new Error("MARKETPLACE_API_INTERNAL_URL must be explicitly configured");
  const apiOrigin = new URL(rawApiOrigin);
  if (!["http:", "https:"].includes(apiOrigin.protocol) || apiOrigin.username || apiOrigin.password ||
    apiOrigin.search || apiOrigin.hash) {
    throw new Error("MARKETPLACE_API_INTERNAL_URL must be a valid internal HTTP(S) origin");
  }
  const response = await fetch(new URL(publicGrowthApiPath(route), apiOrigin.origin), {
    method: "GET",
    headers: { accept: "application/json" },
    cache: "no-store",
    redirect: "error",
  });
  if (response.status === 404) return null;
  if (!response.ok) throw new Error(`Public Growth API unavailable (${response.status})`);
  const contentType = response.headers.get("content-type") ?? "";
  if (!contentType.toLowerCase().includes("application/json")) {
    throw new Error("Public Growth API returned an unsupported content type");
  }
  const payload: unknown = await response.json();
  return parsePublicGrowthPage(payload, route);
}
