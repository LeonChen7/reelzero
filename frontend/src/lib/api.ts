"use client";

import { xray } from "./xray-store";

// ---------- wire types (subset of app/gateway/api/internal/types) ----------

export interface User {
  user_id: string;
  username: string;
  photo_url: string;
  created_at?: string;
}

export interface Video {
  video_id: string;
  author_id: string;
  video_url: string;
  cover_url: string;
  title: string;
  description: string;
  created_at: string;
}

export interface VideoStats {
  like_count: number;
  comment_count: number;
  favorite_count: number;
  visit_count: number;
  hot_score: number;
}

export interface FeedItem {
  videos: Video;
  videos_popular: VideoStats;
  author: User;
  liked: boolean;
  favorited: boolean;
}

export interface Comment {
  comment_id: string;
  user_id: string;
  video_id: string;
  content: string;
  created_at: string;
  like_count: number;
  parent_comment_id: string;
}

export interface Message {
  message_id: string;
  type: string;
  title: string;
  content: string;
  sender_id: string;
  sender_nickname: string;
  sender_avatar_url: string;
  target_id: string;
  is_read: boolean;
  created_at: string;
}

export type Scene = "recommend" | "following" | "hot" | "timeline";

export class ApiError extends Error {
  constructor(public code: number, message: string, public status: number) {
    super(message);
  }
}

// ---------- request core ----------

interface Options {
  query?: Record<string, string | number | undefined>;
  form?: Record<string, string>; // application/x-www-form-urlencoded body
  json?: unknown;
  body?: FormData;
  label?: string;
  silent?: boolean; // don't show in X-ray (background polling)
  retried?: boolean;
}

const LABELS: [RegExp, string, string?][] = [
  [/^\/feed-items/, "Load feed", "GET"],
  [/^\/videos\/[^/]+\/like$/, "Like", "PUT"],
  [/^\/videos\/[^/]+\/like$/, "Unlike", "DELETE"],
  [/^\/videos\/[^/]+\/favorite$/, "Save", "PUT"],
  [/^\/videos\/[^/]+\/favorite$/, "Unsave", "DELETE"],
  [/^\/videos\/[^/]+\/comments$/, "Comment", "POST"],
  [/^\/videos\/[^/]+\/comments$/, "Load comments", "GET"],
  [/^\/comments\/[^/]+\/replies$/, "Reply", "POST"],
  [/^\/comments\/[^/]+\/like$/, "Like comment", "PUT"],
  [/^\/users\/me\/following\/[^/]+$/, "Follow", "PUT"],
  [/^\/users\/me\/following\/[^/]+$/, "Unfollow", "DELETE"],
  [/^\/videos$/, "Publish", "POST"],
  [/^\/videos\/search/, "Search", "GET"],
  [/^\/videos\/popular/, "Trending", "GET"],
  [/^\/sessions$/, "Log in", "POST"],
  [/^\/sessions\/refresh/, "Refresh session", "POST"],
  [/^\/users$/, "Sign up", "POST"],
  [/^\/users\/me$/, "Load profile", "GET"],
  [/^\/users\/[^/]+\/videos/, "Load videos", "GET"],
  [/^\/users\/me\/(likes|favorites)/, "Load your videos", "GET"],
  [/^\/messages/, "Load messages", "GET"],
  [/^\/tracking-events/, "Report watch activity", "POST"],
];

function labelFor(method: string, path: string) {
  for (const [re, label, m] of LABELS) if (re.test(path) && (!m || m === method)) return label;
  return `${method} ${path}`;
}

function traceIdFrom(header: string | null): string | null {
  // traceparent: 00-<32 hex trace id>-<16 hex span id>-<flags>
  const m = header?.match(/^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$/i);
  return m ? m[1] : null;
}

