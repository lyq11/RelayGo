package clientip

import (
	"net"
	"net/http"
	"strings"
)

// FromRequest 取客户端 IP，用于登录限流与审计。
//
// 规则（F02）：
//   - 默认只信任 TCP 对端地址（q.Request.RemoteAddr 的主机部分，去掉端口）；
//   - 只有当 TCP 对端本身属于 server.trusted_proxies 时，才采信转发头；
//   - 采信转发头时从右往左跳过可信代理，取第一个不可信的地址（防止客户端伪造 XFF 最左值）。
//
// 不做任何 DNS 反查。
func FromRequest(r *http.Request, trusted []*net.IPNet) string {
	peer := remoteHost(r.RemoteAddr)
	if peer == "" {
		return ""
	}
	if !ipInNets(peer, trusted) {
		return peer
	}
	// 可信代理场景：优先 X-Forwarded-For（从右往左找第一个不可信地址）
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ip := strings.TrimSpace(parts[i])
			if ip == "" {
				continue
			}
			if !ipInNets(ip, trusted) {
				if parsed := normalizeIP(ip); parsed != "" {
					return parsed
				}
				return peer
			}
		}
	}
	if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" {
		if parsed := normalizeIP(xr); parsed != "" {
			return parsed
		}
	}
	return peer
}

func remoteHost(remoteAddr string) string {
	if remoteAddr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return normalizeIP(host)
	}
	return normalizeIP(remoteAddr)
}

func normalizeIP(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "[]")
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return ""
}

func ipInNets(ipStr string, nets []*net.IPNet) bool {
	if len(nets) == 0 {
		return false
	}
	ip := net.ParseIP(strings.Trim(strings.TrimSpace(ipStr), "[]"))
	if ip == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
