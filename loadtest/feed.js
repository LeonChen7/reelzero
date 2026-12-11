// 刷推荐流 + 点赞，开放模型（固定到达速率）。
//   k6 run -e BASE=http://192.168.1.20:8888 -e RATE=50 loadtest/feed.js
import http from "k6/http";
import { check } from "k6";
import { Rate, Trend } from "k6/metrics";
import { BASE, authed, loginUsers, ok } from "./lib.js";

const RATE = Number(__ENV.RATE || 50); // 每秒开始多少次迭代
const DURATION = __ENV.DURATION || "2m";
const USERS = Number(__ENV.USERS || 20);

// 降级：状态码 200、code 0，但作者信息是空的（user.rpc 超时或失败，网关用空值顶上）。
// 不单独统计，压测报告会是一片绿色。
const degraded = new Rate("feed_degraded");
const feedMs = new Trend("feed_ms", true);

export const options = {
  scenarios: {
    browse: {
      // 开放模型：不管服务端多慢，每秒都按 RATE 发起新的迭代。
      // 闭合模型（固定 VU 数、一个跑完再跑下一个）在服务变慢时会自动少发请求，延迟被低估（coordinated omission）。
      executor: "constant-arrival-rate",
      rate: RATE,
      timeUnit: "1s",
      duration: DURATION,
      preAllocatedVUs: Math.max(20, RATE),
      maxVUs: RATE * 4,
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.01"],
    checks: ["rate>0.99"],
    feed_degraded: ["rate<0.01"],
    "http_req_duration{name:feed}": ["p(95)<300"],
    "http_req_duration{name:like}": ["p(95)<200"],
    dropped_iterations: ["count<10"], // 发不出去的迭代：VU 不够用，说明服务已经跟不上 RATE 了
  },
};

export function setup() {
  return { tokens: loginUsers(USERS) };
}

// 每个 VU 有自己的 JS 运行时，模块级变量就是“这个 VU 的状态”：翻到第几页了
let cursor = "";

export default function (data) {
  const token = data.tokens[(__VU - 1) % data.tokens.length];
  const res = http.get(`${BASE}/feed-items?scene=recommend&limit=6&cursor=${encodeURIComponent(cursor)}`, authed(token, __VU, "feed"));
  feedMs.add(res.timings.duration);
  if (!ok(res, "feed")) return;

  const body = res.json();
  const items = body.items || [];
  cursor = body.has_more ? body.next_cursor : "";
  degraded.add(items.some((it) => !it.author || !it.author.username));
  check(body, { "feed: has items": (b) => (b.items || []).length > 0 });

  // 五分之一的迭代给这一页的第一个视频点赞或取消
  if (items.length > 0 && Math.random() < 0.2) {
    const it = items[0];
    const vid = it.videos.video_id;
    const method = it.liked ? "DELETE" : "PUT";
    ok(http.request(method, `${BASE}/videos/${vid}/like`, null, authed(token, __VU, "like")), "like");
  }
}
