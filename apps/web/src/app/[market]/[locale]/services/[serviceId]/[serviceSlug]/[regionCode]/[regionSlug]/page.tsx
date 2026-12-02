import type { Metadata } from "next";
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

function directionForLocale(locale: string): "ltr" | "rtl" {
  return rtlLanguages.has(locale.split("-")[0].toLowerCase()) ? "rtl" : "ltr";
}

async function resolvePage(params: Promise<PublicGrowthRouteParams>) {
  const route = await params;
  if (!isPublicGrowthRouteParams(route)) notFound();
  const [page, origin] = await Promise.all([
    fetchPublicGrowthPage(route),
    Promise.resolve(configuredPublicOrigin()),
  ]);
  if (!page) notFound();
  return { route, page, canonical: canonicalPublicGrowthUrl(route, origin), origin };
}

export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const { page, canonical } = await resolvePage(params);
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
  const { page, route, canonical } = await resolvePage(params);
  const structuredDataEscapes: Record<string, string> = {
    "<": "\\u003c", ">": "\\u003e", "&": "\\u0026",
  };
  const structuredData = page.structured_data === undefined
    ? null
    : JSON.stringify(page.structured_data).replace(/[<>&]/g, (character) => structuredDataEscapes[character] ?? character);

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
