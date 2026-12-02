import type { Metadata } from "next";
import { cache } from "react";
import { notFound } from "next/navigation";
import {
  canonicalPublicGrowthUrl,
  configuredPublicOrigin,
  fetchPublicGrowthPage,
  isPublicGrowthRouteParams,
  type PublicGrowthRouteParams,
} from "../../../../../../../public-growth";

export const dynamic = "force-dynamic";
export const revalidate = 0;

type PageProps = { params: Promise<PublicGrowthRouteParams> };

const rtlLanguages = new Set(["ar", "ckb", "dv", "fa", "he", "nqo", "ps", "sd", "syr", "ug", "ur", "yi"]);
const rtlScripts = new Set(["adlm", "arab", "hebr", "nkoo", "rohg", "syrc", "thaa"]);

function directionForLocale(locale: string): "ltr" | "rtl" {
  const parts = locale.trim().replace(/_/g, "-").split("-");
  const language = (parts[0] ?? "en").toLowerCase();
  const scriptPart = parts[1];
  const script = scriptPart && /^[A-Za-z]{4}$/.test(scriptPart) ? scriptPart.toLowerCase() : undefined;
  if (script) return rtlScripts.has(script) ? "rtl" : "ltr";
  return rtlLanguages.has(language) ? "rtl" : "ltr";
}

const resolvePage = cache(async (
  market: string,
  locale: string,
  serviceId: string,
  serviceSlug: string,
  regionCode: string,
  regionSlug: string,
) => {
  const route: PublicGrowthRouteParams = { market, locale, serviceId, serviceSlug, regionCode, regionSlug };
  if (!isPublicGrowthRouteParams(route)) notFound();
  const origin = configuredPublicOrigin();
  const page = await fetchPublicGrowthPage(route);
  if (!page) notFound();
  return { route, page, canonical: canonicalPublicGrowthUrl(route, origin), origin };
});

export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const route = await params;
  const { page, canonical } = await resolvePage(route.market, route.locale, route.serviceId, route.serviceSlug, route.regionCode, route.regionSlug);
  return {
    title: page.title,
    description: page.description,
    alternates: { canonical },
    openGraph: {
      type: "website",
      title: page.title,
      description: page.description,
      url: canonical,
    },
  };
}

export default async function PublicServiceRegionPage({ params }: PageProps) {
  const routeParams = await params;
  const { page, route, origin } = await resolvePage(routeParams.market, routeParams.locale, routeParams.serviceId, routeParams.serviceSlug, routeParams.regionCode, routeParams.regionSlug);
  const structuredDataEscapes: Record<string, string> = {
    "<": "\\u003c", ">": "\\u003e", "&": "\\u0026",
  };
  const serializedStructuredData = page.structured_data === undefined
    ? undefined
    : JSON.stringify(page.structured_data);
  const structuredData = serializedStructuredData?.replace(
    /[<>&]/g,
    (character) => structuredDataEscapes[character] ?? character,
  ) ?? null;

  return (
    <main className="public-growth-shell" lang={route.locale} dir={directionForLocale(route.locale)}>
      {structuredData && (
        <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: structuredData }} />
      )}
      <nav className="public-growth-breadcrumbs" aria-label="Breadcrumb">
        <a href={origin.origin}>Home</a>
        <span aria-hidden="true">/</span>
        <span>{page.title}</span>
      </nav>
      <article className="public-growth-article">
        <header className="public-growth-header">
          <p className="public-growth-eyebrow">{route.market} · {route.locale}</p>
          <h1>{page.title}</h1>
          {page.description && <p className="public-growth-description">{page.description}</p>}
          <p className="public-growth-location">
            <span>{route.serviceSlug.replaceAll("-", " ")}</span>
            <span aria-hidden="true">·</span>
            <span>{route.regionCode}</span>
          </p>
        </header>
        <section className="public-growth-body" aria-label={page.title}>
          <p>{page.body}</p>
        </section>
        <footer className="public-growth-footer">
          <time dateTime={page.published_at}>Published {new Date(page.published_at).toISOString().slice(0, 10)}</time>
          <span>Content version {page.version}</span>
          <span>Verified publication · {page.content_digest.slice(0, 12)}</span>
        </footer>
      </article>
    </main>
  );
}
