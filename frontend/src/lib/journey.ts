import type { Span } from "./xray-types";

// Turns raw spans into the rows the X-ray "journey" shows.

export type Tone = "sync" | "store" | "async" | "guard";

export interface Stop {
  id: string;
  code: string; // two-letter badge
  who: string;
  what: string;
  at: number; // ms after the request started
  took: number; // ms
  tone: Tone;
  afterResponse: boolean;
  error: boolean;
  detail?: string; // e.g. the SQL statement
}

export interface Journey {
  root: Span | null;
  total: number; // root duration
  stops: Stop[];
  services: number;
}

const SERVICE: Record<string, [string, string]> = {
  "gateway-api": ["GW", "gateway"],
  "user-rpc": ["US", "user"],
  "video-rpc": ["VI", "video"],
  "interaction-rpc": ["IN", "interaction"],
  "communication-rpc": ["CO", "communication"],
};

const METHOD: Record<string, string> = {
  LikeVideo: "recorded the like",
  CancelLikeVideo: "removed the like",
  FavoriteVideo: "saved the video",
  CancelFavoriteVideo: "unsaved the video",
  CommentVideo: "stored the comment",
  GetVideosByIDs: "looked up the video",
  GetVideoInfo: "looked up the video",
  GetUserInfo: "looked up the user",
  GetUsersByIDs: "looked up the users",
  Login: "checked the password",
  Register: "created the account",
  PublishVideo: "stored the video",
  FeedFanout: "wrote followers' inboxes",
  GetFansList: "listed the followers",
  Feed: "built the feed",
  FeedVideo: "built the feed",
  Subscribe: "recorded the follow",
  Unsubscribe: "removed the follow",
  CreateMessage: "created a notification",
  CreateMessageForInteraction: "created a notification",
  GetInteractionStatus: "checked what you liked",
  RecalcHotScore: "updated the trending score",
};

const TOPIC: Record<string, string> = {
  "video-like-events": "like event",
  "video-hot-score-recalc": "trending update",
  "tracking-events": "watch activity",
  "video-visit-events": "view event",
};

const humanize = (camel: string) =>
  camel.replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase();

function service(s: Span): [string, string] {
  return SERVICE[s.service] ?? [s.service.slice(0, 2).toUpperCase(), s.service.replace(/-(rpc|api)$/, "")];
}

export function buildJourney(spans: Span[]): Journey {
  if (!spans.length) return { root: null, total: 0, stops: [], services: 0 };
  const root =
    spans.find((s) => s.service === "gateway-api" && s.kind === "server" && !s.parent) ??
    spans.find((s) => !s.parent) ??
    spans[0];
  const t0 = root.start;
  const end = root.start + root.duration;
  const stops: Stop[] = [];

  for (const s of spans) {
    const [code, who] = service(s);
    const base = {
      id: s.id,
      at: s.start - t0,
      took: s.duration,
      afterResponse: s.start > end + 0.5,
      error: s.error,
    };
    if (s === root) {
      stops.push({ ...base, code, who, what: "received it, checked session and speed limit", tone: "sync" });
    } else if (s.kind === "server" && s.service !== "gateway-api" && s.op.includes("/")) {
      const method = s.op.split("/").pop() ?? s.op;
      stops.push({ ...base, code, who, what: METHOD[method] ?? humanize(method), tone: "sync" });
    } else if (s.op.startsWith("mysql")) {
      const verb = s.op.replace("mysql ", "");
      const table = s.attrs["db.sql.table"];
      stops.push({
        ...base,
        code: "DB",
        who: "mysql",
        what: `${verb.toLowerCase()}${table ? ` on ${table}` : ""}`,
        tone: "store",
        detail: s.attrs["db.statement"],
      });
    } else if (/redis/i.test(s.op)) {
      const cmds = (s.attrs["redis.cmds"] ?? s.attrs["redis.cmd"] ?? "")
        .replace(/[[\]"]/g, "")
        .split(/[,\s]+/)
        .filter(Boolean)
        .map((c) => c.toUpperCase());
      const what = s.service === "gateway-api"
        ? "counted you against the speed limit"
        : cmds.some((c) => c.startsWith("EVAL"))
        ? "ran a Lua script atomically"
        : cmds.length
          ? `ran ${[...new Set(cmds)].slice(0, 3).join(", ")}`
          : "was queried";
      stops.push({ ...base, code: "RD", who: "redis", what, tone: "store" });
    } else if (s.op.startsWith("kafka.produce")) {
      const topic = s.attrs["messaging.destination.name"] ?? s.op.replace("kafka.produce ", "");
      stops.push({ ...base, code: "KF", who: "kafka", what: `queued a ${TOPIC[topic] ?? topic}`, tone: "async" });
    } else if (s.op.startsWith("kafka.consume")) {
      const topic = s.attrs["messaging.source.name"] ?? s.op.replace("kafka.consume ", "");
      stops.push({ ...base, code, who, what: `picked up the ${TOPIC[topic] ?? topic}`, tone: "async", afterResponse: true });
    } else if (s.op === "feed.fanout") {
      const n = s.attrs["fanout.followers"];
      stops.push({ ...base, code: "FO", who: "fan-out", what: n ? `pushed it to ${n} followers' feeds` : "pushed it to followers' feeds", tone: "async" });
    }
  }
  for (const st of stops) if (st.error) st.tone = "guard";
  return {
    root,
    total: root.duration,
    stops,
    services: new Set(spans.map((s) => s.service)).size,
  };
}
