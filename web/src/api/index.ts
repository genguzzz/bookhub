// Web API client: the shared typed client (shared/api-client.ts) on the same origin with the cookie.
import { createApi } from "@shared/api-client";

export { ApiError } from "@shared/api-client";
export type * from "@shared/api-types";

export const api = createApi({
  baseUrl: "",
  onUnauthorized: () => {
    if (!location.pathname.startsWith("/login")) location.assign(`/login?next=${encodeURIComponent(location.pathname)}`);
  },
});
