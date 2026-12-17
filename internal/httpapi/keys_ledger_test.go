package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"modles/internal/auth"
	"modles/internal/domain"
)

func TestParseUSDToMicro(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		err  bool
	}{
		{"10", 10_000_000, false},
		{"0.5", 500_000, false},
		{"0.000001", 1, false},
		{"-1.25", -1_250_000, false},
		{" 2.5 ", 2_500_000, false},
		{".5", 500_000, false},
		{"0.1234567", 123_456, false}, // 超出 6 位截断
		{"", 0, true},
		{"abc", 0, true},
		{"9223372036854.775807", 9223372036854775807, false},
		{"9223372036854.775808", 0, true},
		{"-9223372036855", 0, true},
		{"++2", 0, true},
		{".", 0, true},
		{"1.2.3", 0, true},
		{"-", 0, true},
	}
	for _, c := range cases {
		got, err := parseUSDToMicro(c.in)
		if c.err {
			if err == nil {
				t.Errorf("parseUSDToMicro(%q) 应返回错误，实际 %d", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("parseUSDToMicro(%q)=%d,%v want %d", c.in, got, err, c.want)
		}
	}
}

func apiDo(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func loginToken(t *testing.T, baseURL, username, password string) string {
	t.Helper()
	data := map[string]string{"username": username, "password": password}
	if username == "admin" {
		data["entry"] = auth.AdminEntry("integration-test-jwt-secret-0123456789abcdef")
	}
	code, out := apiDo(t, http.MethodPost, baseURL+"/api/v1/auth/login", "", data)
	if code != http.StatusOK {
		t.Fatalf("登录失败: %d %v", code, out)
	}
	token, _ := out["token"].(string)
	if token == "" {
		t.Fatalf("登录响应缺少 token: %v", out)
	}
	return token
}

func jsonInt64(m map[string]any, key string) int64 {
	if v, ok := m[key].(float64); ok {
		return int64(v)
	}
	return -1
}

func TestTopUpAndLedgerAPI(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	ctx := context.Background()
	acc := &domain.Account{Name: "预付费账户", Slug: "prepaid-acc", Status: 1}
	if err := st.CreateAccount(ctx, acc); err != nil {
		t.Fatalf("创建账户失败: %v", err)
	}
	_, prefix, last4, hash, err := auth.GenerateAPIKey("test-pepper", "sk-ml-")
	if err != nil {
		t.Fatalf("生成 key 失败: %v", err)
	}
	k := &domain.APIKey{
		AccountID: acc.ID, Name: "预付费 Key", KeyPrefix: prefix, KeyLast4: last4, KeyHash: hash,
		Enabled: true, AllowedAllBindings: true,
	}
	if err := st.CreateKey(ctx, k, nil); err != nil {
		t.Fatalf("创建 Key 失败: %v", err)
	}

	token := loginToken(t, ts.URL, "admin", "password12345")

	// 充值 $1.5
	code, out := apiDo(t, http.MethodPost, ts.URL+"/api/v1/accounts/"+itoa(int(acc.ID))+"/topup", token,
		map[string]any{"amount_usd": "1.5", "note": "首充"})
	if code != http.StatusOK {
		t.Fatalf("充值应成功，实际 %d: %v", code, out)
	}
	if got := jsonInt64(out, "balance_micro"); got != 1_500_000 {
		t.Fatalf("充值后余额应为 1500000，实际 %d", got)
	}

	// 扣减超过余额 → 400 insufficient_balance
	code, out = apiDo(t, http.MethodPost, ts.URL+"/api/v1/accounts/"+itoa(int(acc.ID))+"/topup", token,
		map[string]any{"amount_micro": -2_000_000})
	if code != http.StatusBadRequest {
		t.Fatalf("超扣应返回 400，实际 %d: %v", code, out)
	}
	e, _ := out["error"].(map[string]any)
	if e["code"] != "insufficient_balance" {
		t.Fatalf("错误码应为 insufficient_balance: %v", out)
	}

	// 再扣 $0.5 → 余额 $1
	code, out = apiDo(t, http.MethodPost, ts.URL+"/api/v1/accounts/"+itoa(int(acc.ID))+"/topup", token,
		map[string]any{"amount_micro": -500_000, "note": "人工调整"})
	if code != http.StatusOK || jsonInt64(out, "balance_micro") != 1_000_000 {
		t.Fatalf("扣减后余额应为 1000000，实际 %d: %v", code, out)
	}

	// 账本：2 条，倒序，第一条为 adjust
	code, out = apiDo(t, http.MethodGet, ts.URL+"/api/v1/accounts/"+itoa(int(acc.ID))+"/ledger", token, nil)
	if code != http.StatusOK {
		t.Fatalf("查询账本失败: %d %v", code, out)
	}
	if jsonInt64(out, "balance_micro") != 1_000_000 {
		t.Fatalf("账本接口应返回当前余额，实际 %v", out["balance_micro"])
	}
	if jsonInt64(out, "total") != 2 {
		t.Fatalf("账本应有 2 条，实际 %v", out["total"])
	}
	items, _ := out["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items 长度不正确: %v", items)
	}
	first, _ := items[0].(map[string]any)
	if first["reason"] != "adjust" || jsonInt64(first, "delta_micro") != -500_000 {
		t.Fatalf("最新账本条目应为 adjust -500000: %v", first)
	}
	if jsonInt64(first, "balance_after_micro") != 1_000_000 {
		t.Fatalf("账本应带余额快照: %v", first)
	}

	// 金额为 0 → 400
	code, _ = apiDo(t, http.MethodPost, ts.URL+"/api/v1/accounts/"+itoa(int(acc.ID))+"/topup", token,
		map[string]any{"amount_micro": 0})
	if code != http.StatusBadRequest {
		t.Fatalf("金额为 0 应返回 400，实际 %d", code)
	}
}
