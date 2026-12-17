package httpapi

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func mustNets(t *testing.T, cidrs ...string) []*net.IPNet {
	t.Helper()
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			t.Fatalf("解析 CIDR %q 失败: %v", c, err)
		}
		out = append(out, n)
	}
	return out
}

func loginReq(remoteAddr, xff, xri string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	r.RemoteAddr = remoteAddr
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	if xri != "" {
		r.Header.Set("X-Real-IP", xri)
	}
	return r
}

func TestClientIPDirectIgnoresForwardedHeaders(t *testing.T) {
	// 未配置可信代理：只能取 TCP 对端地址，伪造的转发头一律无效（F02）
	r := loginReq("203.0.113.9:51234", "1.2.3.4", "5.6.7.8")
	if got := clientIP(r, nil); got != "203.0.113.9" {
		t.Fatalf("应忽略 XFF/X-Real-IP，实际 %q", got)
	}
	// IPv6 对端也要能取到（不带端口、不带方括号）
	r2 := loginReq("[2001:db8::1]:443", "", "")
	if got := clientIP(r2, nil); got != "2001:db8::1" {
		t.Fatalf("IPv6 对端地址解析错误: %q", got)
	}
	// 空 RemoteAddr 不 panic
	if got := clientIP(loginReq("", "1.2.3.4", ""), mustNets(t, "10.0.0.0/8")); got != "" {
		t.Fatalf("空对端地址应返回空字符串，实际 %q", got)
	}
}

func TestClientIPTrustedProxy(t *testing.T) {
	trusted := mustNets(t, "10.0.0.0/8")

	// 对端是可信代理 → 采信 XFF
	r := loginReq("10.0.0.5:1234", "198.51.100.7", "")
	if got := clientIP(r, trusted); got != "198.51.100.7" {
		t.Fatalf("可信代理场景应取 XFF，实际 %q", got)
	}

	// 多级代理：从右往左跳过可信代理，取第一个不可信地址
	r2 := loginReq("10.0.0.5:1234", "198.51.100.7, 10.0.0.9, 10.0.0.10", "")
	if got := clientIP(r2, trusted); got != "198.51.100.7" {
		t.Fatalf("应取第一个不可信的地址，实际 %q", got)
	}

	// 客户端伪造最左值无效：代理追加的真实地址在最右边
	// 客户端自带 "X-Forwarded-For: 9.9.9.9"，可信代理追加 "198.51.100.7"
	r3 := loginReq("10.0.0.5:1234", "9.9.9.9, 198.51.100.7", "")
	if got := clientIP(r3, trusted); got != "198.51.100.7" {
		t.Fatalf("应取最右侧不可信地址（代理追加的那一跳），实际 %q", got)
	}

	// 对端不是可信代理 → 即使配了 trusted 也不能采信 XFF
	r4 := loginReq("203.0.113.9:1234", "198.51.100.7", "")
	if got := clientIP(r4, trusted); got != "203.0.113.9" {
		t.Fatalf("非可信对端的 XFF 不应被采信，实际 %q", got)
	}

	// 没有 XFF 时回落到 X-Real-IP
	r5 := loginReq("10.0.0.5:1234", "", "198.51.100.8")
	if got := clientIP(r5, trusted); got != "198.51.100.8" {
		t.Fatalf("应回落到 X-Real-IP，实际 %q", got)
	}
}
