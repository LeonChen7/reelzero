// 只压登录。PBKDF2 故意很慢，用来观察 CPU 打满之后服务的表现：排队、超时、降载。
//   k6 run -e BASE=http://192.168.1.20:8888 -e RATE=20 loadtest/login.js
import http from "k6/http";
import { check } from "k6";
import { Counter } from "k6/metrics";
import { BASE, PASSWORD, bizCode, clientIP, loginUsers } from "./lib.js";

const RATE = Number(__ENV.RATE || 20);
const byStatus = new Counter("login_by_status");

export const options = {
  scenarios: {
    login: {
      executor: "ramping-arrival-rate",
      startRate: 1,
      timeUnit: "1s",
      preAllocatedVUs: 50,
      maxVUs: 400,
      stages: [
        { target: RATE, duration: "30s" },
        { target: RATE, duration: "1m" },
        { target: RATE * 3, duration: "30s" },
        { target: RATE * 3, duration: "1m" },
      ],
    },
  },
  thresholds: {
    "http_req_duration{name:login}": ["p(95)<1000"],
    // 这几行不是为了判定成败，是让报告里按状态码分别列出数量（k6 只给出现在 thresholds 里的子指标出汇总）
    "login_by_status{status:200}": ["count>=0"],
    "login_by_status{status:502}": ["count>=0"],
    "login_by_status{status:503}": ["count>=0"],
    "login_by_status{status:504}": ["count>=0"],
  },
};

export function setup() {
  loginUsers(5); // 确保用户存在
}

export default function () {
  const n = ((__ITER + __VU) % 5) + 1;
  const res = http.post(
    `${BASE}/sessions`,
    { username: `lt_${String(n).padStart(4, "0")}`, password: PASSWORD },
    { headers: { "X-Real-IP": clientIP(__VU) }, tags: { name: "login" } }
  );
  // 按状态码分开数：200 成功；502 是 user.rpc 在降载（gRPC ResourceExhausted，网关映射成 502）；
  // 503 是网关自己在降载或者超过了网关的 3 秒超时；504 是网关等 user.rpc 超过了 2 秒。
  // 注意：go-zero 只在 Linux 上读得到 CPU 使用率，在 macOS 上它永远是 0，自适应降载不会触发，
  // 所以在 Mac 上过载的表现是排队越来越长、最后 504；在 Linux / Docker 里才能看到 502、503 的降载。
  byStatus.add(1, { status: String(res.status) });
  check(res, { "login: ok": (r) => r.status === 200 && bizCode(r) === 0 });
}
