// Package balance interprets bounded JSON responses without exposing credentials to scripts.
package balance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/arnodel/golua/lib/base"
	rt "github.com/arnodel/golua/runtime"
)

const MaxResponse = 128 << 10

type Config struct {
	Mode      string  `json:"mode"`
	Path      string  `json:"path"`
	Method    string  `json:"method"`
	Auth      string  `json:"auth"`
	Body      string  `json:"body"`
	Script    string  `json:"script"`
	Minutes   int     `json:"minutes"`
	Threshold float64 `json:"threshold"`
	Currency  string  `json:"currency"`
	Pause     bool    `json:"pause"`
}
type Info struct {
	Currency string `json:"currency"`
	Total    string `json:"total_balance"`
	Granted  string `json:"granted_balance,omitempty"`
	Paid     string `json:"topped_up_balance,omitempty"`
}
type Result struct {
	Available bool   `json:"is_available"`
	Infos     []Info `json:"balance_infos"`
}

var currency = regexp.MustCompile("^[A-Z]{3,8}$")
var errFormat = errors.New("余额格式无效，请检查金额和币种")

func number(s string) (float64, error) {
	v, e := strconv.ParseFloat(s, 64)
	if e != nil || len(s) > 40 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errFormat
	}
	return v, nil
}
func (c Config) Low(r Result) bool {
	if !r.Available {
		return true
	}
	for _, x := range r.Infos {
		v, _ := number(x.Total)
		if x.Currency == c.Currency && v <= c.Threshold {
			return true
		}
	}
	return false
}
func (c Config) Validate() error {
	if c.Mode == "off" {
		return nil
	}
	if c.Minutes < 0 || c.Minutes > 1440 || c.Threshold < 0 || !currency.MatchString(c.Currency) {
		return errors.New("请检查币种、阈值和刷新间隔")
	}
	if c.Pause && c.Minutes == 0 {
		return errors.New("自动暂停必须同时开启定时刷新")
	}
	if c.Mode == "deepseek" {
		return nil
	}
	if c.Mode != "lua" || len(c.Path) > 1024 || !strings.HasPrefix(c.Path, "/") || strings.HasPrefix(c.Path, "//") || strings.ContainsAny(c.Path, "#\\\r\n") {
		return errors.New("请填写以 / 开头的站内路径")
	}
	if c.Method != "GET" && c.Method != "POST" || c.Auth != "bearer" && c.Auth != "x-api-key" && c.Auth != "none" {
		return errors.New("请求或认证方式无效")
	}
	if len(c.Body) > 8192 || c.Body != "" && (c.Method != "POST" || !json.Valid([]byte(c.Body))) {
		return errors.New("POST 请求体必须是有效 JSON，最多 8 KiB")
	}
	_, err := run(c.Script, nil, true)
	return err
}
func Parse(c Config, body []byte) (Result, error) {
	var r Result
	if len(body) > MaxResponse {
		return r, errors.New("余额响应超过 128 KiB")
	}
	if c.Mode == "deepseek" {
		var data struct {
			Available *bool  `json:"is_available"`
			Infos     []Info `json:"balance_infos"`
		}
		if json.Unmarshal(body, &data) != nil || data.Available == nil || len(data.Infos) == 0 || len(data.Infos) > 8 {
			return r, errors.New("DeepSeek 余额响应格式错误")
		}
		r = Result{*data.Available, data.Infos}
	} else if c.Mode == "lua" {
		var input any
		if json.Unmarshal(body, &input) != nil {
			return r, errors.New("上游未返回有效 JSON")
		}
		var err error
		r, err = run(c.Script, input, false)
		if err != nil {
			return Result{}, err
		}
	} else {
		return r, errors.New("未开启余额查询")
	}
	for _, x := range r.Infos {
		if !currency.MatchString(x.Currency) || x.Total == "" {
			return Result{}, errFormat
		}
		for _, s := range []string{x.Total, x.Granted, x.Paid} {
			if s != "" {
				if _, err := number(s); err != nil {
					return Result{}, err
				}
			}
		}
	}
	return r, nil
}
func luaValue(v any, depth int, left *int) rt.Value {
	*left--
	if depth > 40 || *left < 0 {
		panic("input limits")
	}
	switch x := v.(type) {
	case float64:
		return rt.FloatValue(x)
	case string:
		return rt.StringValue(x)
	case bool:
		return rt.BoolValue(x)
	case []any:
		t := rt.NewTable()
		for i, w := range x {
			t.Set(rt.IntValue(int64(i+1)), luaValue(w, depth+1, left))
		}
		return rt.TableValue(t)
	case map[string]any:
		t := rt.NewTable()
		for k, w := range x {
			t.Set(rt.StringValue(k), luaValue(w, depth+1, left))
		}
		return rt.TableValue(t)
	default:
		return rt.NilValue
	}
}
func run(script string, input any, compileOnly bool) (out Result, err error) {
	if len(script) > 8192 || strings.TrimSpace(script) == "" {
		return out, errors.New("请提供 1–8192 字节的 Lua 脚本")
	}
	defer func() {
		if recover() != nil {
			out = Result{}
			err = errors.New("Lua 执行失败或输入过于复杂")
		}
	}()
	r := rt.New(io.Discard)
	defer r.Close(&err)
	// Scripts only see the private environment below, never _G or loaders.
	base.Load(r)
	th := r.MainThread()
	_, err = th.CallContext(rt.RuntimeContextDef{HardLimits: rt.RuntimeResources{Cpu: 100000, Memory: 2 << 20, Millis: 100}}, func() error {
		env := rt.NewTable()
		for _, name := range []string{"tonumber", "tostring", "type", "ipairs", "pairs", "assert"} {
			k := rt.StringValue(name)
			env.Set(k, r.GlobalEnv().Get(k))
		}
		left := 8192
		env.Set(rt.StringValue("data"), luaValue(input, 0, &left))
		chunk, e := r.CompileAndLoadLuaChunk("balance", []byte(script), rt.TableValue(env))
		if e != nil {
			return fmt.Errorf("Lua 编译失败: %.160s", e.Error())
		}
		if compileOnly {
			return nil
		}
		val, e := rt.Call1(th, rt.FunctionValue(chunk))
		if e != nil {
			return errors.New("Lua 执行失败，请检查 data 字段及运算")
		}
		t, ok := val.TryTable()
		if !ok {
			return errors.New("Lua 必须返回包含 balance 和 currency 的表")
		}
		get := func(k string) rt.Value { return t.Get(rt.StringValue(k)) }
		total, _ := get("balance").ToString()
		amount, e := number(total)
		if e != nil {
			return errFormat
		}
		unit, _ := get("currency").TryString()
		available := amount > 0
		if value := get("available"); !value.IsNil() {
			available, ok = value.TryBool()
			if !ok {
				return errors.New("available 必须是布尔值")
			}
		}
		out = Result{available, []Info{{Currency: unit, Total: total}}}
		return nil
	})
	if err != nil {
		var term rt.ContextTerminationError
		if errors.As(err, &term) {
			err = errors.New("Lua 超出执行时间、指令或内存限制")
		}
	}
	return
}