async function request<T>(method: string, path: string, opts: Options = {}): Promise<T> {
  const qs = opts.query
    ? "?" +
      new URLSearchParams(
        Object.entries(opts.query).filter(([, v]) => v !== undefined && v !== "") as [string, string][]
      ).toString()
    : "";
  const headers: Record<string, string> = {};
  let body: BodyInit | undefined;
  if (opts.form) {
    headers["Content-Type"] = "application/x-www-form-urlencoded";
    body = new URLSearchParams(opts.form).toString();
  } else if (opts.json !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.json);
  } else if (opts.body) {
    body = opts.body;
  }

  const started = Date.now();
  const t0 = performance.now();
  let res: Response;
  try {
    res = await fetch(`/api${path}${qs}`, { method, headers, body, credentials: "same-origin" });
  } catch {
    throw new ApiError(-1, "Can't reach the server. Is the gateway running?", 0);
  }
  const ms = performance.now() - t0;
  const data = await res.json().catch(() => null);

  // Two envelopes exist: success {base:{status_code,status_msg}}, error {code,msg}.
  const code: number = data?.base?.status_code ?? data?.code ?? (res.ok ? 0 : res.status);
  const msg: string = data?.base?.status_msg ?? data?.msg ?? res.statusText;

  if (!opts.silent) {
    xray.record({
      at: started,
      method,
      path,
      label: opts.label ?? labelFor(method, path),
      status: res.status,
      code,
      msg,
      ms,
      traceId: traceIdFrom(res.headers.get("traceparent")),
    });
  }

  const unauthorized = res.status === 401 || code === 401;
  if (unauthorized && !opts.retried && path !== "/sessions/refresh" && path !== "/sessions") {
    const ok = await request("POST", "/sessions/refresh", { silent: true })
      .then(() => true)
      .catch(() => false);
    if (ok) return request<T>(method, path, { ...opts, retried: true });
  }
  if (!res.ok || code !== 0) throw new ApiError(code, msg || "Request failed", res.status);
  return data as T;
}

// ---------- endpoints ----------

export const api = {
  feed: (scene: Scene, cursor = "", limit = 6) =>
    request<{ items: FeedItem[]; next_cursor: string; has_more: boolean }>("GET", "/feed-items", {
      query: { scene, cursor, limit },
    }),
  like: (id: string) => request("PUT", `/videos/${id}/like`),
  unlike: (id: string) => request("DELETE", `/videos/${id}/like`),
  favorite: (id: string) => request("PUT", `/videos/${id}/favorite`),
  unfavorite: (id: string) => request("DELETE", `/videos/${id}/favorite`),
  comments: (id: string) =>
    request<{ comment_list: Comment[]; comment_count: number }>("GET", `/videos/${id}/comments`, {
      query: { page_num: 1, page_size: 50 },
    }),
  comment: (id: string, text: string) => request("POST", `/videos/${id}/comments`, { form: { comment_text: text } }),
  follow: (userId: string) => request("PUT", `/users/me/following/${userId}`),
  unfollow: (userId: string) => request("DELETE", `/users/me/following/${userId}`),
  following: () =>
    request<{ subscriber_list: User[] }>("GET", "/users/me/following", {
      query: { page_num: 1, page_size: 200 },
      silent: true,
    }),
  search: (keyword: string) =>
    request<{ videos: Video[] }>("GET", "/videos/search", {
      query: { keyword, page_num: 1, page_size: 30 },
    }),
  popular: () =>
    request<{ items: FeedItem[] }>("GET", "/videos/popular", {
      query: { page_num: 1, page_size: 30 },
    }),
  userVideos: (userId: string) =>
    request<{ videos: Video[]; total: number }>("GET", `/users/${userId}/videos`, {
      query: { page_num: 1, page_size: 60 },
    }),
  myLikes: () =>
    request<{ video_list: Video[] }>("GET", "/users/me/likes", { query: { page_num: 1, page_size: 60 } }),
  myFavorites: () =>
    request<{ video_list: Video[] }>("GET", "/users/me/favorites", { query: { page_num: 1, page_size: 60 } }),
  publish: (file: File, title: string, description: string) => {
    const form = new FormData();
    form.append("file", file);
    form.append("title", title);
    form.append("description", description);
    return request<{ video_id: string }>("POST", "/videos", { body: form });
  },
  me: () => request<{ user: User }>("GET", "/users/me", { silent: true }),
  login: (username: string, password: string, mfaCode = "") =>
    request<{ user_id: string }>("POST", "/sessions", { form: { username, password, mfa_code: mfaCode } }),
  register: (username: string, password: string) =>
    request<{ user_id: string }>("POST", "/users", { form: { username, password } }),
  messages: () =>
    request<{ items: Message[] }>("GET", "/messages", { query: { limit: 50 } }),
  unread: () => request<{ unread_count: number }>("GET", "/message-stats/unread", { silent: true }),
  markAllRead: () => request("PATCH", "/messages", { json: { message_ids: [] } }),
  track: (events: object[]) => request("POST", "/tracking-events", { json: { events }, silent: true }),
};
