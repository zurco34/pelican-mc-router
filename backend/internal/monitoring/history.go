package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const bucketSeconds = 300
const maxHistoryRows = 250000

var ErrHistoryRange = errors.New("unsupported monitoring history range")

type HistoryStore struct {
	db        *sql.DB
	retention time.Duration
}

func NewHistoryStore(db *sql.DB, days int) (*HistoryStore, error) {
	if days < 1 || days > 30 {
		return nil, errors.New("monitoring retention must be between 1 and 30 days")
	}
	return &HistoryStore{db: db, retention: time.Duration(days) * 24 * time.Hour}, nil
}

type HistoryPoint struct {
	From              time.Time `json:"from"`
	Online            int64     `json:"online"`
	Offline           int64     `json:"offline"`
	Unknown           int64     `json:"unknown"`
	Players           *float64  `json:"players"`
	LatencyMS         *float64  `json:"latency_ms"`
	Availability      *float64  `json:"availability_percent"`
	OutageSeconds     int64     `json:"outage_seconds"`
	RoutingFailures   int64     `json:"routing_failures"`
	DiscoveryFailures int64     `json:"discovery_failures"`
}

type HistoryReport struct {
	Range         string         `json:"range"`
	Points        []HistoryPoint `json:"points"`
	RetentionDays int            `json:"retention_days"`
	LastSuccess   *time.Time     `json:"last_success"`
	LastFailure   *time.Time     `json:"last_failure"`
	UptimeSeconds *int64         `json:"uptime_seconds"`
}

