package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"modles/internal/domain"
)

type announcement struct {
	Revision  int64  `json:"revision"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Published bool   `json:"published"`
	Read      bool   `json:"read"`
}

func (s *Server) announcement(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var a announcement
	err := s.st.DB().QueryRowContext(r.Context(), `SELECT a.revision,a.title,a.body,a.published,COALESCE(b.revision=a.revision,0)
 FROM portal_announcement a LEFT JOIN portal_announcement_reads b ON b.user_id=? WHERE a.id=1`, u.ID).Scan(&a.Revision, &a.Title, &a.Body, &a.Published, &a.Read)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.internalErr(w, r, err)
		return
	}
	if !a.Published && u.Role != domain.RoleAdmin {
		a = announcement{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, a)
}

func (s *Server) publishAnnouncement(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var in struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		Published *bool  `json:"published"`
	}
	if decodeJSON(r, &in) != nil || in.Published == nil {
		writeErr(w, 400, "invalid_request", "请指定公告发布状态")
		return
	}
	title, body := strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	var err error
	action := "withdraw_announcement"
	if *in.Published {
		if title == "" || body == "" || utf8.RuneCountInString(title) > 100 || utf8.RuneCountInString(body) > 4000 {
			writeErr(w, 400, "invalid_request", "请输入公告标题和正文，标题最多 100 字，正文最多 4000 字")
			return
		}
		action = "publish_announcement"
		_, err = s.st.DB().ExecContext(r.Context(), `INSERT INTO portal_announcement (id,revision,title,body,published) VALUES(1,1,?,?,1)
    ON DUPLICATE KEY UPDATE revision=revision+1,title=?,body=?,published=1`, title, body, title, body)
	} else {
		_, err = s.st.DB().ExecContext(r.Context(), "UPDATE portal_announcement SET published=0 WHERE id=1")
	}
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.audit(r, u, action, "announcement", 1, "")
	writeOK(w, map[string]bool{"ok": true})
}

func (s *Server) readAnnouncement(w http.ResponseWriter, r *http.Request, u *domain.ConsoleUser) {
	var in struct {
		Revision int64 `json:"revision"`
	}
	if decodeJSON(r, &in) != nil || in.Revision < 1 {
		writeErr(w, 400, "invalid_request", "公告版本无效")
		return
	}
	// A stale tab must never acknowledge a newer announcement.
	_, err := s.st.DB().ExecContext(r.Context(), `INSERT INTO portal_announcement_reads(user_id,revision)
 SELECT ?,a.revision FROM portal_announcement a WHERE a.id=1 AND a.published=1 AND a.revision=?
 ON DUPLICATE KEY UPDATE revision=GREATEST(portal_announcement_reads.revision,?)`, u.ID, in.Revision, in.Revision)
	if err != nil {
		s.internalErr(w, r, err)
		return
	}
	s.announcement(w, r, u)
}
