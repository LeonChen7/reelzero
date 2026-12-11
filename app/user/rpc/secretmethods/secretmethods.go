// Package secretmethods 列出 user.rpc 里请求或响应带着凭据的方法。
//
// go-zero 默认会把 RPC 的内容写进日志：服务端每个请求都记一条 Info，内容是整个请求的 JSON；
// 客户端在调用失败或者变慢时，把请求（慢调用还有响应）也记下来。对 user.rpc 来说，这意味着
// 登录和注册的明文密码、刷新令牌、MFA 密钥都进了日志文件，再被 Alloy 送进 Loki。
// 服务端（user.rpc 的 main）和客户端（网关）都用这一份列表关掉这些方法的内容日志。
package secretmethods

import "go_zero-tiktok/app/user/rpc/user_pb"

// Methods gRPC 全限定方法名。用生成代码里的常量，方法改名时这里会编译不过，不会悄悄失效。
var Methods = []string{
	user_pb.UserService_Login_FullMethodName,        // 请求：密码；响应：访问令牌、刷新令牌
	user_pb.UserService_Register_FullMethodName,     // 请求：密码
	user_pb.UserService_RefreshToken_FullMethodName, // 请求和响应：刷新令牌
	user_pb.UserService_GetMfaQRCode_FullMethodName, // 响应：MFA 密钥
	user_pb.UserService_BindMfa_FullMethodName,      // 请求：MFA 密钥和验证码
}