func (s *HistoryStore) record(ctx context.Context, values []Result, interval time.Duration, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, value := range values {
		if value.CheckedAt.IsZero() || value.Reason == "cycle_timeout" || value.ID == "" {
			continue
		}
		if err := s.recordObservation(ctx, tx, value, interval); err != nil {
			return err
		}
	}
	if err := s.prune(ctx, tx, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *HistoryStore) recordObservation(ctx context.Context, tx *sql.Tx, r Result, interval time.Duration) error {
	checked := r.CheckedAt.Unix()
	var prior, since, lastSuccess, lastFailure int64
	var state, target string
	err := tx.QueryRowContext(ctx, `SELECT checked_at,state,state_since,last_success,last_failure,target_fingerprint FROM monitoring_latest WHERE server_id=?`, r.ID).
		Scan(&prior, &state, &since, &lastSuccess, &lastFailure, &target)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if checked <= prior {
		return nil
	}
	gap := checked - prior
	continuous := target == r.fingerprint && gap <= int64(2*interval/time.Second)
	if target != r.fingerprint {
		lastSuccess, lastFailure = 0, 0
	}
	if !continuous || r.State != state {
		since = checked
	}
	online, offline, unknown, outage := 0, 0, 0, int64(0)
	switch r.State {
	case "online":
		online = 1
		lastSuccess = checked
	case "offline":
		offline = 1
		lastFailure = checked
		if continuous && state == "offline" {
			outage = gap
		}
	default:
		unknown = 1
	}
	var players, latency int64
	var ps, ls int
	if r.Players != nil {
		players = int64(*r.Players)
		ps = 1
	}
	if r.LatencyMS != nil {
		latency = *r.LatencyMS
		ls = 1
	}
	routing := 0
	if r.RouteState == "missing" || r.RouteState == "mismatch" {
		routing = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO monitoring_buckets
  (server_id,bucket,online,offline,unknown,players_sum,players_samples,latency_sum,latency_samples,outage_seconds,routing_failures)
  VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(server_id,bucket) DO UPDATE SET
  online=online+excluded.online,offline=offline+excluded.offline,unknown=unknown+excluded.unknown,
  players_sum=players_sum+excluded.players_sum,players_samples=players_samples+excluded.players_samples,
  latency_sum=latency_sum+excluded.latency_sum,latency_samples=latency_samples+excluded.latency_samples,
  outage_seconds=outage_seconds+excluded.outage_seconds,routing_failures=routing_failures+excluded.routing_failures`,
		r.ID, checked/bucketSeconds*bucketSeconds, online, offline, unknown, players, ps, latency, ls, outage, routing); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO monitoring_latest VALUES(?,?,?,?,?,?,?)
  ON CONFLICT(server_id) DO UPDATE SET target_fingerprint=excluded.target_fingerprint,checked_at=excluded.checked_at,
  state=excluded.state,state_since=excluded.state_since,last_success=excluded.last_success,last_failure=excluded.last_failure`,
		r.ID, r.fingerprint, checked, r.State, since, lastSuccess, lastFailure)
	return err
}

func (s *HistoryStore) prune(ctx context.Context, tx *sql.Tx, now time.Time) error {
	cutoff := now.Add(-s.retention).Unix() / bucketSeconds * bucketSeconds
	if _, err := tx.ExecContext(ctx, `DELETE FROM monitoring_buckets WHERE bucket < ?`, cutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM monitoring_latest WHERE checked_at < ?`, cutoff); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM monitoring_buckets WHERE (bucket,server_id) <
  (SELECT bucket,server_id FROM monitoring_buckets ORDER BY bucket DESC,server_id DESC LIMIT 1 OFFSET ?)`, maxHistoryRows-1)
	return err
}

// RecordOperational stores aggregate counts only. No server, route or panel
// identity is needed to graph discovery and reconciliation failures.
func (s *HistoryStore) RecordOperational(ctx context.Context, when time.Time, routing, discovery bool) error {
	if !routing && !discovery {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO monitoring_buckets (server_id,bucket,routing_failures,discovery_failures)
  VALUES('',?,?,?) ON CONFLICT(server_id,bucket) DO UPDATE SET routing_failures=routing_failures+excluded.routing_failures,
  discovery_failures=discovery_failures+excluded.discovery_failures`, when.Unix()/bucketSeconds*bucketSeconds, routing, discovery)
	return err
}

func (s *HistoryStore) History(ctx context.Context, id, window, targetKey string, interval time.Duration, now time.Time) (HistoryReport, error) {
	durations := map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}
	steps := map[string]int64{"1h": 300, "24h": 900, "7d": 7200, "30d": 21600}
	span, ok := durations[window]
	if !ok {
		return HistoryReport{}, ErrHistoryRange
	}
	step := steps[window]
	first := now.Add(-span).Unix() / step * step
	last := now.Unix() / step * step
	result := HistoryReport{Range: window, RetentionDays: int(s.retention / (24 * time.Hour)), Points: make([]HistoryPoint, (last-first)/step+1)}
	for i := range result.Points {
		result.Points[i].From = time.Unix(first+int64(i)*step, 0).UTC()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT bucket/?*?,sum(online),sum(offline),sum(unknown),
  CAST(sum(players_sum) AS REAL)/nullif(sum(players_samples),0),CAST(sum(latency_sum) AS REAL)/nullif(sum(latency_samples),0),
  100.0*sum(online)/nullif(sum(online)+sum(offline),0),sum(outage_seconds),sum(routing_failures),sum(discovery_failures)
  FROM monitoring_buckets WHERE server_id=? AND bucket BETWEEN ? AND ? GROUP BY 1 ORDER BY 1`, step, step, id, first, now.Unix())
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var from int64
		var point HistoryPoint
		if err := rows.Scan(&from, &point.Online, &point.Offline, &point.Unknown, &point.Players, &point.LatencyMS, &point.Availability, &point.OutageSeconds, &point.RoutingFailures, &point.DiscoveryFailures); err != nil {
			return result, err
		}
		index := (from - first) / step
		if index < 0 || index >= int64(len(result.Points)) {
			return result, fmt.Errorf("invalid observation window")
		}
		point.From = result.Points[index].From
		result.Points[index] = point
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	if id == "" {
		return result, nil
	}
	var target, state string
	var checked, since, success, failure int64
	err = s.db.QueryRowContext(ctx, `SELECT checked_at,state,state_since,last_success,last_failure,target_fingerprint FROM monitoring_latest WHERE server_id=?`, id).
		Scan(&checked, &state, &since, &success, &failure, &target)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && target != targetKey) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.LastSuccess = historyTime(success)
	result.LastFailure = historyTime(failure)
	if state == "online" && now.Sub(time.Unix(checked, 0)) <= 2*interval {
		// Observation continuity stops at the most recent successful check.
		uptime := checked - since
		result.UptimeSeconds = &uptime
	}
	return result, nil
}

func historyTime(seconds int64) *time.Time {
	if seconds == 0 {
		return nil
	}
	value := time.Unix(seconds, 0).UTC()
	return &value
}

func (s *Service) WithHistory(history *HistoryStore) *Service { s.history = history; return s }

func (s *Service) History(ctx context.Context, id, window string) (HistoryReport, error) {
	if s.history == nil {
		return HistoryReport{}, errors.New("monitoring history unavailable")
	}
	cfg, err := s.currentConfiguration(ctx)
	if err != nil {
		return HistoryReport{}, err
	}
	key := ""
	stale := false
	if id != "" {
		targets, err := s.source.Targets(ctx)
		if err != nil {
			return HistoryReport{}, err
		}
		found := false
		for _, target := range targets {
			if target.ID == id {
				found = true
				key = fingerprint(target)
				stale = target.Stale || !target.Enabled
				break
			}
		}
		if !found {
			return HistoryReport{}, ErrNotFound
		}
	}
	report, err := s.history.History(ctx, id, window, key, cfg.Interval, time.Now().UTC())
	if stale {
		report.UptimeSeconds = nil
	}
	return report, err
}
