// Package outbound 实现网关访问上游站点时的统一出站策略：
//   - 目标地址限制：默认拒绝回环/内网/链路本地（含云元数据 169.254.169.254）地址，
//     命中 allow_hosts 白名单的主机或显式开启 allow_private 才放行；
//   - DNS 解析后逐 IP 校验，避免 "解析到内网" 的绕过；
//   - 重定向默认拒绝（开启后也只跟随通过策略校验的目标）。
//
// 中转（relay）与站点探测（httpapi）共用同一策略，避免出现只在一个入口生效的缺口。
package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// Policy 出站策略。
type Policy struct {
	AllowPrivate   bool
	AllowHosts     []string
	AllowRedirects bool
}

// ErrBlocked 表示目标被出站策略拒绝。
var ErrBlocked = errors.New("目标地址被出站策略拒绝")

// HostAllowed 判断主机是否命中白名单（精确、*.suffix 或 *）。
func (p Policy) HostAllowed(host string) bool {
	host = strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if host == "" {
		return false
	}
	for _, raw := range p.AllowHosts {
		pat := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case pat == "":
			continue
		case pat == "*":
			return true
		case strings.HasPrefix(pat, "*."):
			suf := pat[1:] // ".example.com"
			if strings.HasSuffix(host, suf) || host == suf[1:] {
				return true
			}
		default:
			if host == pat {
				return true
			}
		}
	}
	return false
}

// CheckIP 校验一个解析后的 IP 是否允许访问。
func (p Policy) CheckIP(ip net.IP, host string) error {
	if ip == nil {
		return fmt.Errorf("%w: 无效 IP", ErrBlocked)
	}
	if ip.Equal(net.ParseIP("169.254.169.254")) || ip.Equal(net.ParseIP("fd00:ec2::254")) || ip.Equal(net.ParseIP("100.100.100.200")) {
		return fmt.Errorf("%w: 禁止访问云元数据", ErrBlocked)
	}
	if p.HostAllowed(host) {
		return nil
	}
	if ip.IsUnspecified() {
		return fmt.Errorf("%w: %s 是未指定地址", ErrBlocked, ip)
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return fmt.Errorf("%w: %s 属于链路本地/组播地址（含云元数据地址）", ErrBlocked, ip)
	}
	v4 := ip.To4()
	shared := v4 != nil && v4[0] == 100 && v4[1]&192 == 64
	if shared || ip.IsLoopback() || ip.IsPrivate() {
		if !p.AllowPrivate {
			return fmt.Errorf("%w: %s 属于回环/内网地址（如为自建上游，请开启 outbound.allow_private 或把主机加入 outbound.allow_hosts）", ErrBlocked, ip)
		}
	}
	return nil
}

// CheckHost 保存站点时的静态校验（不解析 DNS；字面量 IP 直接判定）。
func (p Policy) CheckHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("主机名为空")
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return p.CheckIP(ip, host)
	}
	if p.HostAllowed(host) || p.AllowPrivate {
		return nil
	}
	return nil
}

// NewHTTPClient 按策略构造出站 http.Client（不设整体 Timeout，由调用方用 context 控制）。
func NewHTTPClient(p Policy, connectTimeout time.Duration) *http.Client {
	if connectTimeout <= 0 {
		connectTimeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		// 不使用环境代理：代理会让目标 IP 校验失效（实际连接的是代理）。
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("无法解析主机 %s", host)
			}
			var lastErr error
			for _, i := range ips {
				if verr := p.CheckIP(i.IP, host); verr != nil {
					lastErr = verr
					continue
				}
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(i.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			if lastErr == nil {
				lastErr = fmt.Errorf("%w: %s", ErrBlocked, host)
			}
			return nil, lastErr
		},
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   128,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if !p.AllowRedirects {
				return fmt.Errorf("%w: 上游返回重定向，默认不跟随（可开启 outbound.allow_redirects）", ErrBlocked)
			}
			if len(via) > 0 && (req.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(req.URL.Host, via[0].URL.Host) || req.URL.User != nil) {
				return fmt.Errorf("%w: 禁止跨源重定向", ErrBlocked)
			}
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			return p.CheckHost(req.URL.Hostname())
		},
	}
}
