import { cache } from "react";

const DEFAULT_API_ORIGIN = "https://api.notetooffer.com";

export const SEO_BASE_URL = "https://app.notetooffer.com";

export function seoApiOrigin(): string {
  return (
    process.env.API_ORIGIN ||
    process.env.NEXT_PUBLIC_API_BASE ||
    DEFAULT_API_ORIGIN
  ).replace(/\/+$/, "");
}

export type SeoKeyword = {
  term: string;
  pct: number;
  freq?: number;
  tier?: string;
};

export type SeoFaq = {
  question: string;
  answer: string;
};

export type SeoRelated = {
  slug: string;
  title?: string;
  shared_keywords?: number;
};

export type SeoContent = {
  role_slug?: string;
  role_title?: string;
  sample_size?: number;
  source?: string;
  data_note?: string;
  intro?: string;
  how_to_use?: string[];
  must_have?: SeoKeyword[];
  nice_to_have?: SeoKeyword[];
  faq?: SeoFaq[];
  related?: SeoRelated[];
  internal_links?: { href: string; label: string }[];
  updated_at?: string;
};

export type SeoPage = {
  slug: string;
  title: string;
  meta_description: string;
  h1: string;
  sample_size?: number;
  updated_at?: string;
  status?: string;
  content: SeoContent;
};

export type SeoIndexItem = {
  slug: string;
  title: string;
  sample_size?: number;
  updated_at?: string;
  role_family?: string;
};

function normalizeSlug(value: string): string {
  return value.trim().toLowerCase();
}

export function isValidSeoSlug(value: string): boolean {
  return /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(value);
}

async function getJson(url: string): Promise<{ status: number; body: unknown }> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 25_000);
  try {
    const response = await fetch(url, {
      cache: "no-store",
      headers: { Accept: "application/json" },
      signal: controller.signal,
    });
    if (response.status === 404 || response.status === 424) {
      return { status: response.status, body: null };
    }
    if (!response.ok) {
      throw new Error(`SEO API ${response.status}`);
    }
    return { status: response.status, body: await response.json() };
  } finally {
    clearTimeout(timer);
  }
}

export async function fetchSeoPage(slug: string): Promise<SeoPage | null> {
  const normalized = normalizeSlug(slug);
  if (!isValidSeoSlug(normalized)) return null;
  const result = await getJson(
    `${seoApiOrigin()}/api/public/seo/pages/${encodeURIComponent(normalized)}`,
  );
  if (!result.body) return null;
  const envelope = result.body as { data?: SeoPage };
  return envelope.data || null;
}

export const getSeoPage = cache(fetchSeoPage);

export async function fetchSeoIndex(): Promise<SeoIndexItem[]> {
  const result = await getJson(`${seoApiOrigin()}/api/public/seo/pages`);
  const envelope = result.body as { data?: SeoIndexItem[] } | SeoIndexItem[] | null;
  if (Array.isArray(envelope)) return envelope;
  return envelope?.data || [];
}

const FAMILY_RULES: { label: string; pattern: RegExp }[] = [
  {
    label: "Engineering & Data",
    pattern:
      /(engineer|developer|architect|software|data|machine learning|\bml\b|\bai\b|devops|\bsre\b|security|cloud|platform|backend|frontend|full.?stack|mobile|\bqa\b|test|technical|forward.?deployed)/i,
  },
  {
    label: "Product & Design",
    pattern: /(product|design|\bux\b|\bui\b|research)/i,
  },
  {
    label: "Sales & Customer",
    pattern:
      /(sales|account executive|account manager|customer|success|support|partnership|business development|revenue)/i,
  },
  {
    label: "Marketing & Content",
    pattern: /(marketing|growth|content|\bseo\b|brand|social|communication|writer|editor)/i,
  },
  {
    label: "Operations, Finance & People",
    pattern:
      /(operations|finance|accounting|\bhr\b|people|recruit|legal|supply|project|program|office|administrative)/i,
  },
];

const FAMILY_ORDER = [
  "Engineering & Data",
  "Product & Design",
  "Sales & Customer",
  "Marketing & Content",
  "Operations, Finance & People",
  "Other roles",
];

export function roleFamily(item: SeoIndexItem): string {
  if (item.role_family?.trim()) return item.role_family.trim();
  const text = `${item.slug} ${item.title}`;
  return FAMILY_RULES.find((rule) => rule.pattern.test(text))?.label || "Other roles";
}

export function groupSeoPages(items: SeoIndexItem[]): { family: string; items: SeoIndexItem[] }[] {
  const groups = new Map<string, SeoIndexItem[]>();
  for (const item of items) {
    const family = roleFamily(item);
    const list = groups.get(family) || [];
    list.push(item);
    groups.set(family, list);
  }
  return FAMILY_ORDER.filter((family) => groups.has(family)).map((family) => ({
    family,
    items: (groups.get(family) || []).sort(
      (a, b) => (b.sample_size || 0) - (a.sample_size || 0) || a.slug.localeCompare(b.slug),
    ),
  }));
}

export function roleLabel(item: SeoIndexItem): string {
  const fromTitle = item.title.split(/\s+Resume Keywords/i)[0]?.trim();
  if (fromTitle) return fromTitle;
  return item.slug.replace(/-/g, " ");
}

export function formatSeoDate(value?: string): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return new Intl.DateTimeFormat("en-US", {
    year: "numeric",
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  }).format(date);
}

export function jsonLd(value: unknown): string {
  return JSON.stringify(value).replace(/</g, "\\u003c");
}
