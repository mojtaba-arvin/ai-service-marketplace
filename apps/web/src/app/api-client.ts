type ApiErrorBody = { error?: string };

export class ApiError extends Error {
  constructor(public readonly status: number, message: string) {
    super(message);
    this.name = "ApiError";
  }
}

function csrfToken(): string {
  if (typeof document === "undefined") return "";
  const prefix = "marketplace_csrf=";
  const item = document.cookie.split(";").map((part) => part.trim()).find((part) => part.startsWith(prefix));
  return item ? decodeURIComponent(item.slice(prefix.length)) : "";
}

export async function api<T>(path: string, _token?: string, init: RequestInit = {}): Promise<T> {
  const send = async (requestInit: RequestInit) => {
    const headers = new Headers(requestInit.headers);
    if (requestInit.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");
    const method = (requestInit.method ?? "GET").toUpperCase();
    if (!["GET", "HEAD", "OPTIONS"].includes(method)) {
      const csrf = csrfToken();
      if (csrf) headers.set("X-CSRF-Token", csrf);
    }
    return fetch(`/v1${path}`, { ...requestInit, headers, credentials: "same-origin", cache: "no-store" });
  };
  let response = await send(init);
  if (response.status === 401 && !path.startsWith("/auth/otp/") && !path.startsWith("/auth/session/")) {
    const csrf = csrfToken();
    const headers = new Headers({ "X-Session-Transport": "cookie" });
    if (csrf) headers.set("X-CSRF-Token", csrf);
    const refreshed = await fetch("/v1/auth/session/refresh", {
      method: "POST", headers, credentials: "same-origin", cache: "no-store",
    });
    if (refreshed.ok) response = await send(init);
  }
  const payload = await response.json().catch(() => ({} as ApiErrorBody));
  if (!response.ok) throw new ApiError(response.status, (payload as ApiErrorBody).error || `Request failed (${response.status})`);
  return payload as T;
}
