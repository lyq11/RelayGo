package outbound

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckIP(t *testing.T) {
	deny := Policy{}
	for _, ip := range []string{"100.64.0.1", "100.127.255.255", "100.100.100.200", "fd00:ec2::254", "127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.0.1", "169.254.169.254", "::1", "0.0.0.0"} {
		if err := deny.CheckIP(net.ParseIP(ip), "some-host.example.com"); err == nil {
			t.Errorf("%s 默认应被拒绝", ip)
		}
	}
	if err := deny.CheckIP(net.ParseIP("8.8.8.8"), "dns.google"); err != nil {
		t.Errorf("公网地址应放行: %v", err)
	}

	allowPrivate := Policy{AllowPrivate: true}
	if err := allowPrivate.CheckIP(net.ParseIP("127.0.0.1"), "localhost"); err != nil {
		t.Errorf("allow_private 时应允许回环: %v", err)
	}
	if err := allowPrivate.CheckIP(net.ParseIP("10.0.0.5"), "internal"); err != nil {
		t.Errorf("allow_private 时应允许内网: %v", err)
	}
	// 链路本地（云元数据）始终拒绝，即使 allow_private
	if err := allowPrivate.CheckIP(net.ParseIP("169.254.169.254"), "metadata"); err == nil {
		t.Errorf("云元数据地址即使 allow_private 也应拒绝")
	}

	byHost := Policy{AllowHosts: []string{"internal.example.com", "*.corp.local", "*"}}
	if err := byHost.CheckIP(net.ParseIP("10.0.0.5"), "internal.example.com"); err != nil {
		t.Errorf("白名单主机应放行私有地址: %v", err)
	}
	if err := byHost.CheckIP(net.ParseIP("10.0.0.5"), "api.corp.local"); err != nil {
		t.Errorf("通配白名单应放行: %v", err)
	}
	// 白名单命中主机后，即使其它策略为默认也放行
	if err := byHost.CheckIP(net.ParseIP("10.0.0.5"), "evil.com"); err != nil {
		t.Errorf("* 通配符应放行任意主机: %v", err)
	}
}

func TestHostAllowed(t *testing.T) {
	p := Policy{AllowHosts: []string{"api.example.com", "*.svc.local"}}
	cases := map[string]bool{
		"api.example.com":   true,
		"API.Example.com":   true,
		"a.svc.local":       true,
		"svc.local":         true,
		"b.a.svc.local":     true,
		"other.example.com": false,
		"evil-svc.local":    false,
		"":                  false,
	}
	for host, want := range cases {
		if got := p.HostAllowed(host); got != want {
			t.Errorf("HostAllowed(%q)=%v want %v", host, got, want)
		}
	}
}

func TestNewHTTPClientBlocksPrivateTarget(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer ts.Close()

	// 默认策略：127.0.0.1 被拒，且错误信息可读
	c := NewHTTPClient(Policy{}, time.Second)
	if _, err := c.Get(ts.URL); err == nil {
		t.Fatalf("默认策略应拒绝回环地址")
	} else if !strings.Contains(err.Error(), "出站策略") {
		t.Logf("拒绝错误信息: %v", err)
	}

	// allow_private 放行
	c2 := NewHTTPClient(Policy{AllowPrivate: true}, time.Second)
	resp, err := c2.Get(ts.URL)
	if err != nil {
		t.Fatalf("allow_private 时应能访问测试服务器: %v", err)
	}
	resp.Body.Close()
}

func TestRedirectHandling(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("final"))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same" {
			http.Redirect(w, r, "/ok", 302)
			return
		}
		if r.URL.Path == "/ok" {
			return
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	// 默认不跟随重定向
	c := NewHTTPClient(Policy{AllowPrivate: true}, time.Second)
	if _, err := c.Get(redirector.URL); err == nil {
		t.Fatalf("默认应拒绝跟随重定向")
	}

	// 显式开启后允许
	c2 := NewHTTPClient(Policy{AllowPrivate: true, AllowRedirects: true}, time.Second)
	if _, err := c2.Get(redirector.URL); err == nil {
		t.Fatal("cross-origin redirect allowed")
	}
	resp, err := c2.Get(redirector.URL + "/same")
	if err != nil {
		t.Fatalf("开启 allow_redirects 后应能跟随: %v", err)
	}
	resp.Body.Close()
}
