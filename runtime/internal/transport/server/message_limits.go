package server

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func envLimit(name string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && v > 0 {
		return v
	}
	return def
}

func (d *Daemon) visitorMayWrite(r *http.Request) bool {
	e := embedUserOf(r.Context())
	if e == nil || !e.valid() {
		return true
	}
	if !publicFormLimiter.allow("vmsg:"+e.User, envLimit("FLUXRT_VISITOR_MESSAGES_PER_10MIN", 30), 10*time.Minute) {
		return false
	}
	// A secret key acts from the product's server, so all its customers share one
	// address: it is limited per key by the public API, not per address. Only this
	// daemon's own public API puts the principal in the context.
	if p := v1PrincipalOf(r.Context()); p != nil && p.Kind == v1Project && p.User != nil {
		return true
	}
	return publicFormLimiter.allow("vmsg-ip:"+clientIP(r), envLimit("FLUXRT_VISITOR_MESSAGES_PER_IP_HOUR", 200), time.Hour)
}

func (d *Daemon) customerMayWrite(owner, appID, sessionID, channel, key, customer string) bool {
	limit := envLimit("FLUXRT_CUSTOMER_MESSAGES_PER_HOUR", customerPerHourDefault)
	if n := d.customerHourlyLimit(context.Background(), owner); n > 0 {
		limit = n
	}
	if publicFormLimiter.allow("cmsg:"+channel+":"+owner+":"+key, limit, time.Hour) {
		return true
	}
	if d.logger != nil {
		d.logger.Warn("customer: too many messages, the agent pauses for this customer", "channel", channel, "session", sessionID)
	}
	d.deskNotice(owner, appID, sessionID, NoticeContactFlood, map[string]string{"contact": customer})
	return false
}

// customerPerHourDefault is how many messages a customer may send in an hour
// before the agent stops answering them for a while.
const customerPerHourDefault = 60
