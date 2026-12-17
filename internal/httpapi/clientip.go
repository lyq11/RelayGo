package httpapi

import (
	addr "modles/internal/clientip"
	"net"
	"net/http"
)

func clientIP(r *http.Request, trusted []*net.IPNet) string { return addr.FromRequest(r, trusted) }
