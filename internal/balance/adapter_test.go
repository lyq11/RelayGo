package balance

import (
	"strings"
	"testing"
)

func TestLua(t *testing.T) {
	cfg := Config{Mode: "lua", Script: `return {balance=tonumber(data.items[1].remaining)/100,currency="USD"}`}
	v, e := Parse(cfg, []byte(`{"items":[{"remaining":"1250"}]}`))
	if e != nil || !v.Available || v.Infos[0].Total != "12.5" {
		t.Fatal(v, e)
	}
	for _, code := range []string{"while true do end", "local x='x';for i=1,40 do x=x..x end", "return os.time()", "return io.open('a')", "return require('http')", "return {balance=0/0,currency='USD'}", "return {balance=1/0,currency='USD'}", "return {}", "broken ("} {
		cfg.Script = code
		if _, err := Parse(cfg, []byte("{}")); err == nil {
			t.Fatal(code)
		}
	}
	if _, err := Parse(cfg, []byte(strings.Repeat("x", MaxResponse+1))); err == nil {
		t.Fatal("size")
	}
}
func TestDeepSeek(t *testing.T) {
	cfg := Config{Mode: "deepseek", Currency: "CNY", Threshold: 10}
	r, err := Parse(cfg, []byte(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"8.25","topped_up_balance":"6","granted_balance":"2.25"},{"currency":"USD","total_balance":"12"}]}`))
	if err != nil || len(r.Infos) != 2 || !cfg.Low(r) {
		t.Fatal(err, r)
	}
}
