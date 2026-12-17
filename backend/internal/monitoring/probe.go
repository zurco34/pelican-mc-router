package monitoring

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"
)

func (s *Service) check(ctx context.Context, t Target, cfg Config) Result {
	r := unknown(t.ID, t.Name, "pending")
	r.fingerprint = fingerprint(t)
	r.Stale = t.Stale
	if !t.Enabled {
		r.Reason = "disabled"
		return r
	}
	if ctx.Err() != nil {
		r.Reason = "cycle_timeout"
		return r
	}
	scanCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	r.CheckedAt = time.Now().UTC()
	if t.Port < 1 || t.Port > 65535 || len(t.Host) > 253 {
		r.Reason = "invalid_destination"
		return r
	}
	pinned, err := s.policy.Resolve(ctx, t.Host)
	if err == nil && t.Restricted {
		if s.manual == nil {
			err = errors.New("manual policy unavailable")
		} else {
			if t.AuthorizationHost != "" {
				_, err = s.manual.Resolve(ctx, t.AuthorizationHost)
			}
			if err == nil {
				_, err = s.manual.Resolve(ctx, pinned)
			}
		}
	}
	ip, parseErr := netip.ParseAddr(pinned)
	if err != nil || parseErr != nil || ip.Zone() != "" {
		if scanCtx.Err() != nil {
			r.CheckedAt = time.Time{}
			r.Reason = "cycle_timeout"
			return r
		}
		r.Reason = "policy_denied"
		r.DNS = s.dns(ctx, t.Domains, cfg)
		return r
	}
	start := time.Now()
	conn, err := s.dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(t.Port)))
	if err != nil {
		if ctx.Err() != nil {
			r.Reason = "connect_timeout"
		} else {
			r.Reason = "connect_failed"
		}
		r.State = "offline"
		r.TCP = "failed"
		if scanCtx.Err() != nil {
			r.CheckedAt = time.Time{}
			r.State = "unknown"
			r.TCP = "unknown"
			r.Reason = "cycle_timeout"
		}
		r.DNS = s.dns(ctx, t.Domains, cfg)
		return r
	}
	r.TCP = "reachable"
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	host := t.Host
	if len(t.Domains) > 0 {
		host = t.Domains[0]
	}
	response, err := status(conn, host, t.Port)
	stop()
	_ = conn.Close()
	if err != nil {
		if scanCtx.Err() != nil {
			r.CheckedAt = time.Time{}
			r.Reason = "cycle_timeout"
			return r
		}
		r.Reason = "status_failed"
		r.Minecraft = "failed"
	} else {
		r.State = "online"
		r.Reason = "java_status"
		r.Minecraft = "responded"
		r.Version = response.Version.Name
		r.Players = response.Players.Online
		r.MaxPlayers = response.Players.Max
		ms := time.Since(start).Milliseconds()
		r.LatencyMS = &ms
	}
	r.DNS = s.dns(ctx, t.Domains, cfg)
	return r
}
