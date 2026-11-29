/**
 * Same-origin API proxy for Cloudflare Pages.
 *
 * The Go API does not send CORS headers (as of the r129 Web handoff), so the
 * browser always calls `/api/*` on the Web origin. This Function forwards the
 * request to the Go API and streams the response back. Cookies are not used;
 * the Bearer token is forwarded unchanged.
 *
 * Deploy as part of the `notetooffer-web` Pages project:
 *   - functions/ is detected automatically by Pages
 *   - public/_routes.json limits invocation to /api/*
 *   - set API_ORIGIN in the Pages project environment
 */
interface ProxyEnv {
  API_ORIGIN?: string;
}

interface ProxyContext {
  request: Request;
  env: ProxyEnv;
  params: { path?: string | string[] };
}

const DEFAULT_API_ORIGIN = "https://api.notetooffer.com";

function jsonError(status: number, code: string, message: string): Response {
  return new Response(JSON.stringify({ ok: false, error_code: code, message }), {
    status,
    headers: {
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": "no-store",
    },
  });
}

export const onRequest = async (context: ProxyContext): Promise<Response> => {
  const { request, env, params } = context;
  const requestUrl = new URL(request.url);
  const origin = (env.API_ORIGIN || DEFAULT_API_ORIGIN).replace(/\/+$/, "");

  if (!/^https?:\/\//i.test(origin)) {
    return jsonError(500, "PROXY_MISCONFIGURED", "API_ORIGIN must be an absolute http(s) URL.");
  }

  const rawSegments = Array.isArray(params.path) ? params.path : [params.path || ""];
  const segments = rawSegments
    .filter((segment) => segment !== undefined && segment !== null && segment !== "")
    .map((segment) => encodeURIComponent(String(segment)));

  const target = new URL(`${origin}/api/${segments.join("/")}`);
  target.search = requestUrl.search;

  const headers = new Headers(request.headers);
  headers.delete("host");
  headers.delete("content-length");
  // Cloudflare adds CF-Connecting-IP to subrequests in most zones; forwarding
  // X-Forwarded-For keeps the API's per-IP rate limits meaningful either way.
  const clientIp = request.headers.get("cf-connecting-ip") || request.headers.get("x-forwarded-for");
  if (clientIp) headers.set("x-forwarded-for", clientIp);
  headers.delete("cf-connecting-ip");
  headers.set("x-pp-web-proxy", "1");

  const method = request.method.toUpperCase();
  const hasBody = method !== "GET" && method !== "HEAD" && request.body !== null;

  let upstream: Response;
  try {
    upstream = await fetch(target.toString(), {
      method,
      headers,
      body: hasBody ? request.body : undefined,
      redirect: "manual",
    });
  } catch (error) {
    return jsonError(
      502,
      "UPSTREAM_UNAVAILABLE",
      "The resume API is temporarily unreachable. Please try again.",
    );
  }

  const responseHeaders = new Headers(upstream.headers);
  responseHeaders.delete("content-length");
  responseHeaders.set("Cache-Control", "no-store");
  responseHeaders.set("X-Content-Type-Options", "nosniff");
  responseHeaders.set("X-PP-Web-Proxy", "1");

  return new Response(upstream.body, {
    status: upstream.status,
    statusText: upstream.statusText,
    headers: responseHeaders,
  });
};
