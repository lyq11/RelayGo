package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"modles/internal/auth"
	"modles/internal/balance"
	"modles/internal/domain"
)

type balanceState struct {
	SiteID  int64           `json:"site_id"`
	Config  balance.Config  `json:"config"`
	Result  *balance.Result `json:"result"`
	Success *time.Time      `json:"success_at"`
	Checked *time.Time      `json:"checked_at"`
	Failure string          `json:"failure"`
	Paused  bool            `json:"paused"`
	Low     bool            `json:"low"`
}

func (s *Server) registerBalances(m *http.ServeMux) {
	m.HandleFunc("POST /api/v1/site-balances/preview", s.authed(true, s.balancePreview))
	m.HandleFunc("GET /api/v1/site-balances", s.authed(true, s.balances))
	m.HandleFunc("PUT /api/v1/sites/{id}/balance", s.authed(true, s.balanceConfig))
	m.HandleFunc("POST /api/v1/sites/{id}/balance/test", s.authed(true, s.balanceConfig))
	m.HandleFunc("POST /api/v1/sites/{id}/balance/refresh", s.authed(true, s.refreshBalance))
	m.HandleFunc("GET /api/v1/sites/{id}/balance/history", s.authed(true, s.balanceHistory))
}
func (s *Server) balances(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	rows, err := s.st.DB().QueryContext(r.Context(), "SELECT site_id,config,result,success_at,checked_at,failure,paused FROM site_balances")
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	defer rows.Close()
	list := []balanceState{}
	for rows.Next() {
		var st balanceState
		var cfg, res []byte
		if err = rows.Scan(&st.SiteID, &cfg, &res, &st.Success, &st.Checked, &st.Failure, &st.Paused); err == nil {
			err = json.Unmarshal(cfg, &st.Config)
		}
		if err == nil && res != nil {
			err = json.Unmarshal(res, &st.Result)
		}
		if err != nil {
			s.internalErr(w, r, err)
			return
		}
		if st.Result != nil {
			st.Low = st.Config.Low(*st.Result)
		}
		list = append(list, st)
	}
	if err = rows.Err(); err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list})
}
func (s *Server) balanceHistory(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid", "站点编号无效")
		return
	}
	rows, err := s.st.DB().QueryContext(r.Context(), "SELECT checked_at,result FROM site_balance_history WHERE site_id=? ORDER BY id DESC LIMIT 30", id)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var at time.Time
		var data []byte
		if err = rows.Scan(&at, &data); err != nil {
			s.internalErr(w, r, err)
			return
		}
		list = append(list, map[string]any{"at": at, "result": json.RawMessage(data)})
	}
	if err = rows.Err(); err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]any{"items": list})
}
func endpoint(site *domain.Site, c balance.Config) (string, error) {
	base, err := url.Parse(site.BaseURL)
	if err != nil || base.User != nil || base.Hostname() == "" {
		return "", errors.New("无效站点地址")
	}
	if c.Mode == "deepseek" {
		if !strings.EqualFold(base.Host, "api.deepseek.com") || base.Scheme != "https" {
			return "", errors.New("DeepSeek 官方模式仅支持 https://api.deepseek.com，请检查站点地址")
		}
		return "https://api.deepseek.com/user/balance", nil
	}
	path, err := url.ParseRequestURI(c.Path)
	if err != nil || path.IsAbs() || path.Host != "" || !strings.HasPrefix(path.Path, "/") {
		return "", errors.New("余额接口必须是当前站点下的路径")
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = path.Path, path.RawPath, path.RawQuery, ""
	return base.String(), nil
}
func (s *Server) balanceConfig(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid", "站点编号无效")
		return
	}
	site, err := s.st.GetSite(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, r, err, "站点")
		return
	}
	var in struct {
		Config balance.Config  `json:"config"`
		Sample json.RawMessage `json:"sample"`
	}
	if decodeJSON(r, &in) != nil {
		writeErr(w, 400, "invalid", "请求格式错误")
		return
	}
	c := in.Config
	if c.Mode == "off" {
		c = balance.Config{Mode: "off"}
	}
	if c.Mode == "deepseek" {
		c.Path = "/user/balance"
		c.Auth = "bearer"
		c.Method = "GET"
		c.Script = ""
		c.Body = ""
	}
	if err = c.Validate(); err != nil {
		writeErr(w, 400, "invalid", err.Error())
		return
	}
	if r.Method == "POST" {
		var result balance.Result
		if len(in.Sample) > 0 {
			result, err = balance.Parse(c, in.Sample)
		} else if c.Mode != "off" {
			result, err = s.queryBalance(r.Context(), site, c)
		} else {
			err = errors.New("请先选择查询方式")
		}
		if err != nil {
			writeErr(w, 400, "balance_failed", err.Error())
			return
		}
		writeOK(w, result)
		return
	}
	if c.Mode != "off" {
		if _, err = endpoint(site, c); err != nil {
			writeErr(w, 400, "invalid", err.Error())
			return
		}
	}
	cfg, _ := json.Marshal(c)
	_, err = s.st.DB().ExecContext(r.Context(), `INSERT INTO site_balances(site_id,config,interval_min,due) VALUES(?,?,?,IF(?=0,NULL,NOW()))
 ON DUPLICATE KEY UPDATE revision=revision+1,config=?,interval_min=?,due=IF(?=0,NULL,NOW()),result=IF(?,NULL,result),success_at=IF(?,NULL,success_at),checked_at=IF(?,NULL,checked_at),failure=IF(?,'',failure),paused=IF(?,paused,0)`, id, cfg, c.Minutes, c.Minutes, cfg, c.Minutes, c.Minutes, c.Mode == "off", c.Mode == "off", c.Mode == "off", c.Mode == "off", c.Pause)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, "balance_config", "site", id, c.Mode)
	writeOK(w, map[string]bool{"ok": true})
}
func (s *Server) queryBalance(ctx context.Context, site *domain.Site, c balance.Config) (balance.Result, error) {
	var zero balance.Result
	target, err := endpoint(site, c)
	if err != nil {
		return zero, err
	}
	if err = s.validateSiteURL(target); err != nil {
		return zero, errors.New("站点地址被出站策略拒绝")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, c.Method, target, bytes.NewBufferString(c.Body))
	if err != nil {
		return zero, errors.New("无法创建余额请求")
	}
	req.Header.Set("Accept", "application/json")
	if c.Method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Auth != "none" {
		key, err := auth.Decrypt(s.aesKey, site.APIKeyEnc)
		if err != nil || len(key) == 0 {
			return zero, errors.New("站点密钥缺失或无法解密")
		}
		if c.Auth == "x-api-key" {
			req.Header.Set("x-api-key", string(key))
		} else {
			req.Header.Set("Authorization", "Bearer "+string(key))
		}
	}
	resp, err := s.probeClient.Do(req)
	if err != nil {
		return zero, errors.New("连接失败、重定向被拒绝或请求超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return zero, fmt.Errorf("上游返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, balance.MaxResponse+1))
	if err != nil {
		return zero, errors.New("余额响应读取失败")
	}
	return balance.Parse(c, data)
}
func (s *Server) refreshBalance(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "invalid", "站点编号无效")
		return
	}
	if err = s.pollBalance(r.Context(), id, false); err != nil {
		s.internalErr(w, r, err)
		return
	}
	writeOK(w, map[string]bool{"ok": true})
}
func (s *Server) pollBalance(ctx context.Context, id int64, scheduled bool) error {
	db := s.st.DB()
	var rev int64
	var raw []byte
	if err := db.QueryRowContext(ctx, "SELECT revision,config FROM site_balances WHERE site_id=?", id).Scan(&rev, &raw); err != nil {
		return err
	}
	var cfg balance.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	if cfg.Mode == "off" {
		return nil
	}
	// A new refresh or edit invalidates older in-flight results, even on another node.
	q := "UPDATE site_balances SET revision=revision+1,due=IF(interval_min=0,NULL,DATE_ADD(NOW(),INTERVAL interval_min MINUTE)) WHERE site_id=? AND revision=?"
	if scheduled {
		q += " AND due<=NOW()"
	}
	res, err := db.ExecContext(ctx, q, id, rev)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	site, err := s.st.GetSite(ctx, id)
	if err != nil {
		return err
	}
	result, err := s.queryBalance(ctx, site, cfg)
	if err != nil {
		_, err = db.ExecContext(ctx, "UPDATE site_balances SET checked_at=NOW(),failure=? WHERE site_id=? AND revision=?", err.Error(), id, rev+1)
		return err
	}
	data, _ := json.Marshal(result)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err = tx.ExecContext(ctx, "UPDATE site_balances SET checked_at=NOW(),success_at=NOW(),result=?,failure='',paused=? WHERE site_id=? AND revision=?", data, cfg.Pause && !result.Available, id, rev+1)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO site_balance_history(site_id,result) VALUES(?,?)", id, data); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM site_balance_history WHERE site_id=? AND id < (SELECT cutoff FROM (SELECT id AS cutoff FROM site_balance_history WHERE site_id=? ORDER BY id DESC LIMIT 1 OFFSET 29) x)", id, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Server) MonitorBalances(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for i := 0; i < 20; i++ {
			var id int64
			err := s.st.DB().QueryRowContext(ctx, "SELECT b.site_id FROM site_balances b JOIN sites s ON s.id=b.site_id WHERE b.due<=NOW() AND s.enabled=1 ORDER BY b.due LIMIT 1").Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err == nil {
				err = s.pollBalance(ctx, id, true)
			}
			if err != nil {
				s.log.Error("余额监控失败", "site_id", id, "err", err)
				break
			}
		}
	}
}

func (s *Server) balancePreview(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var in struct {
		Script string          `json:"script"`
		Sample json.RawMessage `json:"sample"`
	}
	if decodeJSON(r, &in) != nil || len(in.Sample) == 0 {
		writeErr(w, 400, "invalid", "请提供 Lua 脚本和 JSON 样例")
		return
	}
	result, err := balance.Parse(balance.Config{Mode: "lua", Script: in.Script}, in.Sample)
	if err != nil {
		writeErr(w, 400, "invalid", err.Error())
		return
	}
	writeOK(w, result)
}
