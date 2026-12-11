// 压测脚本共用的部分。用法见 loadtest/README.md。
import http from "k6/http";
import { check, fail } from "k6";

// 网关地址。从 Windows 打 Mac：BASE=http://<Mac 的局域网 IP>:8888
export const BASE = __ENV.BASE || "http://127.0.0.1:8888";
export const PASSWORD = "loadtest123";

// 每个虚拟用户一个假的客户端 IP。网关只在请求来自 TrustedProxies 时才相信 X-Real-IP，
// 所以要把压测机的 IP 临时加进 tiktok-api.yaml 的 TrustedProxies；不加的话所有请求都算同一个 IP，
// 每秒 100 个之后全是 429，测到的是限流器而不是服务。
export function clientIP(vu) {
  return `10.77.${Math.floor(vu / 250) % 250}.${(vu % 250) + 1}`;
}

// 注册（已存在就跳过）并登录 n 个压测用户，返回它们的 access token。
// 登录要算 PBKDF2，很贵，放在 setup 里每个用户只做一次，不要放进每次迭代。
export function loginUsers(n) {
  const tokens = [];
  for (let i = 1; i <= n; i++) {
    const username = `lt_${String(i).padStart(4, "0")}`;
    const headers = { "X-Real-IP": clientIP(i) };
    // 第二次运行时用户已存在，注册返回 400，不算失败
    http.post(`${BASE}/users`, { username, password: PASSWORD }, {
      headers,
      tags: { name: "register" },
      responseCallback: http.expectedStatuses(200, 400),
    });
    const res = http.post(`${BASE}/sessions`, { username, password: PASSWORD }, { headers, tags: { name: "login" } });
    const token = res.cookies.access_token && res.cookies.access_token[0] && res.cookies.access_token[0].value;
    if (!token) fail(`login ${username} failed: ${res.status} ${res.body}`);
    tokens.push(token);
  }
  return tokens;
}

export function authed(token, vu, name) {
  return { headers: { Authorization: `Bearer ${token}`, "X-Real-IP": clientIP(vu) }, tags: { name } };
}

// 只看状态码不够：降级的响应也是 200、业务码 0，只能看内容。
// 成功响应的业务码在 base.status_code，错误响应在 code（两种响应结构）。
export function bizCode(res) {
  try {
    const b = res.json();
    if (b && b.base && typeof b.base.status_code === "number") return b.base.status_code;
    if (b && typeof b.code === "number") return b.code;
  } catch (e) {
    return -1;
  }
  return -1;
}

export function ok(res, label) {
  return check(res, {
    [`${label}: status 2xx`]: (r) => r.status >= 200 && r.status < 300,
    [`${label}: code 0`]: (r) => bizCode(r) === 0,
  });
}
